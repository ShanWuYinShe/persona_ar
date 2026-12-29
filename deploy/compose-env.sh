# shellcheck shell=bash
# 供 deploy 脚本 source：读取 shell 环境或 deploy/.env 中的非敏感开关。
# 调用前必须设置 BASE_DIR、COMPOSE_FILE、ENV_FILE。

# shellcheck disable=SC2034
SHARED_COMPOSE_FILE="${BASE_DIR}/docker-compose.shared.yml"

env_value() {
  local key="$1"
  local default_value="${2:-}"
  local value=""
  if printenv "${key}" >/dev/null 2>&1; then
    printenv "${key}"
    return 0
  fi
  if [ -f "${ENV_FILE}" ]; then
    value="$(awk -v key="${key}" 'index($0, key "=") == 1 { value = substr($0, length(key) + 2) } END { print value }' "${ENV_FILE}")"
  fi
  case "${value}" in
    \"*\")
      value="${value#\"}"
      value="${value%\"}"
      ;;
  esac
  if [ -n "${value}" ]; then
    printf '%s' "${value}"
  else
    printf '%s' "${default_value}"
  fi
}

shared_data_enabled() {
  [ "$(env_value COMPOSE_SHARED_DATA 0)" = "1" ]
}
