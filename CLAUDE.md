# Finance — CLAUDE.md

Персональний трекер активів (ОВДП, акції, інше) для двох користувачів. Сервер — старий ноутбук: мінімальне навантаження понад усе (ціль < 30 МБ RAM у простої, образ < 40 МБ).

## Стек

Go + chi, templ (SSR), htmx 2 (вендорна копія `web/static/htmx.min.js`), TypeScript 7 (`tsc` лише type-check) + esbuild (бандл), Tailwind v4 standalone CLI, templUI v1 (компоненти скопійовані CLI), ECharts (tree-shaken, SVG), SQLite (`modernc.org/sqlite`, `CGO_ENABLED=0`, WAL), argon2id, `log/slog`.

Node.js — тільки для збірки (typescript, esbuild, echarts). У рантаймі Node немає.

## Архітектура

Один Go-процес: HTTP-сервер (SSR на templ + htmx), SQLite у WAL-режимі, фонові горутини (прибирання сесій щогодини, щоденний бекап, синхронізація НБУ, збір даних фондів Інжур о 10:15). Жодних мікросервісів, черг, Redis, Postgres, ORM.

Потік запиту: `RequestID → realIP → logRequests → recover → securityHeaders → limitBody → mountBase(APP_BASE_PATH) → chi` → `web.Env` у context → `CrossOriginProtection` → `security.LoadUser` → `RequireAuth`/`RedirectIfAuthed` → хендлер → `templ`.

Бінарник: `server` (сервер), `server healthcheck`, `server create-user --username X`, `server backup-now`, `server fetch-inzhur --kind=price|dividend|backfill`.

## Структура

```
cmd/server/            main: підкоманди, graceful shutdown, фонові задачі
embed.go               //go:embed static (зібрані артефакти)
internal/core/          інфраструктура, без бізнес-логіки:
  config/              env → Config, валідація
  database/            Open (PRAGMA), Migrate; migrations/NNN_*.sql
  security/            паролі, сесії, користувачі, rate limiter, middleware, ClientIP
  backup/              VACUUM INTO + gzip + ротація + планувальник
  server/              роутер (реєструє модулі), middleware, статика, /healthz; e2e-тести
internal/modules/       фічі; модуль = один Go-пакет з однаковими файлами:
  <module>/models.go       сутності й типи
  <module>/calculator.go   чиста бізнес-логіка (без БД/HTTP), покрита тестами
  <module>/repository.go   SQL (Repository), видимість через access.Viewer
  <module>/schemas.go      форми: читання, валідація (web.FieldErrors), назви полів
  <module>/service.go      моделі сторінок (XxxPage) і їх збирання
  <module>/router.go       Register(router, deps) + хендлери
  <module>/*_page.templ    сторінки; інші .templ — компоненти модуля
  bonds/  deposits/  funds/ (Інжур)  overview/  auth/ (логін)  devui/ (/dev/ui)
  common/              спільне для модулів:
    app/     Deps{DB, Log, Config}: Now/Today, Render, Redirect, ServerError
    access/  Viewer (хто дивиться) + Scope «Мій/група» (cookie, POST /scope)
    money/   Kopecks, BasisPoints, PriceE4: парсинг, форматування, округлення
    dates/   календарні дати YYYY-MM-DD
    finmath/ XIRR
    web/     URL()/Asset()/IsHTMX, FieldErrors
    banks/   списки банків/брокерів
    ui/      обгортки компонентів (ui.Button…), layout/, templui/ (згенероване CLI)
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
| `make fetch-inzhur KIND=price\|dividend\|backfill` | зібрати ціну / дивіденд / історію дивідендів фондів Інжур у запущеному контейнері |

Go-інструменти (`templ`, `templui`) підключені як `tool` у go.mod: `go tool templ ...`.

## Конвенції

- **Згенеровані файли не комітимо**: `*_templ.go` і `static/` у .gitignore. Перед `go build`/`go test` — `make generate assets` (у `make build`/`make test` уже є).
- Модуль називається `finance`; `gofumpt` налаштований з `module-path: finance`.
- **Посилання**: тільки через `web.URL(ctx, "/path")` (і в Go, і в templ) — для href, `hx-*`, `action`, редиректів. Статика — `web.Asset(ctx, "css/app.css")` (додає `?v=<hash>`, кешується назавжди). Застосунок працює під `APP_BASE_PATH` (`/finance` у проді, може бути порожнім).
- **Гроші — INTEGER у копійках, ніколи не float.** Ціни сертифікатів фондів і дивіденди на сертифікат мають 4 знаки після коми — INTEGER у 1/10000 ₴ (`money.PriceE4`, колонки `*_e4`: 11,5866 ₴ → 115866; 1 коп. = 100). Дати — ISO 8601 у UTC (`strftime('%Y-%m-%dT%H:%M:%fZ','now')`), відображення в Europe/Kyiv. Архів/soft-delete — поле `status`.
- Таблиці SQLite — `STRICT`. Міграції: `internal/core/database/migrations/NNN_name.sql`, застосовуються при старті, кожна у своїй транзакції, облік у `schema_migrations`. Вже застосовану міграцію не редагуємо — тільки нова.
- Real IP: при `TRUSTED_PROXY=true` береться **крайній правий** `X-Forwarded-For` (його додає наш тунель; ліві записи клієнт може підробити) і записується в `r.RemoteAddr`. Читати через `security.ClientIP(r)`.
- Логи: `log/slog`, без паролів/токенів/query-рядків.

## UI

- **Сторінки й фічі ніколи не імпортують `components/templui/*` напряму** — тільки обгортки `internal/modules/common/ui` (`ui.Button`, `ui.FormField`, `ui.Card`, …). Новий templUI-компонент: `go tool templui add <name>` → обгортка в `ui/` → приклад на `/dev/ui`.
- templUI v1.13.2 (стабільна; v2 перейменовано на shadcn-templ і вона в beta). Код у `common/ui/templui/` — наш, але правимо його лише за потреби: `templui add` перезапише файли. JS компонентів — зовнішні файли `web/static/templui/js/*.min.js`, підключаються в `layout.Base` через `ui.Scripts()`; URL будує `utils.ScriptURL` (перевизначено в `server.New` під base path + хеш).
- **Дизайн-токени** — CSS-змінні в `web/css/app.css` (`--bg`, `--surface`, `--surface-2`, `--border`, `--text`, `--text-muted`, `--accent`, `--success`, `--danger`, `--warning`, `--info`, `--violet`). Tailwind-кольори: наші `bg/surface/surface-2/text/text-muted/success/danger/warning/info/violet` + templUI-імена (`background`, `card`, `muted`, `destructive`, …). **Акцент бренду = `primary`** (`accent` у templUI означає фон hover-стану). Жодних hex/`green-500` у наших компонентах.
- Цифри/гроші — клас `tabular-nums`.
- **Жодних inline-скриптів, `onclick=`, `style=""`** (CSP `'self'`). htmx налаштований через `<meta name="htmx-config">` (allowEval=false, selfRequestsOnly, без inline-стилів індикатора).
- `/dev/ui` — вітрина компонентів (лише `APP_ENV=development`).

## Графіки

- `ui.Chart(id, kind, ui.ChartData)` → `<div data-chart data-options>`; `web/ts/charts` ініціалізує, робить resize (ResizeObserver), dispose перед htmx-свопом і re-init після.
- Дані готує Go (`ui.ChartData`, значення вже у гривнях для відображення). У TS жодних фінансових розрахунків. Прапорці: `Stacked` (стовпці один на одному), `FitYAxis` (вісь не від нуля — ціна 11,5–11,7 ₴), `Step` (лінія сходинками — вкладені гроші стрибають).
- ECharts винесено в lazy-чанк (`static/js/chunks/`), вантажиться лише коли на сторінці є `[data-chart]`. Тултіп — `renderMode: "richText"` (HTML-тултіп потребує inline `style`, CSP його блокує).

## Авторизація

- **Серверні сесії з непрозорим токеном, без JWT/PASETO.** Токен 32 байти (`crypto/rand`), у cookie — base64url, у БД — лише SHA-256. Абсолютний TTL (`SESSION_TTL`) + idle TTL (`SESSION_IDLE_TTL`), `last_seen_at` оновлюється не частіше ніж раз на 5 хв, прибирання прострочених — щогодини. Нова сесія на кожен вхід; вихід видаляє сесію з БД.
- Cookie: `__Secure-finance_session` (prod) / `finance_session` (dev), `HttpOnly`, `Secure` (prod), `SameSite=Strict`, `Path=<base>`, без `Domain`.
- Паролі: argon2id, PHC-рядок, `security.DefaultParams` (64 МиБ, t=3, p=2); при вході хеш зі застарілими параметрами перераховується. Хешування серіалізоване (1 одночасно) — кожне займає 64 МиБ, а контейнер обмежений 128 МиБ. Довжина пароля 12–128. Імена користувачів нормалізуються до нижнього регістру (SQLite NOCASE не працює для кирилиці).
- Логін: однакова відповідь і час для «немає користувача» / «неправильний пароль» (фейкова перевірка хешу). Rate limit **in-memory** (`security.Limiter`): 5 невдалих спроб за 15 хв по username, 20 — по IP → блок 15 хв. Ліміт по IP ширший, бо через тунель обидва користувачі можуть мати один IP, і одруківки одного не мають блокувати іншого. Обрано замість таблиці, бо 2 користувачі й один процес; рестарт скидає лічильники — прийнятно.
- **CSRF**: `http.CrossOriginProtection` (Go 1.25+) на всіх запитах + `SameSite=Strict`. Він відхиляє state-changing запити з `Sec-Fetch-Site: cross-site/same-site` (усі сучасні браузери), а без цього заголовка — порівнює `Origin` з `Host`; origin з `APP_PUBLIC_URL` додано як довірений на випадок, якщо тунель переписує `Host`. Synchronizer-токен не потрібен.
- Middleware: `security.LoadUser` (користувач у context → `access.ViewerFrom(ctx)`), `security.RequireAuth` (редірект на login; для htmx — `HX-Redirect`), `security.RedirectIfAuthed` (для login).
- Користувачі без реєстрації: `server create-user --username X` (у Docker: `make create-user USERNAME=x`). Команда друкує час хешування — ним зручно підлаштувати `DefaultParams` під сервер (~200–400 мс).

### Реєстрації немає

Самореєстрацію видалено: користувачі створюються тільки командою `server create-user` (на сервері: `docker exec -it finance-finance-1 /server create-user --username X`). `/register` → 404.

## Деплой

Push/мерж у `main` → `.github/workflows/deploy.yml` на self-hosted runner `[self-hosted, finance]` (як у weather-forecast): checkout → копія `.env` з `$ENV_DIR` (дефолт `~/finance-env`) → `docker compose build` → `up -d --wait` (healthcheck) → `docker image prune`. **База й бекапи на сервері — лише поза workspace** (`HOST_DATA_DIR`, `HOST_BACKUP_DIR` в `.env`): `actions/checkout` робить `git clean -ffdx`. Проєкт compose завжди `finance` → контейнер `finance-finance-1`.

## ОВДП (`internal/modules/bonds`)

- **Папір ≠ покупка.** `bonds` + `bond_payments` — довідник з НБУ (`bank.gov.ua/depo_securities?json`, лише UAH): синхронізація при старті й щодня; рядки змінюються тільки коли щось змінилося в НБУ (інакше щоденний бекап не пропускався б). `bond_lots` — покупка (9 шт. разом = один актив).
- **Розрахунки тільки з графіка виплат НБУ**, не зі ставки: `rate_bp` (auk_proc) у багатьох паперів не збігається з купоном, купони змінюються з часом. Лоту належать виплати з датою **строго після** дати покупки; проданий лот — до дати продажу + сума продажу замість погашення.
- Усе похідне рахується в `CalculatePurchase`/`CalculatePortfolio` (calculator.go) і не зберігається: вкладено, разом до виплати, купони, отримано (дата ≤ сьогодні), залишилось, наступна виплата, кількість виплат, прибуток, дохідність (XIRR — float допустимий, це ставка, не гроші), реінвестовано (покупки з `funding=payouts`), вільний залишок = отримано − реінвестовано.
- **Статус не зберігається:** `sold` (є `sold_at`), `paid` (минула дата погашення), інакше `active`.
- **Видимість:** `group_id NULL` — особиста (лише власник), інакше спільна для групи власника. Правило — `access.Viewer.CanSeeSQL`/`InScopeSQL`, використовується в усіх читаннях/записах репозиторіїв. Спільну покупку редагує будь-хто з групи; зробити її знову особистою може лише власник. Групи: `server create-user --username X --group Назва`; міграція 002 поклала наявних користувачів у групу «Зоопарк».
- Календарні дати (`purchase_date`, `pay_date`, `maturity_date`, `sold_at`) — `YYYY-MM-DD`, порівнюються як текст.

## Депозити (`internal/modules/deposits`)

- Рушій відтворює виписку monobank (тест `TestMonobankStatement`, 48 нарахувань): проценти щодня на тіло × ставка / 365|366; гроші, внесені в день D, працюють з D+1; проведення 1-го числа й у день виплати (наступний день після місячної річниці відкриття, обрізаний до довжини місяця) та в день після закінчення; **нарахування = round(сума з дати відкриття) − вже проведене** (точні дроби `math/big`, без float); ПДФО й військовий збір — окремо з кожного нарахування, округлення half up. У червні–серпні 2026 банк рахував збір інакше (±1 коп. у 5 рядках) — з вересня збігається все.
- Режими: `payout` (щомісяця на картку), `capitalize` (до тіла), `end` (у кінці строку). Автопоповнення (сума + число місяця, з дати відкриття) генерується, не зберігається. Поповнення/зняття — `deposit_operations`; відкриття = перша операція. Дострокове закриття — `closed_at` + фактично отримана сума.
- Нічого похідного не зберігається: статус, тіло, нараховано/податки/чистими до сьогодні й за весь строк, наступна виплата, XIRR — з `CalculateDeposit`. Видимість — як у ОВДП (`access.Viewer`).

## Фонди Інжур (`internal/modules/funds`)

- **Фонд — рядок у `funds`, не код:** код (`inzhur_reit`), назва (як у постах Telegram — за нею парсер відрізняє фонди), чи є дивіденди, день виплати (10), податок (1400 = 9% ПДФО + 5% ВЗ), URL сторінки й каналу. Сторінка — `/inzhur/<код без inzhur_>`.
- **Користувач вводить лише поповнення** (`fund_deposits`: дата, сума, ціна купівлі на дату — з `fund_prices` або вручну, зберігається в рядку назавжди). Налаштування (`user_fund_settings`: авто-реінвест) і звірки з кабінетом (`fund_reconciliations`) — свої. **Кожен бачить і змінює лише свої рядки**: усі запити мають `owner_id = ?` (тест `TestFundDepositsArePrivate`). У режимі «група» картки й графіки — сума рушія по кожному члену групи (кожен зі своїми налаштуваннями), рядки поповнень — лише свої.
- **Ціни й дивіденди спільні** (`fund_prices`, `fund_dividends`), `source` = `auto`/`manual`, `updated_by` — хто ввів. Ручне значення має пріоритет: збирач його не перезаписує.
- **Рушій** (`calculator.go`, чиста функція): хронологічна симуляція до сьогодні. Сертифікати лише цілі, решта — кеш на рахунку (кеш спільний: наступна купівля використовує все). Дивіденд за місяць M — на сертифікати станом на останній будній день M (реєстр — останній робочий день місяця, FAQ Інжур), виплата 10-го наступного місяця або в найближчий будній день; валовий = сертифікати × ставка, вниз до копійки; податок 14% half up; чистий = валовий − податок (`net_per_cert` з посту лише перевіряє парсер). Авто-реінвест: купівля за ВЧА дня виплати (−0,25% до ціни купівлі, як у Інжур); якщо ВЧА того дня ще не збирали — за останньою відомою ціною з позначкою «приблизно». Звірка встановлює кількість (і кеш, якщо вказано), далі симуляція йде від неї. Оцінка — сертифікати × ВЧА + кеш (ціни продажу Інжур публічно не дає). Нічого з цього не зберігається.
- **Збір** (`collector.go`): ціна — щодня о 10:15 і при старті, якщо сьогоднішньої немає; дивіденди — щодня з 10 по 25 число, поки немає дивіденду за минулий місяць; бекфіл — вручну. `SourceClient`: таймаут 15 с, свій User-Agent, 3 спроби з паузою (без повтору на 4xx), ліміт відповіді 5 МБ. robots.txt Інжур дозволяє `/offer/`, у t.me його немає. Кожен запуск — рядок `fetch_runs` (`ok`/`no_change`/`parse_error`/`http_error`/`suspicious`); помилка лише логується, сумнівне число не зберігається. Через щоденну ціну база змінюється щодня — щоденний бекап більше не пропускається.
- **Сторінка фонду** (`inzhur_site.go`): Astro передає показники в props компонентів як JSON — парсимо `certificateNetAssetPrice` (ВЧА) та `initialInvestment` (ціна купівлі) з повною точністю; видимий текст округлений, його не використовуємо. Ціна, що змінилась більше ніж на 15% від попередньої, не зберігається (`suspicious`) — на сторінці фонду кнопка «Підтвердити» або ручне введення.
- **Telegram** (`telegram_channel.go`): `t.me/s/<канал>`, пагінація `?before=<id>`. Бачені формати — у коментарі `ParseDividendPost` і фікстурах `testdata/` (стиснуті справжні сторінки); пост без позначки «до/після податків» — `parse_error`, вводиться вручну.
- **Новий фонд Інжур** (MilTech, Energy — без дивідендів): нова міграція з `INSERT INTO funds(...)` (`has_dividends = 0`) і тест із фікстурою його сторінки (ті самі props?). Рушій, збір і сторінка працюють без змін; підвкладки фондів на `/inzhur` — коли фондів стане більше одного.

## Вкладки

`/` — Огляд (усі класи активів разом), `/bonds` — ОВДП (`/bonds/{id}` — редагування/видалення покупки), `/deposits` — депозити (`/deposits/{id}` — виписка), `/inzhur` — фонди Інжур (`/inzhur/reit`; `/inzhur/reit/deposits/{id}` — редагування поповнення). Новий клас активів (REIT) = новий модуль (скопіювати структуру deposits) + `Register` у `core/server/server.go` + пункт у `layout.navigation` + блок в Огляді. Перемикач «Мій / група» повертає на сторінку з Referer (тільки шлях під нашим base).

## Бекапи

`internal/core/backup`: щодня о `BACKUP_TIME` (Europe/Kyiv) — `VACUUM INTO` → `integrity_check` (read-only) → якщо SHA-256 = останній бекап, пропуск → інакше `finance-YYYY-MM-DD.db.gz` (tmp + fsync + rename) → ротація (N денних + перший бекап кожного з M місяців). Відновлення — README.

## Заборонено

- `float` для грошей (тільки INTEGER копійки).
- JWT/PASETO, токени в localStorage — лише серверні сесії.
- CDN, Google Fonts, будь-які зовнішні ресурси (CSP `'self'`).
- Inline `<script>`, `on*=`-атрибути, `style=""`, `unsafe-inline`, `eval`.
- Прямий імпорт `common/ui/templui/*` зі сторінок/фіч — тільки через `ui.*`.
- Захардкоджені шляхи без `web.URL`/`web.Asset`.
- React/Vue/Svelte/Alpine, Postgres, Redis, ORM, Node у рантаймі.
- Секрети в репозиторії (`.env` у .gitignore).

## Пастка dev-режиму

`make dev` запускає сервер з `TEMPL_DEV_MODE=true`: тексти шаблонів читаються з `templ_*.txt` у `$TMPDIR`. Звичайний `templ generate` (у `make generate/test/lint/build`) перегенеровує `*_templ.go` без них — **запущений dev-сервер після цього віддає порожні сторінки** (у лозі `templ: failed to get watched strings`). Не запускати ці таргети паралельно з `make dev`, а якщо запустили — перезапустити `make dev`.
