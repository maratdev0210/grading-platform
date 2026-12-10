# Локальная проверка каталога

1. Запустите Docker Desktop. Скопируйте `.env.example` в `.env` и задайте локальный пароль.
2. Запустите PostgreSQL: `docker compose -f compose.dev.yml up -d postgres`.
3. Примените схему: `docker compose -f compose.dev.yml exec -T postgres psql -U grading -d grading < db/migrations/0001_catalog.sql`.
4. Задайте `CATALOG_DATABASE_URL` с тем же паролем и портом, например `postgres://grading:your-password@127.0.0.1:5433/grading?sslmode=disable`.
5. Импортируйте задачу: `go run ./cmd/catalog-seed`. Повторный запуск с тем же файлом безопасен; изменение файла без увеличения версии отклоняется.
6. Запустите каталог: `go run ./cmd/catalog`. Откройте `http://127.0.0.1:8081/api/tasks/maximum/versions/1`.

Файл `.env` не добавляется в репозиторий. Приведённый порт доступен только на локальном интерфейсе. Эти настройки предназначены для разработки; отдельные учётные записи сервисов и закрытая сеть появятся в конфигурации стенда.
