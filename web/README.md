# Симулятор смены: статические данные

Здесь лежат готовые JSON-файлы для фронтенда, чтобы можно было верстать без
запущенного бэкенда.

```
public/simulations/index.json   — список смен
public/simulations/40792.json   — смена 40792 целиком
```

Фронт читает:

```ts
const shifts = await fetch("/simulations/index.json").then(r => r.json());
const shift = await fetch(`/simulations/${shiftId}.json`).then(r => r.json());
```

Контракт и типы — в [`docs/frontend_contract.md`](../docs/frontend_contract.md).

## Смена 40792

| параметр | значение |
|---|---:|
| водитель | 250 |
| начало | 2025-12-01T00:00:00 |
| конец | 2025-12-01T00:47:08 |
| событий всего | 592 |
| снимков ленты | 567 |
| уведомлений | 25 |
| заказов | 825 |
| финальный кусок | с 00:32:08 |
| размер | ~804 KiB |

В JSON нет `status`, `final_price`, `cancel_ts`, `reaction_ts`, `outcome`,
`accept_ts`, `done_ts`, `rides`, `earnings`. Это проверяется при выгрузке.

## Пересоздать

```bash
analysis/.venv/bin/python analysis/scripts/06_export_simulation.py --shift 40792
```

Можно выгрузить несколько смен — `index.json` дополняется:

```bash
analysis/.venv/bin/python analysis/scripts/06_export_simulation.py --shift 40792
analysis/.venv/bin/python analysis/scripts/06_export_simulation.py --shift 15615
```

`--final-minutes 0` отключает разметку финального куска.
