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
- **Посилання**: тільки через `views.URL(ctx, "/path")` (і в Go, і в templ) — для href, `hx-*`, `action`, редиректів. Статика — `views.Asset(ctx, "css/app.css")` (додає `?v=<hash>`, кешується назавжди). Застосунок працює під `APP_BASE_PATH` (`/finance` у проді, може бути порожнім).
- **Гроші — INTEGER у копійках, ніколи не float.** Дати — ISO 8601 у UTC (`strftime('%Y-%m-%dT%H:%M:%fZ','now')`), відображення в Europe/Kyiv. Архів/soft-delete — поле `status`.
- Таблиці SQLite — `STRICT`. Міграції: `internal/db/migrations/NNN_name.sql`, застосовуються при старті, кожна у своїй транзакції, облік у `schema_migrations`. Вже застосовану міграцію не редагуємо — тільки нова.
- Real IP: при `TRUSTED_PROXY=true` береться **крайній правий** `X-Forwarded-For` (його додає наш тунель; ліві записи клієнт може підробити) і записується в `r.RemoteAddr`. Читати через `auth.ClientIP(r)`.
- Логи: `log/slog`, без паролів/токенів/query-рядків.

## UI

- **Сторінки й фічі ніколи не імпортують `components/templui/*` напряму** — тільки обгортки `internal/views/components/ui` (`ui.Button`, `ui.FormField`, `ui.Card`, …). Новий templUI-компонент: `go tool templui add <name>` → обгортка в `ui/` → приклад на `/dev/ui`.
- templUI v1.13.2 (стабільна; v2 перейменовано на shadcn-templ і вона в beta). Код у `components/templui/` — наш, але правимо його лише за потреби: `templui add` перезапише файли. JS компонентів — зовнішні файли `web/static/templui/js/*.min.js`, підключаються в `layouts.Base` через `ui.Scripts()`; URL будує `utils.ScriptURL` (перевизначено в `server.New` під base path + хеш).
- **Дизайн-токени** — CSS-змінні в `web/css/app.css` (`--bg`, `--surface`, `--surface-2`, `--border`, `--text`, `--text-muted`, `--accent`, `--success`, `--danger`, `--warning`, `--info`, `--violet`). Tailwind-кольори: наші `bg/surface/surface-2/text/text-muted/success/danger/warning/info/violet` + templUI-імена (`background`, `card`, `muted`, `destructive`, …). **Акцент бренду = `primary`** (`accent` у templUI означає фон hover-стану). Жодних hex/`green-500` у наших компонентах.
- Цифри/гроші — клас `tabular-nums`.
- **Жодних inline-скриптів, `onclick=`, `style=""`** (CSP `'self'`). htmx налаштований через `<meta name="htmx-config">` (allowEval=false, selfRequestsOnly, без inline-стилів індикатора).
- `/dev/ui` — вітрина компонентів (лише `APP_ENV=development`).

## Графіки

- `ui.Chart(id, kind, ui.ChartData)` → `<div data-chart data-options>`; `web/ts/charts` ініціалізує, робить resize (ResizeObserver), dispose перед htmx-свопом і re-init після.
- Дані готує Go (`ui.ChartData`, значення вже у гривнях для відображення). У TS жодних фінансових розрахунків.
- ECharts винесено в lazy-чанк (`static/js/chunks/`), вантажиться лише коли на сторінці є `[data-chart]`. Тултіп — `renderMode: "richText"` (HTML-тултіп потребує inline `style`, CSP його блокує).
