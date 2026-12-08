# Handoff — wb-stock-sync

**Для следующей роли (DevOps / ручная проверка):**
1. Переписать `.env` в формате `WB_TOKEN=...` и добавить `WB_WAREHOUSE_ID=...` (ключи из `.env.example`).
2. Получить ответ пользователя по складу и 135 баркодам.
3. Запустить `go build -o bin/wbsync ./cmd/wbsync && ./bin/wbsync -once`. Проверить `logs/wbsync.log` и вывод.
4. Если WB ответит ошибкой на `PUT /api/v3/stocks/...`, проверить формат тела и размер батча (`BATCH_SIZE`).

**Ключевые файлы:** `README.md`, `specs/…-design.md`, `adrs/001-…md`, `decisions/qa/wb-stock-sync.md`.
