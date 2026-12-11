# NASUB 工作区

密钥托管分发与聚合结算平台：供应商把 NewAPI 站点密钥托管上传，平台按规则攒批聚合成渠道推送站点，同步消耗日志并按折扣链出账结算。

## 仓库组成

| 目录 | 说明 |
|---|---|
| `go-admin/` | 后端（Go + GORM + Asynq/Redis），业务主体在 `app/nasub/` |
| `go-admin-ui/` | 前端（Vue3 + element-plus + pinia），业务页面在 `src/views/nasub/`、`src/views/parent/` |
| `new-api-main/` | 上游 NewAPI 源码，只读参考（gitignored），不参与构建、不部署 |
| `deploy/` | 部署编排（docker-compose、settings、nginx、server-deploy.sh、镜像包） |
| `docs/` | **项目文档（唯一文档区）** |
| `release-pkg/` | 发布产物打包 |

## 文档

全部文档在 [docs/](docs/README.md)：

- [01-系统概览](docs/01-系统概览.md)
- [02-后端架构](docs/02-后端架构.md)
- [03-定时任务](docs/03-定时任务.md)
- [04-数据模型与迁移](docs/04-数据模型与迁移.md)
- [05-API约定](docs/05-API约定.md)
- [06-认证与权限](docs/06-认证与权限.md)
- [07-站点对接](docs/07-站点对接.md)
- [08-前端指南](docs/08-前端指南.md)
- [09-测试与验证](docs/09-测试与验证.md)
- [本地 Docker 部署](docs/installation/本地Docker.md)
- [宝塔云服务器部署](docs/installation/BT.md)

## 快速开始

```bash
# 后端测试（go-admin 目录下）
go test -count=1 ./app/nasub/...

# 本地起服务（需 deploy/.env 提供 JWT 与主密钥，详见 docs/installation/本地Docker.md）
docker compose -f deploy/docker-compose.yml up -d
```

入口：UI `http://localhost:8080/`，后端 `http://localhost:8000/`，健康检查 `/api/v1/health`。
