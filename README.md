# Платформа проверки программных решений

Веб-приложение для сдачи и автоматической проверки решений на Python. Студент открывает условие задачи, отправляет исходный код и получает сохранённый результат проверки. Сейчас в интерфейсе доступна задача `maximum` версии 1.

## Что работает

- Вход и выход из учебной учётной записи через cookie-сессию. Пользователь видит только свои отправки.
- Просмотр условия задачи и открытых примеров. Версии задач и тесты хранятся в PostgreSQL; задача импортируется из JSON-файла.
- Редактор Python-кода и отправка решения. Черновик остаётся в поле редактора, пока открыта страница приложения.
- История отправок, окно с подробностями отдельного решения и автоматическое обновление статуса до появления результата. Повторный запрос с тем же ключом операции не создаёт вторую отправку.
- Асинхронная проверка: сервис сохраняет отправку и событие, издатель передаёт событие в RabbitMQ, отдельный worker запускает код на тестах и сохраняет вердикт.
- Изолированный запуск Python в Docker-контейнере с ограничениями времени, памяти, процессов и объёма вывода. Скрытые входные данные и эталоны не выдаются студенту.
- Вердикты для правильного и неправильного ответа, ошибки выполнения, превышения лимита и технического сбоя.

## Технологии и компоненты

| Компонент | Технологии | Назначение |
| --- | --- | --- |
| Веб-интерфейс | React 19, TypeScript 7, Vite 8 | Условие, редактор, отправка и история |
| Каталог | Go 1.26, HTTP API, pgx | Версии задач, импорт JSON, открытое условие и служебный пакет тестов |
| Сервис отправок | Go 1.26, HTTP API, pgx, Argon2id | Учётные записи, сессии, отправки, история и результаты |
| Издатель событий | Go, RabbitMQ | Доставка событий из PostgreSQL outbox в очередь |
| Worker | Go, RabbitMQ, Docker | Получение задания, запуск Python 3.13 и запись результата |
| Хранение | PostgreSQL 18 | Задачи, пользователи, отправки, результаты и outbox |

Для локальной разработки Docker Compose запускает PostgreSQL и RabbitMQ. Go-сервисы и Vite запускаются отдельными процессами на компьютере.

## Локальный запуск

Нужны Go **не ниже 1.26**, Node.js с npm и запущенный Docker Desktop с командой `docker compose`. Все команды ниже выполняются из корня репозитория.

### 1. Подготовить конфигурацию

Если файла `.env` ещё нет, скопируйте пример:

```sh
cp .env.example .env
```

Задайте в `.env` свои значения. Для локального запуска удобно использовать буквенно-цифровые пароли: тогда их не потребуется кодировать в URL. Токен каталога можно сгенерировать командой `openssl rand -hex 32` и вставить результат в `CATALOG_INTERNAL_TOKEN`.

```dotenv
POSTGRES_PASSWORD=yourLocalPostgresPassword
POSTGRES_PORT=5433
RABBITMQ_PASSWORD=yourLocalRabbitPassword
CATALOG_DATABASE_URL=postgres://grading:yourLocalPostgresPassword@127.0.0.1:5433/grading?sslmode=disable
SUBMISSIONS_DATABASE_URL=postgres://grading:yourLocalPostgresPassword@127.0.0.1:5433/grading?sslmode=disable
RABBITMQ_URL=amqp://grading:yourLocalRabbitPassword@127.0.0.1:5673/
CATALOG_URL=http://127.0.0.1:8081
CATALOG_INTERNAL_TOKEN=pasteGeneratedTokenHere
STUDENT1_PASSWORD=chooseAtLeast12Characters
STUDENT2_PASSWORD=chooseAnother12Characters
SUBMISSIONS_INSECURE_COOKIE=1
```

Значения паролей в URL должны совпадать с `POSTGRES_PASSWORD` и `RABBITMQ_PASSWORD`. Замените `CATALOG_INTERNAL_TOKEN` на сгенерированный токен длиной не менее 32 байт. `SUBMISSIONS_INSECURE_COOKIE=1` нужен только для локального HTTP. Файл `.env` не добавляется в репозиторий.

Перед запуском любой команды `go run` и Vite, которой нужны переменные окружения, загрузите `.env` **в соответствующем терминале**:

```sh
set -a
source .env
set +a
```

### 2. Запустить PostgreSQL и RabbitMQ

```sh
docker compose -f compose.dev.yml up -d postgres rabbitmq
```

На **новой базе** примените миграции по порядку, каждую один раз. При повторном запуске приложения этот шаг пропускается.

```sh
docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0001_catalog.sql
docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0002_submissions.sql
docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0003_worker_leases.sql
```

### 3. Загрузить данные и зависимости

Загрузите `.env` в текущем терминале, затем выполните:

```sh
go run ./cmd/catalog-seed
go run ./cmd/submissions-seed
docker pull python@sha256:758d04216452bb905dc25d2c34792b88c111eb4306b754a4cabb655293fca8a5
npm ci --prefix web
```

Первая команда импортирует `fixtures/tasks/max-v1.json`. Вторая создаёт `student1` и `student2` с паролями из `.env`. Повторный импорт той же версии задачи безопасен; повторный запуск создания пользователей **не меняет** их существующие пароли.

### 4. Запустить приложение

Откройте пять терминалов в корне репозитория. В каждом сначала загрузите `.env` командой из шага 1, затем запустите один процесс:

| Терминал | Команда |
| --- | --- |
| 1 — каталог | `go run ./cmd/catalog` |
| 2 — отправки | `go run ./cmd/submissions` |
| 3 — издатель событий | `go run ./cmd/outbox-publisher` |
| 4 — worker | `go run ./cmd/worker` |
| 5 — веб-интерфейс | `npm run dev --prefix web` |

Откройте [http://127.0.0.1:5173](http://127.0.0.1:5173), войдите как `student1` или `student2` с заданным паролем, отправьте Python-решение и дождитесь вердикта в истории. Для быстрой проверки каталога доступен [адрес задачи](http://127.0.0.1:8081/api/tasks/maximum/versions/1).

Vite направляет `/api/tasks` к каталогу на порту 8081, а `/api/session` и `/api/submissions` — к сервису отправок на порту 8082. PostgreSQL доступен локально на порту 5433, RabbitMQ — на 5673; его панель управления открывается на [http://127.0.0.1:15673](http://127.0.0.1:15673) под пользователем `grading` с паролем из `.env`.

Чтобы остановить фоновые контейнеры без удаления данных:

```sh
docker compose -f compose.dev.yml down
```

## Проверки и дополнительные сведения

```sh
go test ./...
go vet ./...
npm run build --prefix web
```

Подробности API, интеграционных проверок и ограничений песочницы приведены в [инструкции для разработки](docs/development.md).
