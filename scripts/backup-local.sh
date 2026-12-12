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
if [ ! -f compose.dev.yml ]; then
  echo 'Run this command from the repository root' >&2
  exit 2
fi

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

docker compose -f compose.dev.yml exec -T postgres \
  pg_dump -U grading -d grading -Fc > "$temporary"
docker compose -f compose.dev.yml exec -T postgres \
  pg_restore --list - < "$temporary" > /dev/null
ln "$temporary" "$target"
echo "Backup created: $target"
