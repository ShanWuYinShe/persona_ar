#!/usr/bin/env bash
# PersonaAR 数据备份：打包 deploy/data 到 deploy/backups 并按保留天数轮转。
# 用法：deploy/backup.sh   （可选 env：DATA_DIR、BACKUP_DIR、KEEP_DAYS）
set -euo pipefail

BASE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DATA_DIR="${DATA_DIR:-${BASE_DIR}/data}"
BACKUP_DIR="${BACKUP_DIR:-${BASE_DIR}/backups}"
KEEP_DAYS="${KEEP_DAYS:-14}"

if [ ! -d "${DATA_DIR}" ]; then
  echo "数据目录不存在：${DATA_DIR}" >&2
  exit 1
fi
umask 077
mkdir -p "${BACKUP_DIR}"

stamp="$(date +%Y%m%d-%H%M%S)"
archive="${BACKUP_DIR}/persona-ar-data-${stamp}.tar.gz"
tar -czf "${archive}" -C "$(dirname "${DATA_DIR}")" "$(basename "${DATA_DIR}")"
sha256sum "${archive}" > "${archive}.sha256"
# 只清理本脚本生成且超过保留期的备份；不碰其他文件。
find "${BACKUP_DIR}" -maxdepth 1 -type f \( -name 'persona-ar-data-*.tar.gz' -o -name 'persona-ar-data-*.tar.gz.sha256' \) -mtime "+${KEEP_DAYS}" -delete
echo "backup ok: ${archive} ($(du -h "${archive}" | cut -f1))"