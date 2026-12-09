# Handoff — wb-stock-sync

**Текущее состояние:** сервис, история, React-интерфейс и Docker готовы. Прогон в песочнице выполнен (`reviews/2026-12-08-sandbox-run.md`).

**Запуск:** `docker compose up -d --build`, интерфейс на http://127.0.0.1:8080. Файл выгрузки в `./exchange/stocks.csv`.

**Разработка интерфейса:** `cd web && npm install && npm run dev` (прокси `/api` на :8080).

**Для разработки (от security):** если пользователь одобрит вариант A — проверка Host/Origin в `internal/api`, заголовок `X-Requested-With` на `POST`/`PUT`, потолок `requestsPerSecond` 5 в `internal/settings`. Тесты по плану в `decisions/security/wb-stock-sync.md`.

**Для разработки (от QA):** при согласии добавить P0-тесты в `internal/wbclient` и `internal/syncer`, сквозной тест `-once` против фейкового WB, тесты пропуска по хэшу для смены источника. План и гейты: `decisions/qa/wb-stock-sync.md`.

**Что осталось:**
1. Подтверждение по 135 баркодам вне учебного WB.
2. Решить, менять ли дефолт `REQUESTS_PER_SECOND` на 0.5 в коде.
3. Сверить `BATCH_SIZE=100` с документацией.
4. Сформировать zip с `.git` (до 20 МБ) и отправить боту.
