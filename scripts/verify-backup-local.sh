#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
  echo 'Usage: sh scripts/verify-backup-local.sh /absolute/path/grading.dump' >&2
  exit 2
fi
case "$1" in
  /*) ;;
  *) echo 'Backup path must be absolute' >&2; exit 2 ;;
esac
compose_file=${GRADING_COMPOSE_FILE:-compose.dev.yml}
if [ ! -f "$compose_file" ]; then
  echo "Compose file not found: $compose_file" >&2
  exit 2
fi
compose() {
  if [ -n "${GRADING_COMPOSE_ENV_FILE:-}" ]; then
    docker compose --env-file "$GRADING_COMPOSE_ENV_FILE" -f "$compose_file" "$@"
  else
    docker compose -f "$compose_file" "$@"
  fi
}
if [ ! -f "$1" ]; then
  echo "Backup not found: $1" >&2
  exit 1
fi

archive=$1
database="grading_backup_check_$(date +%s)_$$"
created=0
cleanup() {
  if [ "$created" -eq 1 ]; then
    compose exec -T postgres \
      dropdb --if-exists -U grading "$database" || \
      echo "Could not remove temporary database $database" >&2
  fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

compose exec -T postgres \
  createdb -U grading "$database"
created=1
compose exec -T postgres \
  pg_restore --single-transaction --no-owner --no-acl \
  -U grading -d "$database" - < "$archive"

counts=$(compose exec -T postgres \
  psql -v ON_ERROR_STOP=1 -At -U grading -d "$database" \
  -c 'SELECT (SELECT count(*) FROM catalog.task_versions), (SELECT count(*) FROM submissions.submissions)')
echo "Restore verified (task versions, submissions): $counts"
