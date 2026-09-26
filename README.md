# finance

Персональний трекер активів для двох користувачів: ОВДП, банківські депозити, фонд Inzhur REIT. Інтерфейс українською, час — Europe/Kyiv.

## Стек

Go 1.27 + `net/http`/chi · templ (SSR) · htmx 2 · TypeScript 7 (лише `tsc` для type-check) + esbuild · Tailwind CSS v4 (standalone CLI) · templUI v1 (скопійовані компоненти + наші обгортки) · Apache ECharts (tree-shaken, SVG) · SQLite (`modernc.org/sqlite`, pure Go, WAL) · argon2id · `log/slog`.

Node.js потрібен лише для збірки. У рантаймі — один статичний Go-бінарник у distroless-образі.

## Розробка

Потрібні: Go ≥ 1.27 (з `GOTOOLCHAIN=auto` підтягнеться сам), Node.js ≥ 22, make.

```sh
make tools          # Tailwind + golangci-lint у ./bin, npm ci
cp .env.example .env
make dev            # http://localhost:7331/finance/ — live reload
```

`make dev` запускає паралельно: `templ generate --watch` (перезапускає `go run` і перезавантажує браузер через проксі на :7331), `tailwindcss --watch`, `esbuild --watch`. Dev-значення (`APP_ENV=development`, `DB_PATH=./data/…`, `TRUSTED_PROXY=false`) Makefile підставляє сам поверх `.env`.

- Вітрина компонентів: `/finance/dev/ui` (тільки в development).
- Перевірки: `make typecheck lint test`. Збірка бінарника: `make build` → `bin/server`.
- Без префікса: `APP_BASE_PATH= make dev` → http://localhost:7331/.

## Змінні оточення

| Змінна | Приклад | Опис |
|---|---|---|
| `APP_ENV` | `production` | `development` \| `production` (JSON-логи, HSTS, Secure-cookie) |
| `APP_ADDR` | `:8080` | адреса HTTP-сервера |
| `APP_BASE_PATH` | `/finance` | префікс шляху; може бути порожнім |
| `APP_PUBLIC_URL` | `https://alit-home.serveousercontent.com/finance` | публічна адреса (довірений origin для CSRF) |
| `DB_PATH` | `/data/finance.db` | файл SQLite |
| `BACKUP_DIR` | `/backups` | тека бекапів |
| `BACKUP_TIME` | `03:00` | час щоденного бекапу (Europe/Kyiv) |
| `BACKUP_KEEP_DAILY` | `14` | скільки останніх щоденних бекапів тримати |
| `BACKUP_KEEP_MONTHLY` | `12` | скільки місячних (перший бекап місяця) |
| `SESSION_TTL` | `720h` | абсолютний строк сесії |
| `SESSION_IDLE_TTL` | `168h` | строк сесії без активності |
| `TRUSTED_PROXY` | `true` | брати IP клієнта з `X-Forwarded-For` |
| `TZ` | `Europe/Kyiv` | часова зона |

## Користувачі

- Створити: `make create-user USERNAME=ім'я` (у контейнері; пароль вводиться без відображення). Локально: `go run ./cmd/server create-user --username ім'я`.
- Пароль: 12–128 символів. Ім'я: 3–64 символи без пробілів (літери, цифри, `._-@+`, тобто email теж підходить), без урахування регістру.

## Фонд Inzhur REIT

Користувач вводить лише поповнення (дата + сума). Ціну сертифіката (ВЧА і ціну купівлі) застосунок щодня о 10:15 бере зі сторінки фонду [inzhur.reit/offer/inzhur-reit](https://www.inzhur.reit/offer/inzhur-reit), а дивіденд за місяць — з публічного каналу [t.me/s/InzhurREIT](https://t.me/s/InzhurREIT) (з 10 по 25 число, поки не знайдено). Тільки публічні сторінки, без логіна в кабінет. Кожен запуск записується в таблицю `fetch_runs`.

- Зібрати зараз: `make fetch-inzhur KIND=price` (або `dividend`) у контейнері; локально `go run ./cmd/server fetch-inzhur --kind=price`.
- Історія дивідендів до найранішого поповнення: `make fetch-inzhur KIND=backfill` (сторінки каналу з паузою 3 с). Пости до 2026 року не кажуть, сума до чи після податків, — такі місяці не зберігаються, їх вводять вручну на сторінці фонду.
- Контейнеру потрібен вихідний доступ в інтернет (HTTPS до `www.inzhur.reit`, `t.me`). У `compose.yaml` мережа за замовчуванням (bridge) — він є; якщо колись обмежуватимете мережу, дозвольте ці два хости.

## Деплой

**Автоматично:** кожен push / мерж PR у `main` → GitHub Actions (`.github/workflows/deploy.yml`) на self-hosted runner'і домашнього сервера: checkout → `docker compose build` → `docker compose up -d --wait` (чекає, поки healthcheck стане healthy) → прибирання старих образів. Вручну: вкладка Actions → Deploy → Run workflow.

### Одноразове налаштування сервера

1. **Runner.** Зареєструвати self-hosted runner для цього репозиторію (GitHub → Settings → Actions → Runners → New self-hosted runner) з міткою `finance` — так само, як для weather-forecast. Runner на особистому акаунті прив'язаний до одного репозиторію, тож потрібен окремий (можна на тому ж сервері, в іншій папці). Користувач runner'а має бути в групі `docker`.
2. **Env і дані — поза workspace runner'а** (`actions/checkout` видаляє все, чого немає в git, зокрема базу):
   ```sh
   mkdir -p ~/finance-env ~/finance-data/data ~/finance-data/backups
   sudo chown 65532:65532 ~/finance-data/data ~/finance-data/backups   # distroless nonroot
   cp .env.example ~/finance-env/.env   # і відредагувати
   ```
   У `~/finance-env/.env` обов'язково абсолютні `HOST_DATA_DIR=/home/<user>/finance-data/data` і `HOST_BACKUP_DIR=/home/<user>/finance-data/backups` — workflow без них зупиниться. Інша папка для env: змінна репозиторію `ENV_DIR` (Settings → Secrets and variables → Actions → Variables).
3. Якщо застосунок уже запускався вручну — перенести `data/finance.db` і `backups/` у ці папки, зупинивши контейнер.

Команди на сервері (контейнер завжди `finance-finance-1`):

```sh
docker exec -it finance-finance-1 /server create-user --username ім'я
docker exec finance-finance-1 /server backup-now
docker exec finance-finance-1 /server fetch-inzhur --kind=backfill
```

### Вручну (без CI)

```sh
cp .env.example .env            # вказати HOST_DATA_DIR / HOST_BACKUP_DIR
docker compose up -d --build --wait
```

Контейнер слухає лише `127.0.0.1:8080` — назовні його відкриває тунель.

### Тунель / реверс-проксі

Застосунок доступний за `https://alit-home.serveousercontent.com/finance` і сам працює під префіксом `/finance` (`APP_BASE_PATH`). TLS термінує тунель; застосунок слухає звичайний HTTP.

- Тунель має проксувати **весь шлях `/finance…` без зміни** на `http://127.0.0.1:8080` (префікс не обрізати — застосунок сам його очікує).
- Тунель має додавати `X-Forwarded-For` (IP клієнта в кінець списку) і `X-Forwarded-Proto: https`. При `TRUSTED_PROXY=true` застосунок бере **крайній правий** IP з `X-Forwarded-For` (для rate limit і логів). Якщо тунель цей заголовок не додає — став `TRUSTED_PROXY=false`, інакше клієнт зможе підробити свій IP.
- Бажано зберігати `Host`; якщо тунель його переписує, CSRF-захист усе одно працює завдяки `Sec-Fetch-Site` і довіреному origin з `APP_PUBLIC_URL`.

Приклад для serveo (SSH-тунель на локальний порт):

```sh
ssh -R alit-home:80:127.0.0.1:8080 serveo.net
```

## Бекапи

Робить сам застосунок (горутина-планувальник, без cron):

- щодня о `BACKUP_TIME` (Europe/Kyiv) — консистентна копія через `VACUUM INTO`, `PRAGMA integrity_check` на копії;
- якщо вміст ідентичний останньому бекапу (SHA-256) — новий файл **не** створюється;
- інакше — `BACKUP_DIR/finance-YYYY-MM-DD.db.gz` (запис у `.tmp` + fsync + rename);
- ротація: `BACKUP_KEEP_DAILY` останніх + перший бекап кожного з `BACKUP_KEEP_MONTHLY` останніх місяців;
- результат (створено / пропущено / помилка) — у логах.

Вручну: `make backup-now` (у контейнері) або `server backup-now`.

> Копіюйте папку `backups/` поза ноутбук (інший диск, хмара — напр. `rclone sync backups remote:finance-backups` за розкладом). Застосунок цього не робить.

### Відновлення

На сервері `data/` і `backups/` нижче — це `HOST_DATA_DIR` і `HOST_BACKUP_DIR` (напр. `~/finance-data/…`), а команди `docker compose` виконуються з workspace runner'а або замінюються на `docker stop/start finance-finance-1`.

```sh
docker compose stop finance
mv data/finance.db data/finance.db.bad          # зберегти пошкоджену про всяк випадок
rm -f data/finance.db-wal data/finance.db-shm   # WAL старої БД не має застосуватися до нової
gunzip -c backups/finance-YYYY-MM-DD.db.gz > data/finance.db
sudo chown 65532:65532 data/finance.db          # на Linux
docker compose start finance
```

Процедура покрита тестом `internal/core/backup` (`TestRestore`) і перевірена вручну на контейнері.

## Ресурси

Виміряно на `docker compose` (arm64): образ 29.4 МБ (з модулем Інжур), RAM у простої ~3.5 МБ, після логінів ~7 МБ (пам'ять argon2id одразу повертається ОС). `app.js` — 0.3 КБ gzip; ECharts вантажиться окремим чанком (~197 КБ gzip) лише на сторінках із графіками; `app.css` — 9.4 КБ gzip.
