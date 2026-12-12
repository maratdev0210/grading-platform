.PHONY: help infra-up infra-down migrate roles seed deps bootstrap dev smoke loadcheck control-up control-down

COMPOSE := docker compose -f compose.dev.yml
CONTROL_COMPOSE := docker compose -f compose.dev.yml -f compose.control.yml
PYTHON_IMAGE := python@sha256:758d04216452bb905dc25d2c34792b88c111eb4306b754a4cabb655293fca8a5

help:
	@echo 'make infra-up   Start PostgreSQL and RabbitMQ'
	@echo 'make bootstrap  First run only: start infra, migrate, set up roles, seed data and dependencies'
	@echo 'make roles      Create or update restricted PostgreSQL service roles'
	@echo 'make dev        Run the four Go processes and Vite in one terminal'
	@echo 'make smoke      Submit two solutions and check their verdicts'
	@echo 'make loadcheck  Measure 30 concurrent submission acknowledgements'
	@echo 'make control-up Build and run the local containerized control plane'
	@echo 'make control-down Stop the containerized control plane and infrastructure'
	@echo 'make infra-down Stop PostgreSQL and RabbitMQ without deleting data'

infra-up:
	@test -f .env || { echo 'Create .env from .env.example first' >&2; exit 1; }
	$(COMPOSE) up -d --wait postgres rabbitmq

infra-down:
	$(COMPOSE) down

# These SQL files are applied once to a new database. Do not rerun this target.
migrate:
	$(COMPOSE) exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0001_catalog.sql
	$(COMPOSE) exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0002_submissions.sql
	$(COMPOSE) exec -T postgres psql -v ON_ERROR_STOP=1 --single-transaction -U grading -d grading -f - < db/migrations/0003_worker_leases.sql

seed:
	@test -f .env || { echo 'Create .env from .env.example first' >&2; exit 1; }
	@set -eu; set -a; . ./.env; set +a; CATALOG_DATABASE_URL="$$ADMIN_DATABASE_URL" go run ./cmd/catalog-seed; SUBMISSIONS_DATABASE_URL="$$ADMIN_DATABASE_URL" go run ./cmd/submissions-seed

roles:
	@test -f .env || { echo 'Create .env from .env.example first' >&2; exit 1; }
	@set -eu; set -a; . ./.env; set +a; go run ./cmd/db-roles

deps:
	docker pull $(PYTHON_IMAGE)
	npm ci --prefix web

bootstrap: infra-up migrate roles seed deps

dev:
	@sh scripts/dev-local.sh

smoke:
	@test -f .env || { echo 'Create .env from .env.example first' >&2; exit 1; }
	@set -eu; set -a; . ./.env; set +a; go run ./cmd/smoke

loadcheck:
	@test -f .env || { echo 'Create .env from .env.example first' >&2; exit 1; }
	@set -eu; set -a; . ./.env; set +a; go run ./cmd/loadcheck

control-up:
	@test -f .env || { echo 'Create .env from .env.example first' >&2; exit 1; }
	$(CONTROL_COMPOSE) up -d --build --wait postgres rabbitmq catalog submissions outbox-publisher web

control-down:
	$(CONTROL_COMPOSE) down
