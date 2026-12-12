# Двухузловой стенд MVP

Это шаблон развёртывания на двух Linux VM. Управляющий узел запускает PostgreSQL, RabbitMQ, catalog, submissions, outbox publisher и HTTPS frontend через Docker Compose. Вычислительный узел запускает два экземпляра worker через systemd; каждый проверяет не более одного решения одновременно.

## Предварительные условия

- Управляющая VM: Docker Engine с Compose plugin, Go 1.26 для первичной настройки БД, приватный IP, DNS-имя, готовые TLS-сертификат и ключ. Рекомендуемая конфигурация из плана: 2 vCPU и 4 GiB RAM.
- Вычислительная VM: Docker Engine, Go 1.26 для сборки worker либо уже собранный под её Linux-архитектуру бинарный файл. Рекомендуемая конфигурация: 4 vCPU и 8 GiB RAM.
- На публичном интерфейсе управляющей VM открыт только TCP 443. TCP 5432, 5672 и 8081 доступны лишь вычислительной VM через изолированную приватную сеть или VPN; TCP 5433 и 15673 привязаны к loopback управляющего узла. Межузловые PostgreSQL, AMQP и HTTP-соединения в этом шаблоне не шифруются, поэтому приватную сеть нельзя выводить в недоверенную среду.
- В репозитории на управляющей VM создайте `.env.stand` из `.env.stand.example`. Замените все значения `replace-with-*`, согласуйте пароли внутри URL с соответствующими полями (используйте URL-безопасные символы), задайте фактический `CONTROL_PRIVATE_IP` и абсолютные пути к файлам TLS. Оставьте `.env.stand` вне Git и ограничьте доступ: `chmod 600 .env.stand`.

## Управляющая VM: первый запуск

Из корня проекта:

```sh
cp .env.stand.example .env.stand
# Заполните .env.stand и положите сертификат и ключ по указанным путям.
chmod 600 .env.stand
docker compose --env-file .env.stand -f compose.stand.yml up -d --wait postgres rabbitmq
```

Примените миграции по порядку. Повторно выполняйте эти команды только после проверки, что соответствующая миграция допускает повторный запуск:

```sh
for migration in db/migrations/0001_catalog.sql db/migrations/0002_submissions.sql db/migrations/0003_worker_leases.sql; do
  docker compose --env-file .env.stand -f compose.stand.yml exec -T postgres \
    psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < "$migration"
done
```

Создайте сервисные роли и начальные данные. Эти команды используют административный URL только для настройки, импорта задачи и создания двух учебных пользователей:

```sh
set -a
. ./.env.stand
set +a
go run ./cmd/db-roles
CATALOG_DATABASE_URL="$ADMIN_DATABASE_URL" go run ./cmd/catalog-seed
SUBMISSIONS_DATABASE_URL="$ADMIN_DATABASE_URL" go run ./cmd/submissions-seed
docker compose --env-file .env.stand -f compose.stand.yml up -d --build --wait
```

`CATALOG_INTERNAL_TOKEN` должен содержать не менее 32 байт. У `student1` и `student2` должны быть разные пароли. После запуска приложение доступно по `https://<ваше-DNS-имя>/`. Для обновления TLS-файлов после продления сертификата перезапустите контейнер web: `docker compose --env-file .env.stand -f compose.stand.yml restart web`.

## Вычислительная VM: worker

Скопируйте на VM исходники проекта или соберите бинарный файл под её Linux-архитектуру. В примере сборка выполняется из корня проекта на вычислительной VM:

```sh
go build -o /tmp/grading-worker ./cmd/worker
sudo install -m 0755 /tmp/grading-worker /usr/local/bin/grading-worker
sudo useradd --system --create-home --shell /usr/sbin/nologin grading-worker
sudo install -d -m 0700 /etc/grading-platform
sudo install -m 0600 deploy/worker.env.example /etc/grading-platform/worker.env
sudoedit /etc/grading-platform/worker.env
# Укажите приватный IP управляющей VM, пароли и тот же CATALOG_INTERNAL_TOKEN.
sudo docker pull python@sha256:758d04216452bb905dc25d2c34792b88c111eb4306b754a4cabb655293fca8a5
sudo install -m 0644 deploy/grading-worker@.service /etc/systemd/system/grading-worker@.service
sudo systemctl daemon-reload
sudo systemctl enable --now grading-worker@1.service grading-worker@2.service
```

Отредактируйте `/etc/grading-platform/worker.env` **до** включения служб. У системного пользователя worker есть доступ к группе `docker` через unit-файл; такой доступ даёт широкие права на вычислительной VM, поэтому на ней не должны работать недоверенные пользователи. Не включайте `PrivateTmp` для этих служб: Docker daemon должен видеть временный файл решения, который создаёт worker на хосте. Состояние: `systemctl status grading-worker@1.service grading-worker@2.service` и `journalctl -u 'grading-worker@*' -f`.

## Проверка и резервная копия

С управляющей VM или другого доверенного хоста с установленным Go проверьте HTTPS и полный цикл отправки. `smoke` создаёт два решения, а `loadcheck` добавляет ещё 30 решений в историю `student1`:

```sh
SMOKE_BASE_URL=https://example.com STUDENT1_PASSWORD='<пароль>' go run ./cmd/smoke
LOAD_BASE_URL=https://example.com STUDENT1_PASSWORD='<пароль>' go run ./cmd/loadcheck
```

Для разового резервного копирования и проверки восстановления на управляющей VM:

```sh
GRADING_COMPOSE_FILE=compose.stand.yml GRADING_COMPOSE_ENV_FILE=.env.stand \
  sh scripts/backup-local.sh /absolute/path/backups/grading.dump
GRADING_COMPOSE_FILE=compose.stand.yml GRADING_COMPOSE_ENV_FILE=.env.stand \
  sh scripts/verify-backup-local.sh /absolute/path/backups/grading.dump
```

Храните копии отдельно от VM и настройте расписание запуска после проверки стенда. Этот шаблон не включает автоматическое получение сертификатов, firewall-правила и саму инфраструктуру VM; их параметры зависят от выбранного окружения. До открытия публичного доступа проверьте firewall с внешнего хоста и запустите `smoke` по действительному DNS-имени.
