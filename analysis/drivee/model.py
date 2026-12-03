"""Модель «выгодный заказ» (PLAN.md 7.3.3).

Цель — ``label_experienced`` («подражание опытным»). LightGBM, если установлен,
иначе HistGradientBoosting из sklearn (качество сопоставимое, ставить проще).

Задача этапа 1 — не тащить модель в прод, а понять, какие 2–3 признака решают
всё. Поэтому дополнительно:
  * важность признаков;
  * shallow-дерево (depth 3) с текстовыми правилами — кандидат на Go-правило.
"""

from __future__ import annotations

import numpy as np
import pandas as pd

import duckdb

from .features import FEATURES, TRAIN_FILTER
from .metrics import best_threshold, metrics_from_counts, roc_auc, threshold_sweep


def load_frame(
    con: duckdb.DuckDBPyConnection, cfg: dict, label_col: str
) -> pd.DataFrame:
    columns = ", ".join(f'"{column}"' for column in FEATURES)
    # На реальных данных строк десятки миллионов: в pandas они не влезают.
    # max_rows в конфиге ограничивает обучающую выборку (резервуарная выборка
    # сохраняет доли классов). 0/NULL — без ограничения.
    max_rows = int(cfg["model"].get("max_rows") or 0)
    sample_sql = (
        f"USING SAMPLE {max_rows} ROWS (reservoir, 42)" if max_rows > 0 else ""
    )
    df = con.execute(
        f"""
SELECT
    {columns},
    {label_col} AS y,
    CAST({label_col} AS INTEGER) AS y_int,
    order_date,
    rate_expected_per_hour,
    rate_threshold
FROM dataset_labeled
WHERE {TRAIN_FILTER} AND {label_col} IS NOT NULL
{sample_sql}
"""
    ).df()
    return df


def _fit_classifier(train: pd.DataFrame, cfg: dict) -> tuple[object, str]:
    model_cfg = cfg["model"]
    x = train[FEATURES]
    y = train["y"].astype(int)

    use_lgbm = bool(model_cfg.get("use_lightgbm", True))
    if use_lgbm:
        try:
            import lightgbm as lgb

            model = lgb.LGBMClassifier(
                objective="binary",
                num_leaves=int(model_cfg["num_leaves"]),
                learning_rate=float(model_cfg["learning_rate"]),
                n_estimators=int(model_cfg["n_estimators"]),
                min_child_samples=int(model_cfg["min_child_samples"]),
                subsample=0.9,
                colsample_bytree=0.9,
                random_state=0,
                n_jobs=-1,
                verbose=-1,
            )
            model.fit(x, y)
            return model, "lightgbm"
        except ImportError:
            pass

    from sklearn.ensemble import HistGradientBoostingClassifier

    model = HistGradientBoostingClassifier(
        max_iter=int(model_cfg["n_estimators"]),
        learning_rate=float(model_cfg["learning_rate"]),
        max_leaf_nodes=int(model_cfg["num_leaves"]),
        min_samples_leaf=int(model_cfg["min_child_samples"]),
        random_state=0,
    )
    model.fit(x, y)
    return model, "sklearn_hist_gradient_boosting"


def _importance(model, test: pd.DataFrame, sample: int = 5000) -> dict:
    if hasattr(model, "feature_importances_"):
        values = np.asarray(model.feature_importances_, dtype=float)
    else:
        from sklearn.inspection import permutation_importance

        frame = test.sample(min(len(test), sample), random_state=0)
        result = permutation_importance(
            model, frame[FEATURES], frame["y"].astype(int),
            n_repeats=3, random_state=0, scoring="roc_auc",
        )
        values = np.asarray(result.importances_mean, dtype=float)
    total = values.sum()
    if total > 0:
        values = values / total
    order = np.argsort(values)[::-1]
    return {
        FEATURES[int(index)]: round(float(values[int(index)]), 4)
        for index in order
        if values[int(index)] > 0
    }


def _simple_tree(train: pd.DataFrame, cfg: dict) -> str | None:
    try:
        from sklearn.tree import DecisionTreeClassifier, export_text
    except ImportError:
        return None
    depth = int(cfg["model"]["tree_max_depth"])
    tree = DecisionTreeClassifier(
        max_depth=depth, min_samples_leaf=100, random_state=0, class_weight="balanced"
    )
    tree.fit(train[FEATURES], train["y"].astype(int))
    return export_text(tree, feature_names=FEATURES, decimals=1)


def train(con: duckdb.DuckDBPyConnection, cfg: dict, label_col: str = "label_experienced") -> dict:
    model_cfg = cfg["model"]
    df = load_frame(con, cfg, label_col)

    split = con.execute("SELECT test_from FROM split_info").fetchone()
    test_from = split[0] if split else None

    if df.empty:
        return {"skipped": "нет строк для обучения"}
    if df["y"].nunique() < 2:
        return {"skipped": "в лейбле только один класс", "positives": int(df["y"].sum())}

    if test_from is not None:
        # pandas 3 не сравнивает datetime64 с datetime.date — приводим к Timestamp
        test_from = pd.Timestamp(test_from)
        train_df = df[df["order_date"] < test_from]
        test_df = df[df["order_date"] >= test_from]
    else:
        # Без holdout — случайное разбиение, только чтобы код не падал
        shuffled = df.sample(frac=1.0, random_state=0)
        cut = int(len(shuffled) * float(model_cfg["train_frac"]))
        train_df, test_df = shuffled.iloc[:cut], shuffled.iloc[cut:]

    if len(train_df) < int(model_cfg["min_train_rows"]):
        return {"skipped": f"в train всего {len(train_df)} строк (нужно {model_cfg['min_train_rows']})"}
    if train_df["y"].nunique() < 2 or test_df["y"].nunique() < 2:
        return {"skipped": "в train или holdout один класс"}

    # Порог выбираем на внутренней валидации по датам, а не на train:
    # иначе переобученная модель даёт порог, который не переносится на новые дни.
    val_frac = float(model_cfg.get("val_frac", 0.2))
    train_dates = sorted(pd.to_datetime(train_df["order_date"].dropna().unique()))
    val_from = None
    if len(train_dates) >= 3:
        n_val = max(1, int(round(len(train_dates) * val_frac)))
        val_from = pd.Timestamp(train_dates[-n_val])
        fit_df = train_df[train_df["order_date"] < val_from]
        val_df = train_df[train_df["order_date"] >= val_from]
    else:
        shuffled = train_df.sample(frac=1.0, random_state=0)
        cut = int(len(shuffled) * (1.0 - val_frac))
        fit_df, val_df = shuffled.iloc[:cut], shuffled.iloc[cut:]

    if (
        len(fit_df) < int(model_cfg["min_train_rows"])
        or fit_df["y"].nunique() < 2
        or val_df["y"].nunique() < 2
    ):
        fit_df, val_df, val_from = train_df, train_df, None

    model, backend = _fit_classifier(fit_df, cfg)

    fit_score = model.predict_proba(fit_df[FEATURES])[:, 1]
    val_score = model.predict_proba(val_df[FEATURES])[:, 1]
    test_score = model.predict_proba(test_df[FEATURES])[:, 1]

    chosen = best_threshold(val_df["y"].to_numpy(), val_score)
    threshold = chosen["threshold"] if chosen else 0.5

    test_pred = (test_score >= threshold).astype(int)
    tp = int(((test_df["y"].to_numpy() == 1) & (test_pred == 1)).sum())
    fp = int(((test_df["y"].to_numpy() == 0) & (test_pred == 1)).sum())
    fn = int(((test_df["y"].to_numpy() == 1) & (test_pred == 0)).sum())
    tn = int(((test_df["y"].to_numpy() == 0) & (test_pred == 0)).sum())

    return {
        "backend": backend,
        "label": label_col,
        "rows_train": int(len(fit_df)),
        "rows_val": int(len(val_df)),
        "rows_test": int(len(test_df)),
        "val_from": None if val_from is None else str(val_from.date()),
        "positives_train": int(fit_df["y"].sum()),
        "positives_val": int(val_df["y"].sum()),
        "positives_test": int(test_df["y"].sum()),
        "auc_train": roc_auc(fit_df["y"].to_numpy(), fit_score),
        "auc_val": roc_auc(val_df["y"].to_numpy(), val_score),
        "auc_test": roc_auc(test_df["y"].to_numpy(), test_score),
        "chosen_threshold": None if chosen is None else float(chosen["threshold"]),
        "threshold_selected_on_validation": chosen,
        "test_metrics_at_chosen": metrics_from_counts(tp, fp, fn, tn),
        "test_sweep": threshold_sweep(
            test_df["y"].to_numpy(), test_score, [0.3, 0.4, 0.5, 0.6, 0.7]
        ),
        "top_features": dict(list(_importance(model, test_df).items())[:12]),
        "simple_tree_rules": _simple_tree(train_df, cfg),
    }


def cleanup(result: dict) -> dict:
    return {key: value for key, value in result.items() if not key.startswith("_")}
