#!/bin/bash
# 本地打包：编译前后端并构建 nasub/goadmin:deploy 与 nasub/ui:deploy 镜像，
# 产出 deploy/ 下两个 tar.gz（上传服务器用的发布包）。
#
# 用法：仓库根目录执行  bash deploy/build-images.sh
# 依赖：本地 docker、go、pnpm（均已在开发机就绪）
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

echo "== 1. 后端编译（静态二进制）=="
# GOOS 固定 linux——Windows 宿主默认 target 产出 PE 文件打进镜像，容器起不来。
(cd "$ROOT/go-admin" && CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o main .)

# .dockerignore 排除了 main/dist 等产物——用最小上下文构建，只放镜像真正
# 需要的文件（main + settings.demo.yml + Dockerfile）。
echo "== 2. 后端镜像 =="
rm -rf /tmp/goadmin-build && mkdir -p /tmp/goadmin-build/config
cp "$ROOT/go-admin/main" /tmp/goadmin-build/main
cp "$ROOT/go-admin/config/settings.demo.yml" /tmp/goadmin-build/config/
cp "$ROOT/go-admin/Dockerfile" /tmp/goadmin-build/
docker build -t nasub/goadmin:deploy /tmp/goadmin-build

echo "== 3. 前端构建 =="
(cd "$ROOT/go-admin-ui" && pnpm build:prod)

echo "== 4. 前端镜像（nginx + dist，与仓库 Dockerfile production 阶段等价）=="
rm -rf /tmp/ui-build && mkdir -p /tmp/ui-build
cp -r "$ROOT/go-admin-ui/dist" /tmp/ui-build/dist
printf 'FROM nginx:stable-alpine\nCOPY dist /usr/share/nginx/html\nEXPOSE 80\nCMD ["nginx", "-g", "daemon off;"]\n' > /tmp/ui-build/Dockerfile
docker build -t nasub/ui:deploy /tmp/ui-build

echo "== 5. 打包发布包到 deploy/ =="
cd "$ROOT/deploy"
docker save nasub/goadmin:deploy | gzip > goadmin-image.tar.gz
docker save nasub/ui:deploy | gzip > ui-image.tar.gz
ls -la *.tar.gz
echo "完成。下一步：deploy/ 整体上传服务器 /www/nasub/deploy/，然后 bash server-deploy.sh"
