#!/usr/bin/env bash
# PersonaAR 专用 Postgres 逻辑备份：pg_dump custom format，并按保留天数轮转。
# 用法：deploy/backup-postgres.sh   （可选 env：BACKUP_DIR、KEEP_DAYS）
set -euo pipefail

BASE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COMPOSE_FILE="${BASE_DIR}/docker-compose.yml"
ENV_FILE="${BASE_DIR}/.env"
# shellcheck disable=SC1091
source "${BASE_DIR}/compose-env.sh"

BACKUP_DIR="${BACKUP_DIR:-${BASE_DIR}/backups}"
KEEP_DAYS="${KEEP_DAYS:-14}"

if ! docker compose version >/dev/null 2>&1; then
  echo "需要 Docker Compose v2（docker compose）" >&2
  exit 2
fi
if [ ! -f "${ENV_FILE}" ]; then
  echo "缺少 ${ENV_FILE}；请先从 .env.example 创建并填写部署配置" >&2
  exit 2
fi
if ! shared_data_enabled; then
  echo "此脚本只备份 COMPOSE_SHARED_DATA=1 启用的专用 Postgres；外部数据库请使用对应 pg_dump/快照" >&2
  exit 2
fi

compose() {
  docker compose -f "${COMPOSE_FILE}" -f "${SHARED_COMPOSE_FILE}" "$@"
}

pg_id="$(compose ps -q postgres)"
if [ -z "${pg_id}" ]; then
  echo "专用 Postgres 未运行；请先启动并完成健康检查" >&2
  exit 1
fi
state="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${pg_id}")"
if [ "${state}" != "healthy" ]; then
  echo "专用 Postgres 状态不是 healthy：${state}" >&2
  exit 1
fi

umask 077
mkdir -p "${BACKUP_DIR}"

stamp="$(date +%Y%m%d-%H%M%S)"
archive="${BACKUP_DIR}/persona-ar-postgres-${stamp}.dump"
if ! compose exec -T postgres sh -c 'PGPASSWORD="${POSTGRES_PASSWORD}" pg_dump -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" --format=custom --no-owner --no-privileges' > "${archive}"; then
  rm -f "${archive}"
  echo "pg_dump 失败" >&2
  exit 1
fi
if [ ! -s "${archive}" ]; then
  rm -f "${archive}"
  echo "pg_dump 输出为空：${archive}" >&2
  exit 1
fi
sha256sum "${archive}" > "${archive}.sha256"
find "${BACKUP_DIR}" -maxdepth 1 -type f \( -name 'persona-ar-postgres-*.dump' -o -name 'persona-ar-postgres-*.dump.sha256' \) -mtime "+${KEEP_DAYS}" -delete

echo "backup ok: ${archive} ($(du -h "${archive}" | cut -f1))"
