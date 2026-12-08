# NaSub 后端(go-admin)

站点渠道管理与结算系统的后端。框架层来自
[go-admin](https://github.com/go-admin-team/go-admin)(用户/角色/菜单/Casbin 鉴权/数据权限/迁移),
业务核心在 `app/nasub/`。

## 技术栈

| 依赖 | 版本 | 用途 |
|---|---|---|
| Go | 1.27.1 | |
| gin | v1.12.0 | Web 框架 |
| gorm | v1.31.2 | ORM(mysql / postgres / sqlite / sqlserver 驱动) |
| casbin/v3 | v3.8.1 | RBAC 接口鉴权 |
| go-admin-core/v2 | v2.11.0 | 框架契约面(sdk/runtime、contract 包) |
| prometheus/client_golang | v1.24.1 | worker 指标 |

版本以 `go.mod` 为准。

## 目录结构

```
go-admin/
├── app/
│   ├── admin/     框架系统模块(用户/角色/菜单/字典/日志/代码生成)
│   ├── nasub/     ★ 业务核心,见下表
│   └── other/     其余框架模块(上传等)
├── cmd/
│   ├── api/       server 命令(HTTP 服务入口)
│   ├── migrate/   migrate 命令 + 迁移引擎 + version/ 迁移文件
│   ├── app/  config/  version/
├── common/        actions(通用 CRUD/数据权限)、middleware、database、storage…
├── config/        settings.yml 等配置(说明见 config/README.md)
├── docs/          architecture.md、contract.md、operations.md
├── example/app-order/   第三方应用接入示例(独立 module)
├── test/e2e-apporder/   应用安装端到端测试(独立 module)
└── tools/checksilent/   静默失败静态检查(CI 门禁)
```

### app/nasub/ 内部结构

| 目录 | 职责 |
|---|---|
| `apis/` | HTTP handler;错误统一分类(参数→400、上游→502、其余→500) |
| `router/` | 路由注册,各文件 `init()` 自注册 |
| `models/` | GORM 模型,一表一文件(channel/pool/template/settlement/…) |
| `service/` | 业务层;pools/suppliers/templates/readside + 子包 |
| `service/channels/` | 渠道域:创建、解析、placement 状态机、日志、推送名 |
| `service/connection/` | 站点连接:开池/保存/合并/预检/重试 + 方言注册表(站点类型→模板方式) |
| `service/newapi/` | new-api 类型层与管理 API 客户端(PoolAPI 接口的唯一实现) |
| `service/secret/` | 主密钥 AES-GCM 盒(HKDF 派生三个子键,密文绑定 AAD) |
| `service/audit/` | 领域事件写审计表(自动脱敏,不落密钥) |
| `middleware/` | proof 一次性令牌、SupplierGuard |
| `programapi/` | ptl_ 自鉴权的 new-api 兼容程序 API(挂在引擎根) |
| `runtime/` | 进程级状态:密钥盒、日志库句柄、站点集合,支持热重载 |
| `setup/` | 启动 fail-fast 校验(主密钥必配、多租户互斥) |
| `worker/` | 后台单写者:渠道推送、站点重试与巡检、审计/预警清理、Prometheus 指标 |

## 命令

```bash
go run . server  -c config/settings.yml   # 启动 API 服务
go run . migrate -c config/settings.yml   # 执行数据库迁移
go run . migrate status -c config/settings.yml   # 按应用分组查看已应用/待应用
go run . version
go run . app ...                           # 应用注册管理
```

`migrate --dry-run` 只列出不写库,可对生产执行。

## Makefile

| 目标 | 作用 |
|---|---|
| `build` | `CGO_ENABLED=0` 静态编译出 `go-admin` |
| `build-linux` / `run` / `stop` | Docker 构建 / 启动 / 停止(stop 带 30s timeout 覆盖 drain 预算) |
| `build-sqlite` | 带 `-tags sqlite3` 编译(CGO) |
| `test` | `go test -race -cover ./...`,`-race` 是门禁 |
| `race-test` | 本机无 gcc 时转入 golang 容器跑 -race |
| `test-e2e` | `test/e2e-apporder` 独立模块端到端 |
| `checksilent` | 静默失败静态检查(可加 `UI_DIR=../go-admin-ui/src` 启用跨仓检查) |
| `fmt-check` | `gofmt -l` 门禁 |

## 本地运行

MySQL / PostgreSQL 直接 `go run . migrate && go run . server`。

SQLite 需要构建标签,否则启动即退出:

```bash
go run -tags sqlite3 . migrate -c config/settings.sqlite.yml
go run -tags sqlite3 . server  -c config/settings.sqlite.yml
```

注意 `settings.sqlite.yml` 是框架本地测试形态,**没有 nasub 配置节**;完整
nasub 功能必须 MySQL/PostgreSQL(站点日志副本也落应用库,无需 MongoDB)。

## nasub 必配项

| 配置 | 说明 |
|---|---|
| `extend.nasub.masterkey` | 主密钥,建议只经环境变量 `NASUB_MASTER_KEY` 注入(env 优先);≥32 字节;**不可轮换**,丢失即丢失全部密文 |
| `extend.nasub.trustedproxies` | 逗号分隔 CIDR,审计日志取真实客户端 IP 用 |

多租户(`database.databases` 出现非 `*` 键)会被启动校验拒绝——站点状态机与
站点状态机是全局单例。完整配置参考见 [config/README.md](config/README.md)。

## 数据模型速览

- `nasub_pool` 站点 / `nasub_template` 模板(一模板一站点)
- `nasub_channel` 渠道(本地 id 从 10000 起,防与站点自身渠道 id 混淆)+ `nasub_channel_placement` 推送状态(复合主键 ChannelId+PoolId)
- `nasub_supply` 上传批次(渠道主表:提交配置 + 分组 + 出账水位 billed_quota/billed_at)——渠道必挂批次,每批次一行
- `nasub_settle_bill` 批次账单(批次 × 账单日,面额/折扣/应付在 UTC 00:05 出账时冻结)+ `nasub_settle_run` 出账运行台账 / `nasub_settlement` 结账流水(append-only)+ `nasub_settlement_item` 旧冻结明细
- `nasub_channel_anomaly` 同步异常台账(消耗变少 / 站点模型超出配置 / 远端已删,按指纹并成一行累计)
- `nasub_portal_profile` 供应商档案 / `nasub_api_token` ptl_ 令牌 / `nasub_audit_log` 审计 / `nasub_auth_flow` proof / `nasub_auth_factor` 两步因子

演进史直接写在迁移文件名里:`cmd/migrate/migration/version/1794*.go` 与
`1795*.go`,按时间戳排序即功能迭代顺序(建表 → 菜单角色 → 拆除收敛 → 供应商自助 → 结算精化)。

## 测试

`make test` 全量跑,`-race` 是硬门禁(防实例复用串数据)。重点测试:

- `service/dial/conformance_test.go` —— 通用驱动 + newapi 预设与传统客户端对同一假站点必须同答(方言层的安全依据)
- `service/channels/create_test.go` —— 模型收窄保序、推送名
- `cmd/migrate/` 下各迁移的方言测试

## 更多文档

- 编码约定:[AGENTS.md](AGENTS.md)
- 架构与设计:[docs/architecture.md](docs/architecture.md)
- 第三方应用契约:[docs/contract.md](docs/contract.md)
- 运行与验收:[docs/operations.md](docs/operations.md)

## 许可

MIT,见 [LICENSE.md](LICENSE.md)(含上游版权声明)。
