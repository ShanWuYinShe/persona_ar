#!/usr/bin/env bash
# 在停写窗口把 deploy/data 文件数据校验并导入已配置的 Postgres。
# 用法：deploy/import-files.sh [--apply]；默认只做 dry-run。
set -euo pipefail

BASE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COMPOSE_FILE="${BASE_DIR}/docker-compose.yml"
ENV_FILE="${BASE_DIR}/.env"
# shellcheck disable=SC1091
source "${BASE_DIR}/compose-env.sh"

usage() {
  echo "用法：$0 [--apply]" >&2
}

APPLY=0
case "${1:-}" in
  "")
    ;;
  --apply)
    APPLY=1
    ;;
  -h|--help)
    usage
    exit 0
    ;;
  *)
    usage
    exit 2
    ;;
esac
if [ "$#" -gt 1 ]; then
  usage
  exit 2
fi
if ! docker compose version >/dev/null 2>&1; then
  echo "需要 Docker Compose v2（docker compose）" >&2
  exit 2
fi
if [ ! -f "${ENV_FILE}" ]; then
  echo "缺少 ${ENV_FILE}；请先从 .env.example 创建并填写部署配置" >&2
  exit 2
fi

database_url="$(env_value DATABASE_URL "")"
if [ -z "${database_url}" ]; then
  echo "DATABASE_URL 不能为空；请先配置目标 Postgres" >&2
  exit 2
fi
unset database_url

compose() {
  local compose_files
  compose_files=(-f "${COMPOSE_FILE}")
  if shared_data_enabled; then
    compose_files+=(-f "${SHARED_COMPOSE_FILE}")
  fi
  docker compose "${compose_files[@]}" "$@"
}

running_app="$(compose ps -q persona-brain)"
if [ -n "${running_app}" ]; then
  echo "检测到 persona-brain 仍在运行；请先停止写入（docker compose stop persona-brain）再迁移" >&2
  exit 1
fi

if [ "${APPLY}" -eq 1 ] && shared_data_enabled; then
  echo "启动共享 Postgres 并等待 healthy..."
  compose up -d --wait postgres
fi

import_args=(-data-root /app/data)
if [ "${APPLY}" -eq 1 ]; then
  echo "执行 Postgres 导入（单事务，失败自动回滚）..."
  import_args+=(-apply)
else
  echo "执行文件快照 dry-run（不连接数据库）..."
fi

compose run --rm --no-deps --entrypoint /app/persona-import persona-brain "${import_args[@]}"

if [ "${APPLY}" -eq 1 ]; then
  echo "导入完成。继续把 .env 设为 STORAGE_BACKEND=postgres、SHARED_STATE_BACKEND=redis 后再启动 persona-brain"
else
  echo "dry-run 通过；停写窗口内追加 --apply 执行导入"
fi
