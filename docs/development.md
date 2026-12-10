# Локальная проверка каталога

1. Запустите Docker Desktop. Скопируйте `.env.example` в `.env` и задайте локальный пароль.
2. Запустите PostgreSQL: `docker compose -f compose.dev.yml up -d postgres`.
3. Примените миграции по порядку, каждую один раз:
   - `docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0001_catalog.sql`
   - `docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0002_submissions.sql`
4. Задайте `CATALOG_DATABASE_URL` с тем же паролем и портом, например `postgres://grading:your-password@127.0.0.1:5433/grading?sslmode=disable`.
5. Импортируйте задачу: `go run ./cmd/catalog-seed`. Повторный запуск с тем же файлом безопасен; изменение файла без увеличения версии отклоняется.
6. Запустите каталог: `go run ./cmd/catalog`. Откройте `http://127.0.0.1:8081/api/tasks/maximum/versions/1`.

Файл `.env` не добавляется в репозиторий. Приведённый порт доступен только на локальном интерфейсе. Эти настройки предназначены для разработки; отдельные учётные записи сервисов и закрытая сеть появятся в конфигурации стенда.

## Проверка хранения сессий

После миграции `0002_submissions.sql` выполните `SUBMISSIONS_TEST_DATABASE_URL="$CATALOG_DATABASE_URL" go test ./internal/auth -run TestPostgresSessionLifecycle -count=1`. Тест создаёт временного пользователя и удаляет его после проверки.
