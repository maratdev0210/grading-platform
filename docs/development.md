# Локальная проверка каталога

1. Запустите Docker Desktop. Скопируйте `.env.example` в `.env` и задайте локальный пароль.
2. Запустите PostgreSQL: `docker compose -f compose.dev.yml up -d postgres`.
3. Примените миграции по порядку, каждую один раз:
   - `docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0001_catalog.sql`
   - `docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0002_submissions.sql`
   - `docker compose -f compose.dev.yml exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0003_worker_leases.sql`
4. Задайте `CATALOG_DATABASE_URL` с тем же паролем и портом, например `postgres://grading:your-password@127.0.0.1:5433/grading?sslmode=disable`.
5. Импортируйте задачу: `go run ./cmd/catalog-seed`. Повторный запуск с тем же файлом безопасен; изменение файла без увеличения версии отклоняется.
6. Запустите каталог: `go run ./cmd/catalog`. Откройте `http://127.0.0.1:8081/api/tasks/maximum/versions/1`.

Каталог выдаёт worker полный пакет тестов через `GET /internal/tasks/{taskId}/versions/{version}`. Маршрут включается только при заданном `CATALOG_INTERNAL_TOKEN` длиной не менее 32 байт и требует заголовок `Authorization: Bearer <token>`. Пакет содержит все тесты, лимиты и SHA-256 неизменяемых данных проверки; состояние приёма новых решений на этот хеш не влияет. Один и тот же токен передавайте каталогу и worker через окружение, не публикуйте его. Проверка на локальной базе после импорта задачи: `CATALOG_TEST_DATABASE_URL="$CATALOG_DATABASE_URL" go test ./internal/catalog -run TestPostgresInternalAndPublicTaskViews -count=1`.

Файл `.env` не добавляется в репозиторий. Приведённый порт доступен только на локальном интерфейсе. Эти настройки предназначены для разработки; отдельные учётные записи сервисов и закрытая сеть появятся в конфигурации стенда.

## Проверка хранения сессий

После миграции `0002_submissions.sql` выполните `SUBMISSIONS_TEST_DATABASE_URL="$CATALOG_DATABASE_URL" go test ./internal/auth -run TestPostgresSessionLifecycle -count=1`. Тест создаёт временного пользователя и удаляет его после проверки.

## Учебные учётные записи и вход

В локальном окружении задайте `SUBMISSIONS_DATABASE_URL` равным адресу базы из `CATALOG_DATABASE_URL`, а также два разных пароля не короче 12 байт в `STUDENT1_PASSWORD` и `STUDENT2_PASSWORD`. Затем выполните `go run ./cmd/submissions-seed`. Команда создаёт `student1` и `student2`; повторный запуск не меняет существующие пароли.

Для локального HTTP запустите `SUBMISSIONS_INSECURE_COOKIE=1 go run ./cmd/submissions`. Сервис слушает порт 8082. `POST /api/session` принимает JSON с `username` и `password`, `GET /api/session` проверяет сессию, `DELETE /api/session` завершает её. Режим `SUBMISSIONS_INSECURE_COOKIE=1` допустим только локально; при HTTPS cookie всегда должен быть Secure.

Сервис также принимает `POST /api/submissions` с действующей cookie-сессией, заголовком `Idempotency-Key` и JSON-полями `taskId`, `taskVersion`, `language`, `source`. Пример: `{"taskId":"maximum","taskVersion":1,"language":"python","source":"print(7)\n"}`. Перед записью сервис запрашивает версию задачи у каталога по `CATALOG_URL` (по умолчанию `http://127.0.0.1:8081`), поэтому каталог должен быть запущен. При первом приёме возвращается `202 Accepted` с `id`, `runId` и заголовком `Location` для чтения статуса; при повторе с тем же ключом и кодом — `200 OK` с тем же адресом, даже если версия позже закрылась. Для другого кода с прежним ключом возвращается `409` и заголовок `X-Error-Code: idempotency_conflict`; новая отправка в закрытую версию возвращает `409` и `X-Error-Code: task_closed`, после чего веб-клиент перечитывает условие.

`GET /api/submissions` возвращает историю текущего пользователя. Параметры `limit` (1–100, по умолчанию 20) и `offset` (от 0) задают страницу. `GET /api/submissions/{id}` возвращает исходный код и общий результат указанного решения только его владельцу; для чужого или неизвестного идентификатора сервис отвечает `404`. Скрытые тесты в ответах отсутствуют.

Полный тест HTTP-входа с реальной базой: `SUBMISSIONS_TEST_DATABASE_URL="$SUBMISSIONS_DATABASE_URL" go test ./internal/auth -run TestPostgresHTTPLoginAndLogout -count=1`.

## Проверка приёма решений

После миграции `0002_submissions.sql` выполните `SUBMISSIONS_TEST_DATABASE_URL="$SUBMISSIONS_DATABASE_URL" go test ./internal/submissions -run TestPostgresCreateIsAtomicAndIdempotent -count=1`. Тест проверяет создание решения, запуска проверки и события в одной транзакции, повторные запросы с тем же ключом и конфликт при изменении исходного кода. Тестовые записи удаляются после выполнения.

## Очередь проверки

Запустите RabbitMQ: `docker compose -f compose.dev.yml up -d rabbitmq`. Локальный AMQP-порт — `127.0.0.1:5673`, панель управления — `http://127.0.0.1:15673`. Пользователь — `grading`; пароль берётся из `RABBITMQ_PASSWORD` в `.env`, а если переменная не задана — `grading-local-dev`. Доступ к портам ограничен локальным интерфейсом.

Задайте `RABBITMQ_URL`, например `amqp://grading:grading-local-dev@127.0.0.1:5673/`, и запустите `go run ./cmd/outbox-publisher` с ранее заданным `SUBMISSIONS_DATABASE_URL`. Процесс переносит события из таблицы outbox в долговечную очередь `grading.evaluate` и отмечает их доставленными только после подтверждения RabbitMQ. При ошибке событие остаётся доступным для повторной отправки. Пока worker не запущен, сообщения останутся в очереди.

Для интеграционных проверок используйте `SUBMISSIONS_TEST_DATABASE_URL="$SUBMISSIONS_DATABASE_URL" go test ./internal/outbox -run TestPostgresOutboxRetriesAfterPublishFailure -count=1` и `RABBITMQ_TEST_URL="$RABBITMQ_URL" go test ./internal/outbox -run TestRabbitPublisherConfirmsPersistentMessage -count=1`. Второй тест создаёт отдельную временную очередь и удаляет её после проверки.

## Изолированный запуск Python

Runner использует закреплённый digest образа Python 3.13 Alpine. Перед локальной проверкой загрузите образ: `docker pull python@sha256:758d04216452bb905dc25d2c34792b88c111eb4306b754a4cabb655293fca8a5`. Затем выполните `RUNNER_TEST_DOCKER=1 go test ./internal/runner -run TestDockerRunnerOutcomes -count=1 -v`. Тесты запускают код в отдельных контейнерах и проверяют правильный ответ, исключение, запрет записи в корневую файловую систему и лимиты времени, памяти и вывода.

Контейнер запускается без сети и привилегий, с файловой системой только для чтения, временным `/tmp` и ограничениями CPU, памяти и числа процессов. Runner также не принимает лимиты выше собственных защитных максимумов. Docker должен быть доступен только на выделенном хосте worker; не передавайте Docker socket в публичные сервисы.

## Состояние проверки worker

Миграция `0003_worker_leases.sql` добавляет временный захват запуска проверки. Worker может атомарно забрать запуск, продлить срок захвата, вернуть его в очередь при временной ошибке и сохранить общий вердикт с результатами тестов одной транзакцией. Повторно доставленное сообщение не создаёт вторую проверку, а старый worker не может записать результат после перезахвата. Локальная интеграционная проверка: `WORKER_TEST_DATABASE_URL="$SUBMISSIONS_DATABASE_URL" go test ./internal/worker -run TestPostgresRunLeaseAndCompletion -count=1 -v`.

Если пакет тестов отсутствует, повреждён или не соответствует версии отправки, worker завершает запуск со статусом `technical_error` и пустой оценкой (`score: null`). Это означает сбой инфраструктуры, а не неправильное решение студента. Ошибки доступа к каталогу или Docker продолжают повторяться, чтобы временная недоступность не превращалась в оценку программы.

## Запуск worker

Запустите каталог с `CATALOG_INTERNAL_TOKEN`, затем PostgreSQL и RabbitMQ. Для worker задайте `SUBMISSIONS_DATABASE_URL`, `RABBITMQ_URL`, `CATALOG_URL=http://127.0.0.1:8081` и тот же `CATALOG_INTERNAL_TOKEN`, после чего выполните `go run ./cmd/worker`. Отдельно запустите `go run ./cmd/outbox-publisher` с его переменными окружения. Worker получает сообщение из `grading.evaluate`, проверяет полный пакет тестов и его хеш, запускает Python в Docker, сохраняет итог и только затем подтверждает сообщение. При временной ошибке он удерживает сообщение и повторяет попытку; после сбоя процесса RabbitMQ доставит его снова.

Сквозная локальная проверка: `WORKER_E2E_DATABASE_URL="$SUBMISSIONS_DATABASE_URL" WORKER_E2E_RABBITMQ_URL="$RABBITMQ_URL" RUNNER_TEST_DOCKER=1 go test ./internal/worker -run TestWorkerEndToEnd -count=1 -v`. Она использует отдельного временного пользователя и допускает запуск только при пустой очереди и отсутствии чужих ожидающих событий outbox.

## Веб-интерфейс

Установите зависимости командой `npm ci --prefix web`, затем запустите `npm run dev --prefix web` и откройте `http://127.0.0.1:5173`. Vite направляет `/api/tasks` в каталог на порту 8081, а `/api/session` и `/api/submissions` — в сервис решений на порту 8082. Для входа нужны учётные записи из `cmd/submissions-seed`. Чтобы решения переходили из очереди в итоговый статус, запустите также outbox publisher и worker.

Интерфейс MVP показывает одну задачу `maximum` версии 1, принимает Python-код и отображает историю текущего пользователя. Сборка статических файлов: `npm run build --prefix web`; результат находится в `web/dist` и не добавляется в репозиторий. При размещении сборки на сервере маршруты `/api/tasks`, `/api/session` и `/api/submissions` нужно направить к соответствующим Go-сервисам через один домен.

## Сквозная smoke-проверка

После запуска всех сервисов и веб-интерфейса загрузите `.env` в текущий терминал (`set -a; source .env; set +a`) и выполните `go run ./cmd/smoke`. Команда обращается к `http://127.0.0.1:5173` через публичные маршруты Vite, проверяет доступность задачи, входит как `student1`, отправляет правильное и ошибочное решения и ожидает вердикты `accepted` и `wrong_answer` в течение 90 секунд. Для другого адреса задайте `SMOKE_BASE_URL` без пути. Требуется `STUDENT1_PASSWORD` от созданной ранее учётной записи. Каждый запуск добавляет две отправки в историю `student1`.

## Короткие команды для локального запуска

Создайте `.env` из `.env.example`, замените все пароли и служебный токен, а в URL базы и RabbitMQ укажите те же пароли. При смене `POSTGRES_PORT` обновите и URL базы. Для первого запуска на новой базе выполните `make bootstrap`: команда поднимет PostgreSQL и RabbitMQ, применит три миграции, импортирует задачу, создаст учебные учётные записи, загрузит образ Python и установит зависимости веб-клиента. **Не запускайте `make bootstrap` повторно на уже мигрированной базе**: SQL-миграции рассчитаны на однократное применение.

После первичной подготовки используйте `make infra-up`, затем `make dev`. Последняя команда собирает четыре Go-процесса во временной директории, запускает их вместе с Vite и останавливает по Ctrl+C. В другом терминале можно выполнить `make smoke`. `make infra-down` остановит PostgreSQL и RabbitMQ, сохранив их данные. Если меняется пароль существующей учебной учётной записи в `.env`, повторный `make seed` не обновит пароль в базе.

## Нагрузочная проверка приёма

На запущенном приложении выполните `make loadcheck`. Команда входит как `student1` и одновременно отправляет 30 решений через публичный API (по умолчанию через Vite на `http://127.0.0.1:5173`; другой адрес можно задать через `LOAD_BASE_URL`). Она измеряет время от начала каждого запроса до чтения ответа `202 Accepted`, выводит долю ответов не дольше 2 секунд и p95. Критерий пройден, если все 30 запросов приняты и минимум 29 из них получили подтверждение за 2 секунды. Проверка не ждёт вердиктов: время проверки кода измеряется отдельно. Каждый запуск добавляет 30 отправок в историю `student1`; запускайте его на тестовом стенде.

## Контейнерная сборка управляющего узла

После первичной подготовки базы через `make bootstrap` можно запустить каталог, сервис отправок, издатель событий и собранный веб-клиент в контейнерах: сначала остановите локальный `make dev`, затем выполните `make control-up`. Команда накладывает `compose.control.yml` на `compose.dev.yml`, собирает образы и открывает приложение на `http://127.0.0.1:5173`. PostgreSQL, RabbitMQ и служебные Go API остаются доступными только через локальные порты; внутри Compose сервисы обращаются друг к другу по именам. Пароли в URL для этой конфигурации должны состоять из символов, допустимых в URL, без дополнительного кодирования.

Worker не входит в этот Compose-файл: запустите его отдельно на доверенном хосте командой `set -a; . ./.env; set +a; go run ./cmd/worker`. Для проверки выполните `make smoke`; для остановки контейнеров — `make control-down`. Эта конфигурация предназначена для локальной проверки образов. Размещение на двух VM, HTTPS, закрытая служебная сеть и резервное копирование будут оформлены отдельно.
