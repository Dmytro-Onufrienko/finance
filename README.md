# finance

Персональний трекер активів (ОВДП, акції, інше) для двох користувачів. Поки що — фундамент: авторизація, порожній дашборд, UI-кіт, Docker, бекапи. Інтерфейс українською, час — Europe/Kyiv.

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
| `ALLOW_REGISTRATION` | `true` | вмикає `/register` (тимчасово) |
| `SESSION_TTL` | `720h` | абсолютний строк сесії |
| `SESSION_IDLE_TTL` | `168h` | строк сесії без активності |
| `TRUSTED_PROXY` | `true` | брати IP клієнта з `X-Forwarded-For` |
| `TZ` | `Europe/Kyiv` | часова зона |

## Користувачі

- Створити без реєстрації: `make create-user USERNAME=ім'я` (у контейнері; пароль вводиться без відображення). Локально: `go run ./cmd/server create-user --username ім'я`.
- Пароль: 12–128 символів. Ім'я: 3–64 символи без пробілів (літери, цифри, `._-@+`, тобто email теж підходить), без урахування регістру.

### Вимкнути / видалити реєстрацію

- Вимкнути: `ALLOW_REGISTRATION=false` і `docker compose up -d` — `/register` віддає 404, посилання зникає.
- Видалити код повністю: див. розділ «Видалення реєстрації» в `CLAUDE.md` (2 файли + 2 блоки).

## Деплой (Docker)

```sh
cp .env.example .env            # перевірити значення
mkdir -p data backups
sudo chown 65532:65532 data backups   # контейнер працює як distroless nonroot (uid 65532)
docker compose up -d --build
make create-user USERNAME=ім'я  # або зареєструватися на /finance/register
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

```sh
docker compose stop finance
mv data/finance.db data/finance.db.bad          # зберегти пошкоджену про всяк випадок
rm -f data/finance.db-wal data/finance.db-shm   # WAL старої БД не має застосуватися до нової
gunzip -c backups/finance-YYYY-MM-DD.db.gz > data/finance.db
sudo chown 65532:65532 data/finance.db          # на Linux
docker compose start finance
```

Процедура покрита тестом `internal/backup` (`TestRestore`) і перевірена вручну на контейнері.

## Ресурси

Виміряно на `docker compose` (arm64): образ 27.6 МБ, RAM у простої ~3.5 МБ, після логінів ~7 МБ (пам'ять argon2id одразу повертається ОС). `app.js` — 0.3 КБ gzip; ECharts вантажиться окремим чанком (~197 КБ gzip) лише на сторінках із графіками; `app.css` — 9.4 КБ gzip.
