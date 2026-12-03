#!/usr/bin/env python3
"""Собирает docs/rules_table.md и docs/rules_table.csv из backtest_results.json.

Запуск после backtest:
  analysis/.venv/bin/python backtest/backtest_rules.py --config /tmp/drivee_fast.json --shifts 5000
  analysis/.venv/bin/python backtest/make_rules_table.py
"""
from __future__ import annotations

import csv
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
RESULTS = ROOT / "data" / "processed" / "backtest_results.json"

# Курируемая часть: (имя правила, простое описание, уверенность в %)
CURATED = [
    ("price_ratio_ge_1.00", "Цена ≥ рекомендованной", 60),
    ("price_ratio_ge_0.95", "Цена ≥ 0.95 × рекомендованной", 6),
    ("price_ratio_ge_0.90", "Цена ≥ 0.90 × рекомендованной", 2),
    ("rate_ge_group", "₽/ч ≥ порога p60 по зоне, дню недели и слоту", 8),
    ("rate_ge_p60", "₽/ч ≥ общего порога p60 по train", 4),
    ("price_and_rate_group", "Цена ≥ рекомендованной И ₽/ч ≥ порога по зоне/слоту", 2),
    ("price_and_rate_p40", "Цена ≥ рекомендованной И ₽/ч ≥ p40", 1),
    ("price_or_rate_p60", "Цена ≥ рекомендованной ИЛИ ₽/ч ≥ p60", 2),
    ("rel_price_km_ge_1.10", "Цена за км ≥ 1.1 × медианы зоны", 3),
    ("rel_price_min_ge_1.10", "Цена за минуту ≥ 1.1 × медианы зоны", 1),
    ("price_or_rel_km_1.10", "Цена ≥ рекомендованной ИЛИ цена/км ≥ 1.1", 1),
    ("price_and_rel_km_1.10", "Цена ≥ рекомендованной И цена/км ≥ 1.1", 1),
]

OVERLAYS = [
    ("price_and_dist_le_8000", "И поездка ≤ 8 км", 1),
    ("price_and_pickup_le_5000", "И подача ≤ 5 км", 1),
    ("price_and_to_cancel_le_0.3", "И в зоне высадки отмен ≤ 30%", 2),
    ("price_and_area_not_other", "И зона высадки ≠ other", 1),
    ("price_and_busy_from_zone", "И спрос в зоне посадки выше медианы", 1),
    ("price_and_high_value", "И рекомендованная цена ≥ медианы зоны", 1),
    ("price_and_daytime", "И время 07:00–22:00", 1),
    ("price_and_rate_le_p75", "И ₽/ч ≤ p75 (исключить «дорогие»)", 1),
]

COMMENTS = {
    "price_ratio_ge_1.00": "Основное правило v1. При price-разметке — 40/40.",
    "rate_ge_group": "Оптимум, если разметка про ₽/ч. Под цену — слабо.",
    "price_and_rate_group": "Страховка: precision 100% под ценой и под ₽/ч, но recall ниже.",
    "price_or_rate_p60": "Максимум recall/выполнения, много ложных под rate.",
    "price_ratio_ge_0.95": "Почти неотличимо от 1.0; чуть больше покрытия.",
    "price_ratio_ge_0.90": "Начинает пропускать невыгодные по цене.",
    "price_and_rate_le_p75": "Гипотеза «высокий ₽/ч хуже» подтвердилась, но фильтр вредит.",
    "price_and_daytime": "Повышает done, но режет ночные заказы.",
    "price_and_to_cancel_le_0.3": "Лучший из фильтров по done (86.1%), но теряет 5% recall.",
}

FULL_COLUMNS = [
    ("name", "правило"),
    ("family", "семейство"),
    ("coverage", "покрытие"),
    ("p_price", "точность цена"),
    ("p_rate", "точность ₽/ч"),
    ("p_rate_global", "точность ₽/ч общий"),
    ("p_done", "точность done"),
    ("jury_price", "очки price"),
    ("jury_rate", "очки rate"),
    ("jury_done", "очки done"),
    ("ev", "EV/объявл."),
    ("per_window", "объявл./окно"),
]


def pct(value) -> str:
    if value is None:
        return "—"
    return f"{value * 100:.1f}%"


def num(value) -> str:
    if value is None:
        return "—"
    return f"{value:.2f}" if isinstance(value, float) else str(value)


def metrics(rule: dict) -> dict:
    labels = rule["labels"]
    return {
        "coverage": labels["label_price"].get("coverage"),
        "p_price": labels["label_price"].get("precision"),
        "p_rate": labels["label_rate"].get("precision"),
        "p_rate_global": labels["label_rate_global"].get("precision"),
        "p_done": labels["label_done"].get("precision"),
        "jury_price": labels["label_price"].get("jury_proxy"),
        "jury_rate": labels["label_rate"].get("jury_proxy"),
        "jury_done": labels["label_done"].get("jury_proxy"),
        "ev": labels["label_price"].get("expected_value_per_announcement"),
        "per_window": labels["label_price"].get("announcements_per_window"),
    }


def row(rule: dict, description: str, confidence: int) -> str:
    m = metrics(rule)
    return (
        f"| `{rule['name']}` | {description} | {pct(m['coverage'])} | "
        f"{pct(m['p_price'])} | {pct(m['p_rate'])} | "
        f"{num(m['jury_price'])} | {num(m['jury_rate'])} | "
        f"**{confidence}%** | {COMMENTS.get(rule['name'], '')} |\n"
    )


def main() -> None:
    payload = json.loads(RESULTS.read_text(encoding="utf-8"))
    by_name = {rule["name"]: rule for rule in payload["rules"]}
    cutoff = payload["cutoff"]
    n_windows = payload["n_windows"]
    shifts = payload["shifts_sampled"]

    lines: list[str] = [
        "# Таблица правил «выгодный заказ»\n",
        "\nСгенерировано из `data/processed/backtest_results.json`.\n",
        f"\nБэктест: **{shifts:,} смен**, **{n_windows:,} окон по 15 минут**, "
        f"holdout с **{cutoff}**. Пороги — только по train.\n",
        "\n## Как читать\n",
        "\n- **Покрытие** — какую долю всех заказов правило объявляет.\n",
        "- **Точность под «цену»** — из 100 объявленных сколько реально имеют "
        "`цена ≥ рекомендованной`.\n",
        "- **Точность под «₽/ч»** — из 100 объявленных сколько проходят порог "
        "`rate` по зоне/слоту.\n",
        "- **Очки price / rate** — прокси очков «ума» жюри: "
        "`20 × (precision + recall)`; максимум 40.\n",
        "- **Уверенность** — экспертная оценка (не измеренная), насколько "
        "вероятно, что жюри использует именно это правило. Сумма по основным "
        "гипотезам ≈ 100%. Для надстроек — вероятность, что фильтр входит "
        "в скрытое правило.\n",
        "\n## Основные правила\n\n",
        "| Правило | Что значит | Покрытие | Точность «цена» | "
        "Точность «₽/ч» | Очки price | Очки rate | Уверенность | Комментарий |\n",
        "|---|---|---:|---:|---:|---:|---:|---:|---|\n",
    ]
    for name, description, confidence in CURATED:
        rule = by_name.get(name)
        if rule:
            lines.append(row(rule, description, confidence))

    lines.extend([
        "\n## Надстройки к правилу «цена ≥ рекомендованной»\n\n",
        "Это не отдельные правила, а фильтры поверх ценового. Если ценовое "
        "правило верное, они сужают выдачу.\n\n",
        "| Правило | Что значит | Покрытие | Точность «цена» | "
        "Точность «₽/ч» | Очки price | Очки rate | Уверенность |\n",
        "|---|---|---:|---:|---:|---:|---:|---:|\n",
    ])
    for name, description, confidence in OVERLAYS:
        rule = by_name.get(name)
        if rule:
            m = metrics(rule)
            lines.append(
                f"| `{rule['name']}` | {description} | {pct(m['coverage'])} | "
                f"{pct(m['p_price'])} | {pct(m['p_rate'])} | "
                f"{num(m['jury_price'])} | {num(m['jury_rate'])} | "
                f"{confidence}% |\n"
            )

    lines.extend([
        "\n## Решение\n\n",
        "- **Основное правило v1: `price_ratio >= 1.0`** — цена ≥ рекомендованной. "
        "При price-разметке даёт 40/40 очков «ума» и EV +2.6 на объявление.\n",
        "- **Безопасная страховка: `price_ratio >= 1.0 AND rate >= group_p60`** — "
        "precision 100% одновременно под ценой и под ₽/ч, EV +2.6 под обоими, "
        "но recall ниже (47% под цену, 74% под ₽/ч).\n",
        "- Развилка по уверенности: если P(price-разметка) > ~74% — price-only; "
        "иначе страховка. Наша оценка — выше 80%, поэтому v1 = price-only.\n",
        "- **Не рекомендуются:** только ₽/ч, `цена ИЛИ ₽/ч`, "
        "`цена И ₽/ч <= p75`, ограничения по длине/подаче как обязательные.\n",
        "\n## Полная таблица (47 правил)\n\n",
        "Сырые метрики всех правил. `P(·)` — precision под соответствующим "
        "определением; `ev` — ожидаемая ценность объявления по PLAN.md 2.5.\n\n",
        "| name | family | coverage | P(price) | P(rate) | P(rate_global) | "
        "P(done) | jury price | jury rate | jury done | EV | объявл./окно |\n",
        "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n",
    ])
    for rule in sorted(
        payload["rules"], key=lambda r: (-(r.get("score_price") or 0), r["name"])
    ):
        m = metrics(rule)
        lines.append(
            f"| `{rule['name']}` | {rule['family']} | {pct(m['coverage'])} | "
            f"{pct(m['p_price'])} | {pct(m['p_rate'])} | {pct(m['p_rate_global'])} | "
            f"{pct(m['p_done'])} | {num(m['jury_price'])} | {num(m['jury_rate'])} | "
            f"{num(m['jury_done'])} | {num(m['ev'])} | {num(m['per_window'])} |\n"
        )

    lines.append(
        "\n> Точность под «цену» у правила `price_ratio_ge_1.00` равна 100% "
        "по построению: разметка и правило совпадают. Это проверка "
        "согласованности, а не независимое доказательство скрытого правила.\n"
    )

    (ROOT / "docs" / "rules_table.md").write_text("".join(lines), encoding="utf-8")

    with open(ROOT / "docs" / "rules_table.csv", "w", newline="", encoding="utf-8") as fh:
        writer = csv.writer(fh)
        writer.writerow([label for _, label in FULL_COLUMNS] + ["expr"])
        for rule in sorted(payload["rules"], key=lambda r: r["name"]):
            m = metrics(rule)
            writer.writerow(
                [
                    rule["name"],
                    rule["family"],
                    m["coverage"],
                    m["p_price"],
                    m["p_rate"],
                    m["p_rate_global"],
                    m["p_done"],
                    m["jury_price"],
                    m["jury_rate"],
                    m["jury_done"],
                    m["ev"],
                    m["per_window"],
                    rule["expr"],
                ]
            )

    print(f"Записано: {ROOT / 'docs' / 'rules_table.md'}")
    print(f"Записано: {ROOT / 'docs' / 'rules_table.csv'}")


if __name__ == "__main__":
    main()
