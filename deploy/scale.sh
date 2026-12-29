#!/usr/bin/env bash
# PersonaAR 生产后端副本数调整脚本。
# 用法：deploy/scale.sh <副本数>；扩到 2+ 前会强制校验 Postgres + Redis 配置，不输出任何凭据。
set -euo pipefail

BASE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COMPOSE_FILE="${BASE_DIR}/docker-compose.yml"
# shellcheck disable=SC2034
ENV_FILE="${BASE_DIR}/.env"
# shellcheck disable=SC1091
source "${BASE_DIR}/compose-env.sh"
TARGET="${1:-${BRAIN_REPLICAS:-}}"

if ! [[ "${TARGET}" =~ ^[1-9][0-9]*$ ]]; then
  echo "用法：$0 <正整数副本数>" >&2
  exit 2
fi
if ! docker compose version >/dev/null 2>&1; then
  echo "需要 Docker Compose v2（docker compose）" >&2
  exit 2
fi

compose() {
  local compose_files
  compose_files=(-f "${COMPOSE_FILE}")
  if shared_data_enabled; then
    compose_files+=(-f "${SHARED_COMPOSE_FILE}")
  fi
  BRAIN_REPLICAS="${TARGET}" docker compose "${compose_files[@]}" "$@"
}

if [ "${TARGET}" -gt 1 ]; then
  echo "校验多副本前置配置（STORAGE_BACKEND=postgres + SHARED_STATE_BACKEND=redis）..."
  # shellcheck disable=SC2016
  compose run --rm --no-deps --entrypoint /bin/sh persona-brain -c '
    fail=0
    [ "${STORAGE_BACKEND:-}" = "postgres" ] || { echo "STORAGE_BACKEND 必须为 postgres" >&2; fail=1; }
    [ -n "${DATABASE_URL:-}" ] || { echo "DATABASE_URL 不能为空" >&2; fail=1; }
    [ -n "${AUTH_SECRET:-}" ] || { echo "AUTH_SECRET 不能为空" >&2; fail=1; }
    [ "${SHARED_STATE_BACKEND:-}" = "redis" ] || { echo "SHARED_STATE_BACKEND 必须为 redis" >&2; fail=1; }
    [ -n "${REDIS_URL:-}" ] || { echo "REDIS_URL 不能为空" >&2; fail=1; }
    [ -n "${REDIS_KEY_PREFIX:-}" ] || { echo "REDIS_KEY_PREFIX 不能为空" >&2; fail=1; }
    exit "${fail}"
  '
fi

echo "应用 persona-brain 副本数：${TARGET}"
compose up -d --remove-orphans --scale "persona-brain=${TARGET}"

ids="$(compose ps -q persona-brain)"
count="$(printf '%s\n' "${ids}" | sed '/^[[:space:]]*$/d' | wc -l | tr -d ' ')"
if [ "${count}" -ne "${TARGET}" ]; then
  echo "副本数不符：期望 ${TARGET}，实际 ${count}" >&2
  exit 1
fi

while IFS= read -r cid; do
  [ -n "${cid}" ] || continue
  healthy=0
  for _ in $(seq 1 30); do
    state="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${cid}")"
    if [ "${state}" = "healthy" ]; then
      healthy=1
      break
    fi
    if [ "${state}" = "unhealthy" ] || [ "${state}" = "exited" ] || [ "${state}" = "dead" ]; then
      echo "容器 ${cid} 状态异常：${state}" >&2
      exit 1
    fi
    sleep 2
  done
  if [ "${healthy}" -ne 1 ]; then
    echo "等待容器 ${cid} healthy 超时" >&2
    exit 1
  fi
done <<< "${ids}"

# 新副本已健康；reload 清空旧 worker 的 DNS 缓存并重新解析 persona-brain 的全部 A 记录。
compose exec -T nginx nginx -s reload
dns_count="$(compose exec -T nginx getent ahostsv4 persona-brain | awk '{print $1}' | sort -u | wc -l | tr -d ' ')"
if [ "${dns_count}" -lt "${TARGET}" ]; then
  echo "nginx 侧 persona-brain DNS 地址不足：期望至少 ${TARGET}，实际 ${dns_count}" >&2
  exit 1
fi

echo "扩容完成：${count} 个 persona-brain 均为 healthy，nginx 解析到 ${dns_count} 个后端地址"
echo "后续直接执行 docker compose up 时，请在 deploy/.env 保持 BRAIN_REPLICAS=${TARGET}"
