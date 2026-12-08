# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

- Build: `go build -o bin/wbsync ./cmd/wbsync`
- Test all: `go test -race ./...`
- Single test: `go test -race -run TestPassRetriesWholeFileOnWBError ./internal/syncer`
- Vet / format: `go vet ./...`, `gofmt -l .`
- One pass against WB (writes stock, needs `WB_TOKEN` and `WB_WAREHOUSE_ID`): `./bin/wbsync -once`
- Run forever: `./bin/wbsync`. Status page: `http://127.0.0.1:8080/`. Log: `logs/wbsync.log`.

Go 1.22+ is required (the module uses range-over-int and `min`). No external dependencies.

## Code structure

Go module `wbsync`, one binary, stdlib only (see `.10x/adrs/001-go-stdlib-stock-sync.md`). The data flow spans several packages and is the part worth reading before changing anything:

- `cmd/wbsync` — wiring, minute loop, `-once` flag.
- `internal/syncer` — one pass: choose source (file or fallback), send batches via a worker pool, retry the whole pass with backoff. Start here.
- `internal/csvsource` — parse and validate `stocks.csv`. Rules: decimals round down, empty / `н/д` / negative rows are problems, duplicate barcodes keep the last value.
- `internal/wbclient` — the only place that calls WB and logs requests/responses. Masks `Authorization`.
- `internal/status` — shared in-memory state and the HTML status page.
- `internal/config` — env vars, with a `.env` fallback that does not override the environment.

Specs, ADRs and team decision notes live in `.10x/`. `.10x/status.md` and `.10x/handoff.md` say where the work stands.

## Current state

Code, tests and README exist. The sandbox WB was checked read-only only (ping, warehouses, cards list). The remaining work is blocked on:
- Choosing the warehouse ID for `WB_WAREHOUSE_ID` (the sandbox has two FBS warehouses: `644556`, `865270`).
- Confirmation on 135 barcodes from `stocks.csv` that are not in the sandbox WB.

Files:
- `ЗАДАНИЕ.md` — the task brief (in Russian). Read it before making design decisions.
- `stocks.csv` — sample export from the warehouse program (3038 data rows, CRLF, UTF-8). Not committed.
- `URL.md` — the sandbox WB API base URLs. Not committed.
- `.env` — contains the sandbox API token and is git-ignored. It currently holds the bare token, not `WB_TOKEN=...`; rewrite it using `.env.example`. Never copy its value into code, docs, logs or commits.

## What is being built

A small service that pushes warehouse stock levels to Wildberries (FBS model) through the seller API:

1. Once a minute, read `stocks.csv` from the exchange folder (two columns, separated by `;`: barcode and stock).
2. Send stock to WB, in parallel with about 20 workers, with every update applied immediately.
3. If the file is older than one hour or missing, set stock to `1` for all products (not `0`: a zero stock drops the card out of search for about a week).
4. If WB returns an error, resend the whole file until a pass completes without errors.
5. Log every request with its headers and the full response body.
6. Serve a status page showing the last pass time, how many products were updated, and which ones failed.

Constraints from the brief:
- The sandbox WB is the only target. Only stock is changed; never create or modify cards, warehouses or orders.
- API base URLs (`content-api`, `marketplace-api`, `common-api` at `*.essentq.ru`) and the token must come from configuration, not from code.
- Methods and payloads follow the public WB documentation (dev.wildberries.ru).
- The service must start with a single command and be runnable for exactly one pass (the reviewer uses that for the "Проверка" step). The README must say how to pass any confirmation prompt on first start.
- Deliverable: a zip of the project folder including `.git`, at most 20 MB. Keep `.env` out of git.

## Data quirks found in `stocks.csv`

Handled by the approved policy in `.10x/specs/2026-12-08-wb-stock-sync-design.md` (section 2). Do not change it without asking:
- Decimal comma in quantity (`12,5`), e.g. barcode `2098910072666`.
- Empty quantity, e.g. barcode `2042656865389`.
- Non-numeric value `н/д`, e.g. barcode `2032208484830`.
- Negative quantities, e.g. `2057796708311;-1`.
- Duplicate barcodes: `2025114028366`, `2046975154025`, `2068911523658`.

## Open questions for the user

- Which FBS warehouse to send stock to (`WB_WAREHOUSE_ID`).
- Whether the 135 barcodes missing from the sandbox WB should appear as failures.
- The brief says the spec was written from memory. Where the sandbox WB API or the CSV disagrees with the brief, ask rather than assume.
