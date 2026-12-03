# 架构说明

> 本文记录**为什么这样设计**与不易从代码直接读出的语义。
> 编码规范见根目录 `AGENTS.md`,第三方应用接入见 `docs/contract.md`。
> 系统由两部分组成:框架层(用户/角色/菜单/鉴权/迁移,来自 go-admin)与
> nasub 业务层(站点/渠道/结算)。先框架后 nasub。

---

## 框架层

### 数据权限(DataScope)

`PermissionAction()` 中间件从数据库取出当前用户的 DataScope 存入 `gin.Context`;
Service 查询时通过 `actions.Permission(tableName, p)` 这个 GORM Scope 追加 WHERE。
五档语义:`1` 全部、`2` 自定义(关联部门)、`3` 本部门、`4` 本部门及以下
(按 `sys_dept.dept_path` 前缀)、`5` 仅本人。**过滤依据是 `create_by` 字段**,
参与数据权限的表必须内嵌 `models.ControlBy`。

总开关 `application.enabledp`,默认 false——关闭时所有数据权限配置立即失效,
排查"看不到数据"先确认此项。五档之外的值 fail-closed(加 `1=0`),
不会越权、只会空结果。

nasub 的读侧(结账)复用同一套 scope 语义:`data_scope=1` 全部、
供应商=自己、其余管理员=自己创建链,按钮权限 `nasub:logs:scopeAll` 再放开
user_id 过滤(实现见 `app/nasub/service/readside.go`)。

### 配置扩展

业务配置认领 `settings.yml` 的 `extend:` 下自己那节:
`config.RegisterExtend[T]("nasub")` 返回访问器,每次配置热重载原子换快照。
配置值支持 `${ENV_NAME}` 环境变量占位。完整配置参考见 `config/README.md`。

### 数据库连接

连接从请求上下文取(`pkg.GetOrm(c)`),**不要用全局 DB 变量**。
框架支持按 host 注册多库(多租户),但 **nasub 部署禁用多租户**
(`app/nasub/setup/setup.go` 启动校验直接拒绝):站点推送状态机、日志同步
游标、worker 单写者锁都是全局单例,天然假设一个业务库。

### 数据库迁移

迁移文件在 `cmd/migrate/migration/version/`,文件名前 13 位毫秒时间戳,
按文件名升序执行,已执行版本记录在 `sys_migration` 表。
**已执行过的迁移文件不可修改**,调整一律新建迁移。

nasub 的功能演进史可以直接按迁移文件名读:`1794997549xxx` 系列从建表、
菜单二分区(后台「上号管理」vs「供应商工作台」)开始,中段是持续的拆除收敛
(按 Key 测余额、系统设置、数据看板、读侧四页陆续下线),后期是供应商自助
与结算精化(paid_at / 冲正 / 折扣 / 明细)。

### 构建注意

- 默认构建禁用 CGO;SQLite 需 `-tags sqlite3`(CGO + gcc)
- `mode: prod` 不注册 Swagger 路由
- JWT secret 为空 / 默认值 / 短于 32 字节:dev 打错误日志,**其它模式拒绝启动**
  (`common/middleware/auth.go`);JWT 中间件是全局单例 `GetAuthMiddleware()`

---

## nasub 层

### 总体数据流

```
供应商(门户) ──上号──▶ nasub_channel + placement(落库即返回)
                              │
                              ▼
                    worker(单写者,数据库锁选主)
                    ├── pusher:按站点限速推送渠道 ──▶ 站点管理 API
                    ├── 站点巡检:刷健康站点的额度单位(可配) ──▶ nasub_pool
                    └── 站点重试 / 指标
                              │
                              ▼
读侧:结算/对账 ◀── MySQL(业务库;已用=渠道快照 CachedUsedQuota)
```

### 站点是 sync-only 的

一个站点 = 一套被管理的 new-api 实例,**只有管理 API 地址 + 凭据,
没有任何站点数据库连接**。用量口径是站点管理 API 的渠道快照。
这是刻意的设计决策(迁移史上的 D6):直连站点库在版本升级、方言差异、
只读副本上都会静默出错,管理 API 是站点唯一承诺稳定的面。

保存站点前的连通性预检(Check)分四步:站点类型 / 管理接口 / 状态接口
(日志导出与重复检测两步随日志同步下线)。改地址必须同时交新凭据并显式确认;保存走乐观锁 `Version`。

### 方言层:PoolAPI 接口 + 注册表

站点方言只有一种:**newapi**,由传统客户端 `service/newapi/Client` 实现
(`connection/dialect.go` 分发),业务层只面向 `newapi.PoolAPI` 接口面
(渠道 CRUD / 测试 / 多密钥 / 分组 / 状态)。凭据 = `用户名:密码`,
登录换 dashboard JWT 自动续期。

**站点类型决定模板方式**:`connection/dialect.go` 的方言注册表每条携带
`channel_types`(该类型站点的模板可选渠道类型),模板表单据此自动给出
供应商清单与渠道目标(本站点 + 其远端分组),service 侧模板校验同源。

**扩展插口(新增站点类型的完整步骤)**:
1. 实现 `newapi.PoolAPI`(业务层唯一面向的接口面);
2. 在 `connection/dialect.go` 的 `dialectRegistry` 注册(表单下拉 + 模板可选渠道类型);
3. 在 `buildPoolAPI` 分派;
4. 前端在 `CHANNEL_TYPE_CATALOG` 补该类型的渠道 schema(go-admin-ui)。

sub2api 方言与描述符框架(声明式 JSON + 通用驱动 + bridge 适配)已整体退役:
存量 sub2api 站点行保留(渠道历史与结算引用),重启后以「未知站点类型」
显示不可用,其模板由迁移停用。

### 渠道推送状态机

上号(供应商门户或管理员代上)只落库:`nasub_channel` + 每目标站点一条
`nasub_channel_placement`。推送异步进行,状态机
`pending → pushing → created / failed`:

- pushing 兼作 5 分钟租约,worker 崩溃后可被重新认领
- 退避与限速:每渠道最多 10 次尝试、冷却 1 分钟;站点级推送限速 60 次/180s
- 脏标(StatusDirty / ConfigDirty / KeysDirty)驱动后续同步
- 失败可重试(前端"重试推送"按钮 → placement retry)

渠道归属只有一个权威 `OwnerUserId`(提交的供应商或代上号的管理员),
`AdminId` 是派生副本;不支持转移所有权。渠道状态里有两个特殊语义:
`StatusPending`(本地已禁用但某站点还没改过去)与 `PlatformManaged`
(站点为登录凭据接入,禁用/删除会被远端拒绝)。

本地渠道 id 从 10000 起——与站点自身的 new-api 渠道 id 是**两个 id 空间**,
任何比较逻辑都要先想清楚比的是哪个。

### 用量口径（日志同步已下线）

日志同步链路（nasub_site_log 表、pool_sync 游标、冲突队列、站点日志导出）
已整体移除。结算与对账的「已用」口径是渠道快照：worker 的渠道推送循环按
站点巡检刷新 nasub_channel_placement 的 CachedUsedQuota，reconciliationOf
汇总即为已用。登记结账弹窗按渠道勾选（`settle-items` 出各行剩余结款，
自该渠道上次结款水位起算），提交带 channelIds 即按快照水位冻结渠道明细；
不勾渠道的手工金额提交也可（只记结账行，无明细）。

快照口径是站点渠道行的 used_quota，个别站点部署的中继从不回写该列（恒 0，
消耗日志却照记）。worker 每轮快照对 0 值渠道追加一次 `/api/log/stat`
（type=2，不限时间窗——与「实时账单」合计同源同数），取大者修正 placement
缓存行，列表、汇总与结算随之一致；该读取与渠道行读取共享站点级读限速，
且只对 0 值渠道发起——正常站点不多花一次调用。状态、名称、模型等其余
字段仍以渠道行为准，照常整行同步。

### 主密钥盒

`service/secret/`:masterkey(HKDF)派生 TOTP / NewAPI / ChannelKey 三个子密钥,
AES-GCM 加密,密文绑定 AAD(`pool:<id>:pat`、`channel:<id>:key`…)——密文与
字段身份绑死,挪列等于作废。**masterkey 不可轮换**:所有站点凭据、渠道密钥、
两步验证因子都在盒里,丢钥匙 = 丢数据;这也是它只经环境变量注入的原因。

### proof 二次确认与审计

敏感写操作要求"重新证明是本人":`POST /nasub/security/proof` 用登录密码换
60 秒一次性令牌(SHA-256 入 `nasub_auth_flow`,CAS Delete 一次性消费,
请求头 `X-NaSub-Proof`)。错误密码 5 次/15 分钟锁 15 分钟。
purpose 白名单限定了令牌用途,不能拿站点的令牌去结算。

领域事件(上号、改价、结算、冲突裁决…)写 `nasub_audit_log`(只写不读,页面已下线;worker 每日按 `auditkeepdays` 清理,默认 90 天),
`WithoutCancel` 5 秒超时(不阻塞业务事务),自动脱敏——不落密钥/PAT,
new-api 文本先过 `MaskKeys`。

### 供应商边界

供应商不是独立表,是 `sys_user` + `nasub_portal_profile`(存在即供应商)。
边界由两道机制守,与角色配置无关:

- **SupplierGuard**(`middleware/supplier_guard.go`):有档案的调用者在一切
  后台管理 API 上被拒——就算管理员误把后台角色授给供应商账号也拦得住。
  挂点:站点/模板/用户/审计/可选模型五个后台路由组,加读侧的看板与预警
  (`router/readside.go`;结账两页除外——那是工作台自己的账,scope 已限本人)
- **菜单二分区**:供应商角色所持菜单必须全部位于「供应商工作台」目录子树内,
  `MakeSupplier` 前置检查,否则拒绝并审计

供应商可见面还有两条字段级红线(不在路由层,在 service 的 DTO 收口):
模板出口代理与模板 base_url 一样不下发(`Types`),实时账单的 token_name
(站点客户的令牌名)对供应商恒空(`RequestLogs`)——前者是运营方基础设施,
后者是站点客户标识。

### 结算体系

- **append-only**:`nasub_settlement` 只有插入;冲正写负数行(`ReversesId`
  指向被冲销原行,只能冲普通行、不得把原行冲成负)。已结 = SUM(全部行),
  冲销自动净额化
- **明细冻结**:结账时按与弹窗预览同一条定价路径计算每渠道
  面额/折扣/应付,同事务写入 `nasub_settlement_item`,永不更新——改价只影响
  下一张账
- **折扣查找**:渠道级覆盖 > 模板 > 1(原价);应付 = 面额 × 折扣,
  面额按快照水位口径,永不改写
- **期间**:`paid_at` 是该笔自身的结算期间(nil = 录入即期间),期间过滤一律
  `COALESCE(paid_at, created_at)`
- **渠道水位**:每渠道的"已结到哪里"= 明细行 `window_end` 的最大值(被完全
  冲销的结账其明细被忽略,窗口重开);`settle-items` 的"剩余面额"从水位起算
- 对账三数(`reconciliationOf`):已用(快照列求和,软删渠道在内)/
  已结(SUM)/ 待结(差,负数=预付)

### 数据预警(nasub_data_alert)

渠道消耗与站点额度单位正常只增不减;worker 的定期同步在写入前先比上一次
的值,变少(过 `dataalert.Dropped` 容差:0.01 配额单位或基线的 0.1%)即落
`nasub_data_alert`:

- **渠道消耗回落**:pusher 的快照通道按 `channelevery`(默认 5 分钟)比 `cached_used_quota`;宕站
  渠道保留旧值,不误报
- **额度单位回落**:站点巡检(siteLoop)按 `siteevery`(默认 5 分钟)对健康站点调状态接口比
  `nasub_pool.quota_per_unit`(不发布单位的方言静默跳过)
- 同一 (kind, target) 聚合到一条 open 行:次数累计、当前值取最低、落差取
  最大;值回到基线后自动标记已恢复,历史保留
- 后台「数据预警」页(`GET /nasub/alerts`)按状态/类型/时间查询,
  `openCount` 是当前筛选的未恢复条数

### 程序 API(programapi)

挂在**引擎根**(不在 `/api/v1` 下),路径与 new-api 兼容(`/api/channel` 等),鉴权是 `Authorization: Bearer ptl_…` 对
`nasub_api_token.token_hash`(SHA-256),独立限速 120 次/180s/用户。
这是给外部程序(脚本、监控、供应商自动化)的稳定面——兼容是设计目标,
别把它挪进 JWT 路由组。

### worker 单写者

`worker.Start` 在 `cmd/api/server.go` 的初始化链里以 goroutine 启动,先抢
数据库锁(MySQL `GET_LOCK` / PG `pg_try_advisory_lock`):**拿不到锁的副本
只读**——推送、同步、重试全部停,API 照常服务。多副本部署因此是安全的,
但要注意"任意时刻可能另一个副本持锁",一切后台任务的中间状态都要可重入。
Prometheus 指标在 `worker/metrics.go`。


---

## 参考

- 编码规范:`AGENTS.md`
- 配置参考:`config/README.md`
- 第三方应用契约:`docs/contract.md`
- API 文档:`go generate` 生成,dev 模式下访问 `/swagger/admin/index.html`
