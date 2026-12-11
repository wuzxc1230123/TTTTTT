# AGENTS.md — NASUB 工作区指南

密钥托管分发与聚合结算平台：供应商托管 NewAPI 站点密钥 → 平台攒批聚合成渠道推送站点 → 同步消耗日志 → 折扣链计价结算。

## 目录

| 目录 | 说明 |
|---|---|
| `go-admin/` | 后端（Go + GORM + Asynq/Redis），业务在 `app/nasub/` |
| `go-admin-ui/` | 前端（Vue3 + element-plus + pinia + vite + pnpm） |
| `new-api-main/` | 上游 NewAPI 源码，**只读参考（gitignored）：永不修改、不参与构建部署** |
| `deploy/` | 部署编排；`deploy/.env`、`deploy/config/settings.yml` gitignored，**含凭据不入库** |
| `docs/` | 唯一文档区。全仓库仅允许的 md：`docs/**` 与本文件 |

## 常用命令

```bash
# 后端（在 go-admin/ 下）
go test -count=1 ./app/nasub/...            # service 包约 80–110s，禁用缓存
go test -count=1 ./cmd/migrate/...          # 迁移测试
golangci-lint run ./app/nasub/...           # 配置在 .golangci.yml
# race 检测本地跑不了（无 GCC，CGO_ENABLED=0），用 docker golang:1.27-bookworm

# 前端（在 go-admin-ui/ 下，pnpm）
pnpm test:unit          # vitest run
pnpm lint               # eslint src tests
pnpm type-check         # vue-tsc
pnpm check:api          # API 契约检查
pnpm build:prod
# 已知假红基线：两条 el-form 密码长度用例 HEAD 就红（element-plus 2.14.4 + vitest），
# 疑似假红先在 worktree 复跑 HEAD 定基线，再查自己

# 本地起服务
docker compose -f deploy/docker-compose.yml up -d   # 需 deploy/.env（JWT/MasterKey）
```

## 架构边界

- 后端分层：`router → apis → service → models`；业务逻辑只写 service 层。
- `app/nasub/service/` 按域分文件（keys_push/push_batches 推送、key_logs 日志同步、settlements 结算、newapi/ 站点客户端、board/ 看板、syncinfra/ 租约）；改前读 `docs/02-后端架构.md`。
- 前端五个密钥入口**各自独立面板，不复用共享组件**——口径有差异就复制专用组件。
- 站点对接协议、结算/对账口径见 `docs/07-站点对接.md`，改对接代码前必读。

## 数据与迁移纪律

- 迁移**只追加不改历史**；种子只补缺行；改菜单 title：新迁移改 title（`menu_name` 永不动）→ 重生成 manifest → 重建镜像。
- **部署新后端前必须先跑 migrate**（`docs/04-数据模型与迁移.md`）。
- 时间真列 `created_at datetime(3)`（不是 create_at）；裸 SQL INSERT 进 GORM 表必须带 `deleted_at=0`；GORM `default:true` 列 Create 零值会被默认值顶掉。

## UI 口径

一屏无滚动；批次名一律叫「标签」；筛选顺序 供应商→标签→分类→状态；状态下拉统一 全部0/启用1/停用2 默认启用；表格改版按用户点名列清单照单执行、删辅助 id 副行、复合单元格拆独立列。

## 环境 gotchas

- Git Bash 传容器内路径加 `MSYS_NO_PATHCONV=1`。
- 全量测试假红先查 mtime 是否在涨（并行会话在写入）；build 前确认无半成品文件。
- DB 时区 `+08:00` 对齐容器 TZ=Asia/Shanghai；中文列连接加 utf8mb4。
- 换镜像必须 `up -d --force-recreate`；只改前端用 `docker cp dist` 进 nasub-ui 容器。
- 任何密码/token/面板凭据不写入仓库与文档。
