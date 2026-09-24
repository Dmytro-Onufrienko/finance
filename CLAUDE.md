# Finance — CLAUDE.md

Персональний трекер активів (ОВДП, акції, інше) для двох користувачів. Сервер — старий ноутбук: мінімальне навантаження понад усе (ціль < 30 МБ RAM у простої, образ < 40 МБ).

## Стек

Go + chi, templ (SSR), htmx 2 (вендорна копія `web/static/htmx.min.js`), TypeScript 7 (`tsc` лише type-check) + esbuild (бандл), Tailwind v4 standalone CLI, templUI v1 (компоненти скопійовані CLI), ECharts (tree-shaken, SVG), SQLite (`modernc.org/sqlite`, `CGO_ENABLED=0`, WAL), argon2id, `log/slog`.

Node.js — тільки для збірки (typescript, esbuild, echarts). У рантаймі Node немає.

## Архітектура

Один Go-процес: HTTP-сервер (SSR на templ + htmx), SQLite у WAL-режимі, фонові горутини (прибирання сесій щогодини, щоденний бекап). Жодних мікросервісів, черг, Redis, Postgres, ORM.

Потік запиту: `RequestID → realIP → logRequests → recover → securityHeaders → limitBody → mountBase(APP_BASE_PATH) → chi` → `views.Env` у context → `CrossOriginProtection` → `auth.LoadUser` → `RequireAuth`/`RedirectIfAuthed` → хендлер → `templ`.

Бінарник: `server` (сервер), `server healthcheck`, `server create-user --username X`, `server backup-now`.

## Структура

```
cmd/server/            main: підкоманди, graceful shutdown, фонові задачі
embed.go               //go:embed static (зібрані артефакти)
internal/config/       env → Config, валідація
internal/db/           Open (PRAGMA), Migrate; migrations/NNN_*.sql
internal/auth/         паролі, сесії, rate limiter, middleware, ClientIP
internal/backup/       VACUUM INTO + gzip + ротація + планувальник
internal/bonds/        ОВДП: розрахунки (calc.go), синхронізація з НБУ (nbu.go), запити з видимістю (store.go)
internal/deposits/     депозити: рушій розрахунку (calc.go), запити з видимістю (store.go)
internal/fin/          спільна фін. математика (XIRR)
internal/server/       роутер, middleware, статика (хеші, gzip)
internal/handlers/     хендлери по фічах (auth.go, pages.go, health.go)
internal/views/        env.go: URL()/Asset(); layouts/, pages/, components/{templui,ui}/
web/css/app.css        Tailwind v4: токени, @theme, базові стилі
web/ts/                main.ts + charts/ (острівці ECharts)
web/static/            вендорне: htmx, шрифти Inter, favicon, JS templUI
static/                ЗГЕНЕРОВАНО (gitignore)
```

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

## Авторизація

- **Серверні сесії з непрозорим токеном, без JWT/PASETO.** Токен 32 байти (`crypto/rand`), у cookie — base64url, у БД — лише SHA-256. Абсолютний TTL (`SESSION_TTL`) + idle TTL (`SESSION_IDLE_TTL`), `last_seen_at` оновлюється не частіше ніж раз на 5 хв, прибирання прострочених — щогодини. Нова сесія на кожен вхід; вихід видаляє сесію з БД.
- Cookie: `__Secure-finance_session` (prod) / `finance_session` (dev), `HttpOnly`, `Secure` (prod), `SameSite=Strict`, `Path=<base>`, без `Domain`.
- Паролі: argon2id, PHC-рядок, `auth.DefaultParams` (64 МиБ, t=3, p=2); при вході хеш зі застарілими параметрами перераховується. Хешування серіалізоване (1 одночасно) — кожне займає 64 МиБ, а контейнер обмежений 128 МиБ. Довжина пароля 12–128. Імена користувачів нормалізуються до нижнього регістру (SQLite NOCASE не працює для кирилиці).
- Логін: однакова відповідь і час для «немає користувача» / «неправильний пароль» (фейкова перевірка хешу). Rate limit **in-memory** (`auth.Limiter`): 5 невдалих спроб за 15 хв по username, 20 — по IP → блок 15 хв. Ліміт по IP ширший, бо через тунель обидва користувачі можуть мати один IP, і одруківки одного не мають блокувати іншого. Обрано замість таблиці, бо 2 користувачі й один процес; рестарт скидає лічильники — прийнятно.
- **CSRF**: `http.CrossOriginProtection` (Go 1.25+) на всіх запитах + `SameSite=Strict`. Він відхиляє state-changing запити з `Sec-Fetch-Site: cross-site/same-site` (усі сучасні браузери), а без цього заголовка — порівнює `Origin` з `Host`; origin з `APP_PUBLIC_URL` додано як довірений на випадок, якщо тунель переписує `Host`. Synchronizer-токен не потрібен.
- Middleware: `auth.LoadUser` (користувач у context → `auth.UserFrom(ctx)`), `auth.RequireAuth` (редірект на login; для htmx — `HX-Redirect`), `auth.RedirectIfAuthed` (для login).
- Користувачі без реєстрації: `server create-user --username X` (у Docker: `make create-user USERNAME=x`). Команда друкує час хешування — ним зручно підлаштувати `DefaultParams` під сервер (~200–400 мс).

### Реєстрації немає

Самореєстрацію видалено: користувачі створюються тільки командою `server create-user` (на сервері: `docker exec -it finance-finance-1 /server create-user --username X`). `/register` → 404.

## Деплой

Push/мерж у `main` → `.github/workflows/deploy.yml` на self-hosted runner `[self-hosted, finance]` (як у weather-forecast): checkout → копія `.env` з `$ENV_DIR` (дефолт `~/finance-env`) → `docker compose build` → `up -d --wait` (healthcheck) → `docker image prune`. **База й бекапи на сервері — лише поза workspace** (`HOST_DATA_DIR`, `HOST_BACKUP_DIR` в `.env`): `actions/checkout` робить `git clean -ffdx`. Проєкт compose завжди `finance` → контейнер `finance-finance-1`.

## ОВДП (`internal/bonds`)

- **Папір ≠ покупка.** `bonds` + `bond_payments` — довідник з НБУ (`bank.gov.ua/depo_securities?json`, лише UAH): синхронізація при старті й щодня; рядки змінюються тільки коли щось змінилося в НБУ (інакше щоденний бекап не пропускався б). `bond_lots` — покупка (9 шт. разом = один актив).
- **Розрахунки тільки з графіка виплат НБУ**, не зі ставки: `rate_bp` (auk_proc) у багатьох паперів не збігається з купоном, купони змінюються з часом. Лоту належать виплати з датою **строго після** дати покупки; проданий лот — до дати продажу + сума продажу замість погашення.
- Усе похідне рахується в `bonds.Summarize`/`Aggregate` і не зберігається: вкладено, разом до виплати, купони, отримано (дата ≤ сьогодні), залишилось, наступна виплата, кількість виплат, прибуток, дохідність (XIRR — float допустимий, це ставка, не гроші), реінвестовано (покупки з `funding=payouts`), вільний залишок = отримано − реінвестовано.
- **Статус не зберігається:** `sold` (є `sold_at`), `paid` (минула дата погашення), інакше `active`.
- **Видимість:** `group_id NULL` — особиста (лише власник), інакше спільна для групи власника. Правило — константа `visible` у store.go, використовується в усіх читаннях/записах. Спільну покупку редагує будь-хто з групи; зробити її знову особистою може лише власник. Групи: `server create-user --username X --group Назва`; міграція 002 поклала наявних користувачів у групу «Зоопарк».
- Календарні дати (`purchase_date`, `pay_date`, `maturity_date`, `sold_at`) — `YYYY-MM-DD`, порівнюються як текст.

## Депозити (`internal/deposits`)

- Рушій відтворює виписку monobank (тест `TestMonobankStatement`, 48 нарахувань): проценти щодня на тіло × ставка / 365|366; гроші, внесені в день D, працюють з D+1; проведення 1-го числа й у день виплати (наступний день після місячної річниці відкриття, обрізаний до довжини місяця) та в день після закінчення; **нарахування = round(сума з дати відкриття) − вже проведене** (точні дроби `math/big`, без float); ПДФО й військовий збір — окремо з кожного нарахування, округлення half up. У червні–серпні 2026 банк рахував збір інакше (±1 коп. у 5 рядках) — з вересня збігається все.
- Режими: `payout` (щомісяця на картку), `capitalize` (до тіла), `end` (у кінці строку). Автопоповнення (сума + число місяця, з дати відкриття) генерується, не зберігається. Поповнення/зняття — `deposit_operations`; відкриття = перша операція. Дострокове закриття — `closed_at` + фактично отримана сума.
- Нічого похідного не зберігається: статус, тіло, нараховано/податки/чистими до сьогодні й за весь строк, наступна виплата, XIRR — з `deposits.Summarize`. Видимість — як у ОВДП (`visible` у store.go).

## Вкладки

`/` — Огляд (усі класи активів разом), `/bonds` — ОВДП, `/deposits` — депозити (`/deposits/{id}` — виписка). Новий клас активів (REIT) = новий пакет + вкладка + блок в Огляді. Перемикач «Мій / група» повертає на сторінку з Referer (тільки шлях під нашим base).

## Бекапи

`internal/backup`: щодня о `BACKUP_TIME` (Europe/Kyiv) — `VACUUM INTO` → `integrity_check` (read-only) → якщо SHA-256 = останній бекап, пропуск → інакше `finance-YYYY-MM-DD.db.gz` (tmp + fsync + rename) → ротація (N денних + перший бекап кожного з M місяців). Відновлення — README.

## Заборонено

- `float` для грошей (тільки INTEGER копійки).
- JWT/PASETO, токени в localStorage — лише серверні сесії.
- CDN, Google Fonts, будь-які зовнішні ресурси (CSP `'self'`).
- Inline `<script>`, `on*=`-атрибути, `style=""`, `unsafe-inline`, `eval`.
- Прямий імпорт `components/templui/*` зі сторінок/фіч — тільки через `ui.*`.
- Захардкоджені шляхи без `views.URL`/`views.Asset`.
- React/Vue/Svelte/Alpine, Postgres, Redis, ORM, Node у рантаймі.
- Секрети в репозиторії (`.env` у .gitignore).

## Пастка dev-режиму

`make dev` запускає сервер з `TEMPL_DEV_MODE=true`: тексти шаблонів читаються з `templ_*.txt` у `$TMPDIR`. Звичайний `templ generate` (у `make generate/test/lint/build`) перегенеровує `*_templ.go` без них — **запущений dev-сервер після цього віддає порожні сторінки** (у лозі `templ: failed to get watched strings`). Не запускати ці таргети паралельно з `make dev`, а якщо запустили — перезапустити `make dev`.
