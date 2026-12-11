# 宝塔云服务器部署

服务器 `154.44.9.72`（宝塔面板管理；面板地址与凭据不入库）。公网入口 `http://154.44.9.72:8080/`。MySQL/Redis 用宝塔宿主机服务，不起数据容器；不含 new-api。

## 1. 一键流程（deploy/server-deploy.sh）

1. `deploy/` 文件夹整体上传到服务器 `/www/nasub/deploy/`（含 `goadmin-image.tar.gz`、`ui-image.tar.gz` 两个镜像包，本地 `docker save` 产出）。
2. 执行 `bash /www/nasub/deploy/server-deploy.sh`，脚本五步（`set -e`）：
   - Docker 引擎/Compose 检查（缺失则 get.docker.com 安装 + compose 插件兜底）；
   - `docker load` 载入两个镜像；
   - `docker compose up -d` 拉起，12s 后 `compose ps`；
   - 健康检查：`127.0.0.1:8000/api/v1/health` 与 ui `:80`；
   - 输出 goadmin 启动日志尾部 30 行。
3. 部署新后端前先跑 migrate（见 [04-数据模型与迁移](../04-数据模型与迁移.md)）。

## 2. 宝塔侧一次性前提（已配好，重装时对照）

1. MySQL：库 `goadmin` + 用户 `goadmin`（docker 网段 `172.%` 可连）；`my.cnf` 设 `default-time-zone='+08:00'`（对齐容器时区，否则 `FROM_UNIXTIME` 筛选偏 8 小时）。
2. Redis：`bind 127.0.0.1 172.17.0.1` **必须单行**（多行 bind 实测是覆盖不是累加）+ requirepass，密码同 settings.yml。
3. 80 端口腾退：停宝塔 Nginx 服务并关自启；反代由 ui 容器自带 nginx 承担。
4. 系统时区 UTC（容器内单独 TZ=Asia/Shanghai）。

## 3. 防火墙

- ufw 默认 `-P INPUT DROP`，会致容器→宿主机 3306/6379 timeout，需放行 docker 网段：
  `ufw allow from 172.16.0.0/12 to any port 3306,6379`
- **3306/6379 勿在云安全组对外放行。**

## 4. 验证清单

- `http://154.44.9.72:8080/` 200；`/api/v1/health` 200。
- goadmin 容器 healthy；Redis 宿主与 `172.17.0.1` 双 IP PONG。
- 后端 `:8000` 已映射宿主，外部可达性未验证（勿对外放行）。

## 5. 已踩坑

| 坑 | 处理 |
|---|---|
| 80 被宝塔 Nginx 占用 | ui 改 8080（本地+服务器两份 compose 同改） |
| 容器连不上宿主 MySQL/Redis | ufw 按 §3 放行 |
| Redis 多行 bind 后容器连不上 | 合并为单行 `bind 127.0.0.1 172.17.0.1` |
| 宝塔面板终端合成键入无效 | 可靠命令通道=计划任务（写脚本→执行→tee 落文件→文件管理器读） |
| 换镜像后仍是旧版本 | 忘了 `--force-recreate`，容器未重建 |
