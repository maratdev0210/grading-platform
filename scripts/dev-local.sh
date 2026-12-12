#!/bin/sh
set -eu

if [ ! -f .env ]; then
  echo 'Create .env from .env.example first' >&2
  exit 1
fi
if [ ! -f web/node_modules/vite/bin/vite.js ]; then
  echo 'Run make deps first to install web dependencies' >&2
  exit 1
fi

set -a
. ./.env
set +a

if [ -z "${CATALOG_DATABASE_URL:-}" ] || [ -z "${SUBMISSIONS_DATABASE_URL:-}" ] ||
   [ -z "${RABBITMQ_URL:-}" ] || [ -z "${CATALOG_INTERNAL_TOKEN:-}" ]; then
  echo 'Set CATALOG_DATABASE_URL, SUBMISSIONS_DATABASE_URL, RABBITMQ_URL and CATALOG_INTERNAL_TOKEN in .env' >&2
  exit 1
fi

build_dir=$(mktemp -d "${TMPDIR:-/tmp}/grading-platform.XXXXXX")
pids=''
cleanup() {
  trap - EXIT INT TERM
  for pid in $pids; do
    kill "$pid" 2>/dev/null || true
  done
  for pid in $pids; do
    wait "$pid" 2>/dev/null || true
  done
  rm -rf "$build_dir"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

for service in catalog submissions outbox-publisher worker; do
  go build -o "$build_dir/$service" "./cmd/$service"
done

"$build_dir/catalog" & catalog_pid=$!; pids="$pids $catalog_pid"
"$build_dir/submissions" & submissions_pid=$!; pids="$pids $submissions_pid"
"$build_dir/outbox-publisher" & outbox_pid=$!; pids="$pids $outbox_pid"
"$build_dir/worker" & worker_pid=$!; pids="$pids $worker_pid"
(cd web && exec node node_modules/vite/bin/vite.js) & web_pid=$!; pids="$pids $web_pid"

echo 'Local app: http://127.0.0.1:5173 (Ctrl+C stops all five processes)'
while :; do
  for pid in $pids; do
    if ! kill -0 "$pid" 2>/dev/null; then
      echo "A local process ($pid) exited; stopping the others" >&2
      wait "$pid" 2>/dev/null || true
      exit 1
    fi
  done
  sleep 1
done
