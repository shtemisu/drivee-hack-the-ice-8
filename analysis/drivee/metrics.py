"""Метрики бинарной классификации и подбор порога.

Простые формулы продублированы, чтобы отчёт не зависел от sklearn.
"""

from __future__ import annotations

import numpy as np


def confusion(y_true: np.ndarray, y_pred: np.ndarray) -> dict:
    y_true = np.asarray(y_true).astype(int)
    y_pred = np.asarray(y_pred).astype(int)
    tp = int(np.sum((y_true == 1) & (y_pred == 1)))
    fp = int(np.sum((y_true == 0) & (y_pred == 1)))
    fn = int(np.sum((y_true == 1) & (y_pred == 0)))
    tn = int(np.sum((y_true == 0) & (y_pred == 0)))
    return {"tp": tp, "fp": fp, "fn": fn, "tn": tn}


def metrics_from_counts(tp: int, fp: int, fn: int, tn: int) -> dict:
    precision = tp / (tp + fp) if (tp + fp) else None
    recall = tp / (tp + fn) if (tp + fn) else None
    f1 = (
        2 * precision * recall / (precision + recall)
        if precision is not None and recall is not None and (precision + recall) > 0
        else None
    )
    total = tp + fp + fn + tn
    return {
        "tp": int(tp),
        "fp": int(fp),
        "fn": int(fn),
        "tn": int(tn),
        "n": total,
        "positives": tp + fn,
        "announced": tp + fp,
        "precision": None if precision is None else round(precision, 4),
        "recall": None if recall is None else round(recall, 4),
        "f1": None if f1 is None else round(f1, 4),
        "coverage": None if not total else round((tp + fp) / total, 4),
        "base_rate": None if not total else round((tp + fn) / total, 4),
        # Прокси формулы жюри 2.1: 20 * precision + 20 * recall
        "jury_proxy": None if precision is None or recall is None else round(20 * (precision + recall), 2),
    }


def binary_metrics(y_true, y_pred) -> dict:
    counts = confusion(y_true, y_pred)
    return metrics_from_counts(**counts)


def roc_auc(y_true, score) -> float | None:
    y_true = np.asarray(y_true).astype(int)
    score = np.asarray(score, dtype=float)
    mask = ~np.isnan(score)
    y_true, score = y_true[mask], score[mask]
    if len(np.unique(y_true)) < 2:
        return None
    try:
        from sklearn.metrics import roc_auc_score

        return round(float(roc_auc_score(y_true, score)), 4)
    except Exception:  # noqa: BLE001
        return None


def threshold_sweep(y_true, score, thresholds) -> list[dict]:
    y_true = np.asarray(y_true).astype(int)
    score = np.asarray(score, dtype=float)
    valid = ~np.isnan(score)
    y_true, score = y_true[valid], score[valid]
    rows = []
    for threshold in thresholds:
        rows.append({"threshold": float(threshold), **binary_metrics(y_true, score >= threshold)})
    return rows


def best_threshold(y_true, score, thresholds=None) -> dict | None:
    """Порог, максимизирующий precision + recall (равные веса жюри)."""
    if thresholds is None:
        thresholds = np.round(np.arange(0.10, 0.91, 0.02), 2)
    rows = threshold_sweep(y_true, score, thresholds)
    rows = [row for row in rows if row["f1"] is not None]
    if not rows:
        return None
    return max(rows, key=lambda row: (row["precision"] + row["recall"], row["precision"]))
