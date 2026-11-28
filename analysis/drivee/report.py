"""Человекочитаемый отчёт по этапу 1 (EDA -> правило).

Пишется в ``data/processed/eda_report.md``. Не заменяет
``docs/profit_definition.md``: там — финальное решение, здесь — сырые цифры.
"""

from __future__ import annotations

import json
from pathlib import Path


def _pct(value) -> str:
    if value is None:
        return "—"
    return f"{value * 100:.1f}%"


def _num(value, digits: int = 1) -> str:
    if value is None:
        return "—"
    if isinstance(value, float):
        return f"{value:,.{digits}f}".replace(",", " ")
    return f"{value:,}".replace(",", " ") if isinstance(value, int) else str(value)


def _metrics_table(rows: list[dict]) -> str:
    header = (
        "| правило | precision | recall | F1 | объявлено | покрытие |\n"
        "|---|---|---|---|---|---|\n"
    )
    lines = []
    for row in rows:
        metrics = row.get("test") or row.get("train") or {}
        lines.append(
            "| {name} | {precision} | {recall} | {f1} | {announced} | {coverage} |".format(
                name=row["name"],
                precision=_pct(metrics.get("precision")),
                recall=_pct(metrics.get("recall")),
                f1=_pct(metrics.get("f1")),
                announced=_num(metrics.get("announced")),
                coverage=_pct(metrics.get("coverage")),
            )
        )
    return header + "\n".join(lines) + "\n"


def render(
    profile: dict | None,
    calibration: dict | None,
    labels: dict | None,
    rules: dict | None,
    model: dict | None,
) -> str:
    parts: list[str] = ["# EDA: выгодный заказ\n"]
    parts.append(
        "Сгенерировано автоматически. Финальное правило и пороги фиксируйте "
        "в `docs/profit_definition.md`.\n"
    )

    if profile:
        parts.append("## Данные\n")
        rows = profile.get("tables", {})
        parts.append("| файл | строк | колонок |\n|---|---|---|\n")
        for name, info in rows.items():
            parts.append(f"| {name} | {_num(info.get('rows'))} | {len(info.get('columns', {}))} |\n")
        if profile.get("warnings"):
            parts.append("\n**Предупреждения профиля:**\n")
            for warning in profile["warnings"]:
                parts.append(f"- {warning}\n")
        parts.append("\n")

    if calibration:
        parts.append("## Калибровка подачи\n")
        parts.append(
            f"- модель: `{calibration.get('fit')}`, fallback={calibration.get('fallback')}\n"
            f"- `pickup_s = {calibration.get('intercept_s')} + "
            f"{calibration.get('slope_s_per_m')} * pickup_m_direct` "
            f"(≈{calibration.get('implied_speed_kmh')} км/ч по прямой)\n"
            f"- сэмплов: {_num(calibration.get('samples'))}, "
            f"R²={calibration.get('r2', '—')}, MAE={calibration.get('mae_s', '—')} с\n"
        )
        if calibration.get("road_over_direct_median") is not None:
            parts.append(
                f"- дорога / прямая: медиана {calibration['road_over_direct_median']}\n"
            )
        parts.append("\n")

    if labels:
        parts.append("## Лейблы\n")
        stats = labels.get("stats", {})
        parts.append(
            f"- «опытные»: {labels.get('experienced', {}).get('experienced_drivers')} из "
            f"{labels.get('experienced', {}).get('drivers_with_profile')} водителей, "
            f"порог {labels.get('experienced', {}).get('threshold_rub_per_hour')} ₽/ч\n"
        )
        parts.append(
            f"- положительных `label_experienced`: {_num(stats.get('positive_experienced'))} "
            f"из {_num(stats.get('rows'))}\n"
        )
        parts.append(
            f"- правило: квантиль {labels.get('rule', {}).get('quantile')} по "
            f"{labels.get('rule', {}).get('group')}, глобальный порог "
            f"{labels.get('rule', {}).get('global_threshold_rub_per_hour')} ₽/ч\n"
        )
        parts.append(
            f"- train до {labels.get('test_from')}, holdout с {labels.get('test_from')}\n\n"
        )

    if rules:
        if rules.get("skipped"):
            parts.append(f"## Правила\n\nПропущено: {rules['skipped']}\n\n")
        else:
            parts.append(f"## Правила vs `{rules.get('label')}` (holdout)\n\n")
            parts.append(_metrics_table(rules.get("candidates", [])))
            best = rules.get("best")
            if best:
                best_metrics = best.get("test") or {}
                parts.append(
                    f"\n**Лучшее по train F1:** `{best['name']}`\n\n"
                    f"```sql\n{best['expr']}\n```\n\n"
                    f"На holdout: precision {_pct(best_metrics.get('precision'))}, "
                    f"recall {_pct(best_metrics.get('recall'))}.\n\n"
                )

    if model:
        if model.get("skipped"):
            parts.append(f"## Модель\n\nПропущено: {model['skipped']}\n\n")
        else:
            parts.append(f"## Модель ({model.get('backend')})\n")
            parts.append(
                f"- AUC train {model.get('auc_train')}, holdout {model.get('auc_test')}\n"
                f"- порог {model.get('chosen_threshold')} выбран на train\n"
                f"- метрики на holdout: "
                f"{json.dumps(model.get('test_metrics_at_chosen'), ensure_ascii=False)}\n\n"
            )
            parts.append("**Важность признаков:**\n")
            for name, value in (model.get("top_features") or {}).items():
                parts.append(f"- {name}: {value}\n")
            parts.append("\n")
            tree = model.get("simple_tree_rules")
            if tree:
                parts.append("**Простое дерево (кандидат в Go-правило):**\n```\n")
                parts.append(tree)
                parts.append("```\n\n")

    parts.append("## Дальше\n")
    parts.append(
        "1. Выбрать правило и порог, записать в `docs/profit_definition.md`.\n"
        "2. Прогнать backtest-харнесс (этап 5) и подобрать порог по скору жюри.\n"
        "3. Перенести формулу в Go-движок (`server/internal/engine`).\n"
    )
    return "".join(parts)


def write(path: Path, text: str) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


ARTIFACTS = {
    "profile": "profile.json",
    "calibration": "calibration.json",
    "labels": "labels.json",
    "rules": "rules.json",
    "model": "model.json",
}


def load_artifacts(out_dir: Path) -> dict:
    out_dir = Path(out_dir)
    result = {}
    for key, filename in ARTIFACTS.items():
        path = out_dir / filename
        if path.exists():
            try:
                result[key] = json.loads(path.read_text(encoding="utf-8"))
            except json.JSONDecodeError:
                result[key] = None
        else:
            result[key] = None
    return result


def refresh(out_dir: Path) -> Path:
    """Пересобирает отчёт из всех JSON-артефактов, которые уже есть."""
    out_dir = Path(out_dir)
    artifacts = load_artifacts(out_dir)
    text = render(
        artifacts.get("profile"),
        artifacts.get("calibration"),
        artifacts.get("labels"),
        artifacts.get("rules"),
        artifacts.get("model"),
    )
    path = out_dir / "eda_report.md"
    write(path, text)
    return path

