# NaSub —— 站点渠道管理与结算系统

统一纳管多个 [new-api](https://github.com/QuantumNous/new-api) / Sub2API 站点:供应商自助上号,
系统在提交时同步推送渠道(密钥不落库),并按渠道折扣完成对账与结算(用量口径:站点渠道快照)。

基于 [go-admin](https://github.com/go-admin-team/go-admin) / [go-admin-ui](https://github.com/go-admin-team/go-admin-ui)
深度定制(MIT),框架层之上新增 `nasub` 业务模块,前后端约 2 万行定制代码。

## 仓库结构

```
TTTTTT/
├── go-admin/       后端:Go 1.27 + Gin + GORM + Casbin
└── go-admin-ui/    前端:Vue 3.5 + TypeScript + Element Plus + Vite 8 + Pinia
```

两个目录各自独立构建,本文档为仓库总览,细节见各自 README 与 `AGENTS.md`。

## 核心能力

| 能力 | 说明 |
|---|---|
| **站点管理** | 一个站点 = 一套被管理的 new-api / Sub2API 实例,只走管理 API(sync-only),不连站点数据库;连通性五步预检(类型/管理接口/状态接口/日志导出权限/重复检测) |
| **渠道上号** | 供应商在门户自助提交,或管理员代上;提交请求内同步推送到站点(密钥只随请求飞行、不落库),placement 状态机跟踪投放;状态/配置改动的补推由后台 worker 按站点限速执行 |
| **模板** | 预定义"渠道形状":渠道类型、可收窄的模型集合、分组、优先级/权重、结算折扣;一个模板绑定一个站点 |
| **同步异常台账** | worker 定期(`channelevery` 默认 60 秒/`siteevery` 默认 300 秒可配)同步站点渠道快照;消耗比上一轮变少、站点模型超出配置、远端渠道已删,即落 `nasub_channel_anomaly` 台账(同一问题按指纹并成一行、累计次数),后台「同步异常台账」页(`GET /nasub/channel-anomalies`)可查 |
| **结算体系** | append-only 结账流水 + 渠道明细(冻结当时折扣);应付 = 面额 × 折扣(渠道覆盖 > 模板 > 1);支持冲正净额化、补记期间、对账单 CSV 导出 |
| **供应商体系** | 供应商 = `sys_user` + 档案行;SupplierGuard 硬边界隔离后台与门户;敏感写操作一律 proof 密码二次确认 |
| **程序 API** | `ptl_` Bearer 令牌,new-api 兼容路径(`/api/channel` 等),供外部程序自动化操作 |

## 快速启动

前置:Go 1.27+、Node 22+ / pnpm 9+、**MySQL ≥ 8.0**(推送 worker 用 `FOR UPDATE SKIP LOCKED`,5.7 不支持;真机踩坑见 go-admin/docs/field-issues.md)或 PostgreSQL。

```bash
# 1. 后端配置
cd go-admin
vi config/settings.yml
#   database:   改数据库连接
#   jwt.secret: 换成 ≥32 字节随机值(非 dev 模式弱密钥拒绝启动)

# 2. nasub 必配项(建议走环境变量,不写进文件)
export NASUB_MASTER_KEY=$(openssl rand -hex 32)   # 主密钥,不可轮换,丢失即丢失全部密文

# 3. 初始化并启动
go run . migrate -c config/settings.yml
go run . server -c config/settings.yml            # API 在 :8000

# 4. 前端
cd ../go-admin-ui
pnpm install
pnpm dev                                          # 开发服务器在 :9527,直连后端
```

默认账号 `admin / 123456`,登录后先改密。SQLite 仅用于框架本地测试
(`make build-sqlite`),完整 nasub 功能需 MySQL ≥ 8.0/PostgreSQL。

## 文档索引

| 文档 | 内容 |
|---|---|
| [go-admin/README.md](go-admin/README.md) | 后端结构、命令、构建、测试 |
| [go-admin/AGENTS.md](go-admin/AGENTS.md) | 后端编码约定(给人与 AI 工具) |
| [go-admin/docs/architecture.md](go-admin/docs/architecture.md) | 架构说明:框架机制 + nasub 设计 |
| [go-admin/docs/contract.md](go-admin/docs/contract.md) | 第三方应用接入契约 |
| [go-admin/config/README.md](go-admin/config/README.md) | 配置文件参考 |
| [go-admin-ui/README.md](go-admin-ui/README.md) | 前端页面、构建、校验命令 |
| [go-admin-ui/AGENTS.md](go-admin-ui/AGENTS.md) | 前端编码约定 |

## 部署要点

- **主密钥只经环境变量注入**,不进配置文件、不进仓库;无法轮换,务必备份
- 多副本部署时,worker 通过数据库锁选主(GET_LOCK / pg_try_advisory_lock),未拿到锁的副本只读
- 停容器给足 drain 时间(`docker stop --timeout 30`),关停预算见 `settings.yml` 的 `extend.shutdown`
- 生产确认 `mode: prod`、`jwt.secret` 已更换、`trustedproxies` 按实际网络填写

## 许可

基于上游 go-admin / go-admin-ui(MIT)的衍生项目,保留其版权声明,见
[go-admin/LICENSE.md](go-admin/LICENSE.md)。
