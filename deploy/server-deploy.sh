#!/bin/bash
# nasub 云端 Docker 部署脚本（宝塔宿主机 MySQL/Redis，不起数据容器；不含 new-api）
#
# 用法（在服务器上）：
#   bash server-deploy.sh            # 部署/更新：载入 deploy 目录的两个镜像包并重建容器
#   bash server-deploy.sh status     # 栈状态 + 健康检查 + 迁移日志
#   bash server-deploy.sh rollback   # 回滚到上一次部署的镜像（每次部署自动留档）
#
# 上传：deploy/ 文件夹整体上传到服务器 /www/nasub/deploy/（含
# goadmin-image.tar.gz / ui-image.tar.gz 两个镜像包与 docker-compose.yml/.env/config）。
#
# 宝塔侧一次性前提（已配好，重装时对照）：
#   1. MySQL 库 goadmin + 用户 goadmin（docker 网段 172.% 可连）
#   2. Redis bind 单行 `bind 127.0.0.1 172.17.0.1` + requirepass（多行 bind 是覆盖不是累加）
#   3. my.cnf default-time-zone='+08:00'（对齐容器 TZ，否则 FROM_UNIXTIME 筛选偏 8 小时）
#   4. 宝塔 Nginx 停用并关自启（80 让位；ui 容器映射 8080:80）
#   5. ufw 放行容器→宿主：`ufw allow from 172.16.0.0/12 to any port 3306,6379`
#      （3306/6379 勿在云安全组对外放行）
#
# 迁移说明：goadmin 容器 CMD 自带 `/main migrate`（幂等，先迁移后启动）——
# 版本升级随部署自动执行，启动日志里看 "applying migration ..." 即可。
set -euo pipefail

DEPLOY_DIR="${DEPLOY_DIR:-/www/nasub/deploy}"
COMPOSE_FILE="$DEPLOY_DIR/docker-compose.yml"
PACKAGES=("$DEPLOY_DIR/goadmin-image.tar.gz" "$DEPLOY_DIR/ui-image.tar.gz")
HEALTH_URL_ADMIN="http://127.0.0.1:8000/api/v1/health"
HEALTH_URL_UI="http://127.0.0.1:8080/"
HEALTH_RETRIES=30   # 30 × 2s = 60s 等待窗口

log()  { echo "[$(date '+%F %T')] $*"; }
die()  { log "ERROR: $*"; exit 1; }

compose() { docker compose -f "$COMPOSE_FILE" "$@"; }

# ---- 子命令实现 ----

ensure_docker() {
  if ! command -v docker >/dev/null 2>&1; then
    log "未安装 Docker，从 get.docker.com 安装"
    curl -fsSL https://get.docker.com | bash
    systemctl enable --now docker
  fi
  docker compose version >/dev/null 2>&1 || {
    apt-get install -y docker-compose-plugin 2>/dev/null || apt-get install -y docker-compose-v2
  }
  docker info --format 'Engine: {{.ServerVersion}} | 存储: {{.Driver}}'
}

[[ -f "$COMPOSE_FILE" ]] || die "compose 文件缺失：$COMPOSE_FILE（先把 deploy/ 整体上传到 $DEPLOY_DIR）"
[[ -f "$DEPLOY_DIR/.env" ]] || die ".env 缺失：$DEPLOY_DIR/.env（GOADMIN_JWT_SECRET / NASUB_MASTER_KEY）"

load_images() {
  local f
  for f in "${PACKAGES[@]}"; do
    [[ -f "$f" ]] || die "镜像包缺失：$f（先从本地 deploy/ 上传最新包）"
    log "载入 $f（$(du -h "$f" | cut -f1)）"
    gunzip -c "$f" | docker load
  done
  log "当前 nasub 镜像："
  docker images --format '  {{.Repository}}:{{.Tag}}  {{.Size}}  ({{.CreatedSince}})' | grep -E 'nasub' || true
}

# 部署前把当前 deploy 镜像留档为 rollback-<时间戳> 标签：回滚有据可依。
tag_rollback() {
  local repo tag
  for repo in nasub/goadmin nasub/ui; do
    docker image inspect "$repo:deploy" >/dev/null 2>&1 || continue
    tag="nasub/$(basename "$repo"):rollback-$(date +%Y%m%d-%H%M%S)"
    docker tag "$repo:deploy" "$tag"
    log "留档回滚镜像 $tag"
  done
}

wait_health() {
  local i
  for i in $(seq 1 "$HEALTH_RETRIES"); do
    if curl -sf "$HEALTH_URL_ADMIN" >/dev/null 2>&1 && curl -sf "$HEALTH_URL_UI" >/dev/null 2>&1; then
      log "健康检查通过：goadmin $HEALTH_URL_ADMIN / ui $HEALTH_URL_UI"
      return 0
    fi
    sleep 2
  done
  die "健康检查 ${HEALTH_RETRIES} 次未通过——看日志：docker compose -f $COMPOSE_FILE logs --tail 50 goadmin"
}

show_migrations() {
  log "迁移日志（容器 CMD 自带幂等 migrate，随启动自动执行）："
  compose logs goadmin 2>&1 | grep -i 'migration' | tail -10 || true
}

deploy() {
  ensure_docker
  load_images
  tag_rollback
  # 换镜像必须 --force-recreate：少了它 compose 只在配置变化时重建，
  # 容器会继续跑旧镜像（已踩坑：页面一直是旧版本）。
  log "重建容器（--force-recreate）"
  compose up -d --force-recreate goadmin ui
  wait_health
  show_migrations
  compose ps
  log "部署完成。实时日志：docker compose -f $COMPOSE_FILE logs -f goadmin"
}

status() {
  ensure_docker
  compose ps
  if curl -sf "$HEALTH_URL_ADMIN" >/dev/null 2>&1; then
    log "goadmin 健康：$HEALTH_URL_ADMIN"
  else
    log "goadmin 不健康：$HEALTH_URL_ADMIN"
  fi
  if curl -sf "$HEALTH_URL_UI" >/dev/null 2>&1; then
    log "ui 健康：$HEALTH_URL_UI"
  else
    log "ui 不健康：$HEALTH_URL_UI"
  fi
  show_migrations
}

rollback() {
  ensure_docker
  local repo latest
  for repo in nasub/goadmin nasub/ui; do
    latest=$(docker images --format '{{.Tag}}' "$repo" | grep -E '^rollback-' | sort -r | head -1 || true)
    if [[ -z "$latest" ]]; then
      log "$repo 无回滚留档镜像，跳过"
      continue
    fi
    docker tag "$repo:$latest" "$repo:deploy"
    log "$repo 回滚到 $repo:$latest（重新打上 deploy 标签）"
  done
  compose up -d --force-recreate goadmin ui
  wait_health
  compose ps
}

# ---- 入口 ----

case "${1:-deploy}" in
  deploy)   deploy ;;
  status)   status ;;
  rollback) rollback ;;
  *) echo "用法：bash $0 [deploy|status|rollback]（默认 deploy）"; exit 1 ;;
esac
