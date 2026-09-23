# finance

Персональний трекер активів (ОВДП, акції, інше) для двох користувачів.

## Деплой (Docker)

```sh
cp .env.example .env            # перевірити значення
mkdir -p data backups
sudo chown 65532:65532 data backups   # контейнер працює як distroless nonroot (uid 65532)
docker compose up -d --build
make create-user USERNAME=ім'я  # або зареєструватися через /finance/register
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
