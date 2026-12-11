# 本地 Docker 部署

## 1. 拉起

```bash
docker compose -f deploy/docker-compose.yml up -d
```

compose（project: nasub）只起两个容器，MySQL/Redis 用宿主机服务：

| 服务 | 镜像 | 端口 | 说明 |
|---|---|---|---|
| goadmin | `nasub/goadmin:deploy` | 8000 | 后端；healthcheck `/api/v1/health`（15s 间隔，start_period 20s）；TZ=Asia/Shanghai；stop_grace_period 30s（等 worker 停机） |
| ui | `nasub/ui:deploy` | 8080→80 | nginx 静态前端，反代 `/api` 到 goadmin |

- 容器经 `host.docker.internal` 访问宿主 MySQL/Redis，compose 已配 `host.docker.internal:host-gateway` 映射。
- 后端配置挂载 `./config/settings.yml`（只读，gitignored），含 MySQL/Redis 连接。

## 2. 环境变量（deploy/.env，gitignored）

| 变量 | 说明 |
|---|---|
| `GOADMIN_JWT_SECRET` | 登录签发密钥。缺任一变量后端启动即 FATAL——**手工 `docker run` 拉起必挂，必须走 compose** |
| `NASUB_MASTER_KEY` | 站点凭据密封主密钥，≥32 字节；更换后已存站点凭据解不开（页面提示重填连接信息，属预期） |

## 3. 容器更新

- 只改前端：本地构建 dist 后 `docker cp` 进 `nasub-ui` 容器，无需换镜像。
- 换镜像必须 `docker compose up -d --force-recreate`，否则容器不重建。
- ui 改端口需本地与服务器两份 compose 同步改。
- 部署新后端镜像前先跑 migrate（见 [04-数据模型与迁移](../04-数据模型与迁移.md)）。

## 4. 本地坑

| 坑 | 处理 |
|---|---|
| Git Bash 传容器内路径 | 加 `MSYS_NO_PATHCONV=1` |
| ui 反代 `/api` 502 | nginx 攥旧容器 IP；conf 已用 resolver+变量自愈 |
| 后端启动 FATAL | 检查 `.env` 两个变量 |
| 容器连不上宿主 MySQL/Redis | ufw 放行 docker 网段（见 [BT](BT.md) §3） |

## 5. 本地验证

- goadmin 容器 healthy；UI `http://localhost:8080/` 200。
- 接口验证：`.env` 的 JWT secret 手签 token 直打 `:8000`（见 [06-认证与权限](../06-认证与权限.md)）。
- 登录测试账号：gys/123456（供应商）、zgys/zgys（子供应商）。
- 完整验证手法见 [09-测试与验证](../09-测试与验证.md)。
