#!/usr/bin/env bash
# PersonaAR 拉取 GHCR 镜像并按目标副本数部署。
# 用法：deploy/pull.sh <镜像tag> [副本数]，例如 pull.sh v2.4.0 2 或 pull.sh sha-0123456789ab 1。
set -euo pipefail

BASE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COMPOSE_FILE="${BASE_DIR}/docker-compose.yml"
ENV_FILE="${BASE_DIR}/.env"
# shellcheck disable=SC1091
source "${BASE_DIR}/compose-env.sh"
TAG="${1:-}"
REPLICAS="${2:-1}"
TMP_ENV_FILE=""

cleanup() {
  if [ -n "${TMP_ENV_FILE}" ]; then
    rm -f "${TMP_ENV_FILE}"
  fi
}
trap cleanup EXIT

if [[ ! "${TAG}" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]]; then
  echo "用法：$0 <镜像tag> [副本数]" >&2
  exit 2
fi
if [[ ! "${REPLICAS}" =~ ^[1-9][0-9]*$ ]]; then
  echo "副本数必须为正整数" >&2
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

persist_env() {
  TMP_ENV_FILE="$(mktemp "${ENV_FILE}.tmp.XXXXXX")"
  local seen_tag=0
  local seen_replicas=0
  local line
  while IFS= read -r line || [ -n "${line}" ]; do
    case "${line}" in
      IMAGE_TAG=*)
        printf 'IMAGE_TAG=%s\n' "${TAG}"
        seen_tag=1
        ;;
      BRAIN_REPLICAS=*)
        printf 'BRAIN_REPLICAS=%s\n' "${REPLICAS}"
        seen_replicas=1
        ;;
      *)
        printf '%s\n' "${line}"
        ;;
    esac
  done < "${ENV_FILE}" > "${TMP_ENV_FILE}"
  if [ "${seen_tag}" -eq 0 ]; then
    printf 'IMAGE_TAG=%s\n' "${TAG}" >> "${TMP_ENV_FILE}"
  fi
  if [ "${seen_replicas}" -eq 0 ]; then
    printf 'BRAIN_REPLICAS=%s\n' "${REPLICAS}" >> "${TMP_ENV_FILE}"
  fi
  chmod 600 "${TMP_ENV_FILE}"
  mv "${TMP_ENV_FILE}" "${ENV_FILE}"
  TMP_ENV_FILE=""
}

export IMAGE_TAG="${TAG}"
compose_files=(-f "${COMPOSE_FILE}")
pull_services=(persona-brain nginx)
if shared_data_enabled; then
  compose_files+=(-f "${SHARED_COMPOSE_FILE}")
  pull_services+=(postgres redis)
  echo "拉取 persona-brain / nginx / postgres / redis 镜像：${TAG}"
else
  echo "拉取 persona-brain / nginx 镜像：${TAG}"
fi
docker compose "${compose_files[@]}" pull "${pull_services[@]}"

# 复用扩缩脚本的前置校验、健康等待、nginx reload 与 DNS 检查。
"${BASE_DIR}/scale.sh" "${REPLICAS}"

persist_env
echo "拉取部署完成，已同步 deploy/.env：IMAGE_TAG=${TAG}、BRAIN_REPLICAS=${REPLICAS}"
