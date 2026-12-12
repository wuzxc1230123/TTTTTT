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
| **发布后登录页验证码空白、无法登录（看似启动失败）** | ui 容器的 compose 漏挂 `nginx/default.conf`——镜像内置 conf 无 `/api` 反代，`/api/v1/captcha` 等全部 404（goadmin 本身 healthy、双 health 200，纯属反代缺失）。compose ui 服务必须挂载 `./nginx/default.conf:/etc/nginx/conf.d/default.conf:ro`（2026-12-12 已修，验证 `http://127.0.0.1:8080/api/v1/captcha` 返回 200） |

## 6. 服务器命令通道（面板「计划任务」）

宝塔面板终端对自动化合成键入不可靠；服务器上的诊断/修复命令走「计划任务」通道：添加 Shell 脚本任务 → 内容写诊断/修复命令（输出 tee 到 `/www/nasub/deploy/diag.txt` 或直接打印）→ 执行 → 点任务「日志」看输出。诊断模板：`docker ps -a`、`docker logs --tail 150 nasub-goadmin`、`ls -la /www/nasub/deploy/`、`curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/v1/captcha`。

## 7. 版本发布与回滚（server-deploy.sh v2）

本地 `deploy/` 重打包（goadmin/ui 两个 tar.gz）→ 上传 `/www/nasub/deploy/` 覆盖 → 服务器执行：

```bash
bash /www/nasub/deploy/server-deploy.sh            # 部署：load 镜像 → 部署前留档 rollback-<时间戳> → up -d --force-recreate → 健康等待 → 迁移日志
bash /www/nasub/deploy/server-deploy.sh status     # 栈状态 + 健康 + 迁移日志
bash /www/nasub/deploy/server-deploy.sh rollback   # 把最近 rollback-<时间戳> 镜像重新打上 deploy 标签并重建
```

迁移随 goadmin 容器 CMD 自动执行（幂等），启动日志看 `applying migration ...`。服务器命令通道不可靠时，三行等价命令见 §6。
