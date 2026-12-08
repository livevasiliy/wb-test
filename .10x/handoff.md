# Handoff — wb-stock-sync

**Текущее состояние:** прогон в учебном WB выполнен, результат в `reviews/2026-12-08-sandbox-run.md`.

**Что осталось:**
1. Получить подтверждение пользователя по 135 баркодам вне учебного WB. Сейчас они в «не прошло».
2. Решить, менять ли дефолт `REQUESTS_PER_SECOND` с 1 на 0.5 в коде (в песочнице 1 даёт 429).
3. Сверить `BATCH_SIZE=100` с документацией WB.
4. Сформировать zip проекта с `.git` (до 20 МБ) и отправить боту.

**Запуск для повтора:** `EXCHANGE_FILE=./stocks.csv REQUESTS_PER_SECOND=0.5 ./bin/wbsync -once`. Перед повтором проверить `logs/wbsync.log` на 429.

**Ключевые файлы:** `README.md`, `specs/…-design.md`, `adrs/001-…md`, `decisions/qa/wb-stock-sync.md`, `reviews/2026-12-08-sandbox-run.md`.
