#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
  echo 'Usage: sh scripts/backup-local.sh /absolute/path/grading.dump' >&2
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

target=$1
if [ -e "$target" ]; then
  echo "Backup already exists: $target" >&2
  exit 1
fi

umask 077
parent=$(dirname "$target")
mkdir -p "$parent"
temporary=$(mktemp "$parent/.grading-backup.XXXXXXXX")
trap 'rm -f "$temporary"' EXIT
trap 'exit 130' INT TERM

compose exec -T postgres \
  pg_dump -U grading -d grading -Fc > "$temporary"
compose exec -T postgres \
  pg_restore --list - < "$temporary" > /dev/null
ln "$temporary" "$target"
echo "Backup created: $target"
