#!/bin/bash
# nasub 云端一键部署（宝塔宿主机 MySQL/Redis，不起数据容器）
#
# 上传物（BaoTa 文件管理器）：
#   /www/nasub/deploy/            ← 本文件夹整体（compose + settings + .env + nginx conf）
#   /www/nasub/*-image.tar.gz     ← goadmin/ui/newapi 三个镜像包（放 /www/nasub/）
#
# 宝塔侧前置（只做一次，缺一不可）：
#   1. 数据库页：建库 goadmin + 用户 goadmin/密码（见 config/settings.yml DSN），
#      访问权限「所有人」——容器源 IP 在 docker 网段 172.x；安全组勿放行 3306
#   2. Redis 设置→性能调整：bind 改为「127.0.0.1 172.17.0.1」并重启
#      （容器经 docker 网桥网关 172.17.0.1 访问宿主机 Redis）
#   3. MySQL 设置→配置修改：[mysqld] 加 default-time-zone='+08:00' 并重启
#      （否则 FROM_UNIXTIME 时间筛选偏 8 小时）
#   4. 软件商店：停掉 Nginx 服务（80 端口让给 ui 容器）
set -e
DEPLOY_DIR=/www/nasub/deploy
IMG_DIR=/www/nasub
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
for f in "$IMG_DIR"/goadmin-image.tar.gz "$IMG_DIR"/ui-image.tar.gz "$IMG_DIR"/newapi-image.tar.gz; do
  echo "--- $f"
  gunzip -c "$f" | docker load
done
docker images --format '{{.Repository}}:{{.Tag}}  {{.Size}}' | grep -E 'nasub|new-api'

echo "== 3. 启动栈 =="
docker compose up -d
sleep 12
docker compose ps

echo "== 4. 健康检查 =="
curl -s -o /dev/null -w "goadmin /api/v1/health -> HTTP %{http_code}\n" http://127.0.0.1:8000/api/v1/health
curl -s -o /dev/null -w "ui :80                -> HTTP %{http_code}\n" http://127.0.0.1:80/
curl -s -o /dev/null -w "newapi :3000/status   -> HTTP %{http_code}\n" http://127.0.0.1:3000/api/status

echo "== 5. goadmin 启动日志（尾部 30 行） =="
docker compose logs --tail 30 goadmin
echo "完成。实时日志: docker compose -f /www/nasub/deploy/docker-compose.yml logs -f goadmin"
