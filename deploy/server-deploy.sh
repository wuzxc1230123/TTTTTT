#!/bin/bash
# nasub 云端一键部署（宝塔宿主机 MySQL/Redis，不起数据容器；不含 new-api）
#
# 上传：本文件夹整体上传到服务器 /www/nasub/deploy/（含两个镜像 tar.gz）
# 然后：bash /www/nasub/deploy/server-deploy.sh
#
# 宝塔侧前置（已完成，只做一次）：
#   1. 数据库 goadmin + 用户 goadmin（已建）
#   2. redis.conf bind 两行 127.0.0.1 / 172.17.0.1 + requirepass（已改）
#   3. my.cnf default-time-zone='+08:00'（已改）
#   4. 宝塔 Nginx 服务已停 + 自启关（80 让给 ui 容器）
set -e
DEPLOY_DIR=/www/nasub/deploy
cd "$DEPLOY_DIR"

echo "== 1. Docker 引擎/Compose =="
if ! command -v docker >/dev/null; then
  curl -fsSL https://get.docker.com | bash
  systemctl enable --now docker
fi
docker compose version >/dev/null 2>&1 || {
  apt-get install -y docker-compose-plugin 2>/dev/null || apt-get install -y docker-compose-v2
}
docker info --format 'Engine: {{.ServerVersion}} | 存储: {{.Driver}}'

echo "== 2. 载入镜像 =="
for f in "$DEPLOY_DIR"/goadmin-image.tar.gz "$DEPLOY_DIR"/ui-image.tar.gz; do
  echo "--- $f"
  gunzip -c "$f" | docker load
done
docker images --format '{{.Repository}}:{{.Tag}}  {{.Size}}' | grep -E 'nasub'

echo "== 3. 启动栈 =="
docker compose up -d
sleep 12
docker compose ps

echo "== 4. 健康检查 =="
curl -s -o /dev/null -w "goadmin /api/v1/health -> HTTP %{http_code}\n" http://127.0.0.1:8000/api/v1/health
curl -s -o /dev/null -w "ui :80                -> HTTP %{http_code}\n" http://127.0.0.1:80/

echo "== 5. goadmin 启动日志（尾部 30 行） =="
docker compose logs --tail 30 goadmin
echo "完成。实时日志: docker compose -f /www/nasub/deploy/docker-compose.yml logs -f goadmin"
