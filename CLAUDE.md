# Finance — CLAUDE.md

Персональний трекер активів (ОВДП, акції, інше) для двох користувачів. Сервер — старий ноутбук: мінімальне навантаження понад усе (ціль < 30 МБ RAM у простої, образ < 40 МБ).

## Стек

Go + chi, templ (SSR), htmx 2 (вендорна копія `web/static/htmx.min.js`), TypeScript 7 (`tsc` лише type-check) + esbuild (бандл), Tailwind v4 standalone CLI, templUI v1 (компоненти скопійовані CLI), ECharts (tree-shaken, SVG), SQLite (`modernc.org/sqlite`, `CGO_ENABLED=0`, WAL), argon2id, `log/slog`.

Node.js — тільки для збірки (typescript, esbuild, echarts). У рантаймі Node немає.

## Команди (Makefile)

| Команда | Що робить |
|---|---|
| `make tools` | Tailwind + golangci-lint у `./bin`, `npm ci` |
| `make dev` | templ watch + `go run` + live-reload проксі на :7331, tailwind/esbuild watch |
| `make generate` | `templ generate` |
| `make css` / `make js` / `make assets` | збірка CSS / JS / копіювання `web/static` → `static/` |
| `make typecheck` | `tsc` |
| `make lint` | golangci-lint (gofumpt, govet, staticcheck, errcheck, gosec) + `templ fmt -fail` |
| `make test` | `go test ./...` |
| `make build` | повна збірка → `bin/server` |
| `make docker-build` / `make docker-up` | Docker |
| `make backup-now` | ручний бекап у запущеному контейнері |
| `make create-user USERNAME=x` | створити користувача в запущеному контейнері |

Go-інструменти (`templ`, `templui`) підключені як `tool` у go.mod: `go tool templ ...`.

## Конвенції

- **Згенеровані файли не комітимо**: `*_templ.go` і `static/` у .gitignore. Перед `go build`/`go test` — `make generate assets` (у `make build`/`make test` уже є).
- Модуль називається `finance`; `gofumpt` налаштований з `module-path: finance`.
