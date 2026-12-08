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

业务配置认领 `settings.yml` 的 `extend.nasub` 一节(`config.ExtConfig.NaSub`):
nasub 在启动时(`runtime.Setup`)读一次,定成 worker 的 `Tunables`——改这些间隔
要重启进程才生效(框架的配置热重载不换这一份)。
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

上号(供应商门户或管理员代上)落库:`nasub_channel` + 每目标站点一条
`nasub_channel_placement`。**匹配上号**(上传页,template_id=0)先写一行
主表 `nasub_supply`(提交的配置:分类/模型/模式/代理/RPM/extra,密钥不
存——方案 B 不变),命中的渠道挂 `nasub_channel.supply_id` 作子表:按模型
交集(请求模型 ∩ 该分类启用模板清单)每命中一个模板落一条渠道,命中级
all-or-nothing(失败补偿只回滚该命中),逐命中回执随响应返回。推送在提交请求内同步完成(方案 B:密钥只随
请求飞行、不落库;没推出去的命中不落库,处置是带上密钥「补齐」),投放状态机
`pending → pushing → created / failed`——worker 的「推送」只剩读回核对:

- pushing 兼作 5 分钟租约,worker 崩溃后可被重新认领
- 退避与限速:每渠道最多 10 次尝试、冷却 1 分钟;站点级推送限速 60 次/180s
- 脏标(StatusDirty / ConfigDirty / KeysDirty)驱动后续同步
- 脏标作业(状态/配置改动)失败可重试(前端"重试推送"按钮 → placement retry);
  创建本身失败不补推——密钥不在库里,重试接口如实回「请用同一把密钥重新上号」

渠道归属只有一个权威 `OwnerUserId`(提交的供应商或代上号的管理员),
`AdminId` 是派生副本;不支持转移所有权。渠道状态里有两个特殊语义:
`StatusPending`(本地已禁用但某站点还没改过去)与 `PlatformManaged`
(站点为登录凭据接入,禁用/删除会被远端拒绝)。

本地渠道 id 从 10000 起——与站点自身的 new-api 渠道 id 是**两个 id 空间**,
任何比较逻辑都要先想清楚比的是哪个。

### 渠道同步（启用集合轮转 + 账单核对 + 对账兜底）

worker 的读侧(`worker/pusher.go` 的 Refresh)按三类集合分层,预算随集合走:

- **轮转集合 = 启用渠道**(`RecentEnabled`,列表接口自带的 status=1 过滤):
  游标分页续读,每 5 页(≤500 行)分批 `CASE` 落库(消灭长事务与大 `IN` 列表)。
  进行中的全量轮转**绝不因中途新漂移被清零重置**(改为置位 `dirtyAgain`,
  扫完尾部页面后再连开下一圈,尾部渠道永不饿死)。配置多出口 SOCKS5 代理
  (`extend.nasub.syncproxies`)时按出口并发分片翻页。
- **转禁用/删除 = 自适应缺席检测**:对账完成时,「本圈启用页没见到的自有 id」
  进 backlog。批量禁用(>20 条且 `disabledTotal/100 < len(backlog)`)先走
  `RecentDisabled`(status=0, 100 条/次)批量收回状态,仅残余疑似删除走逐 id 点读。
  **压制只认成功的读**:点读失败的 id 留在 backlog 下圈重试;长已确认禁用
  (`StaleDisabledIDs`)被跳过。无论同步禁用/软删(`applyStatus`)、异步补推
  (`reconcile`)还是远端被动禁用(`drainBacklog`),统一登记账单核对。
- **账单核对**(`nasub_bill_check` 表,`channel_id` 唯一索引 + `(pool_id,done,due_at)`
  按站点隔离索引):渠道转禁用后每 2 分钟经 Asynq `high` 队列读一次
  log-stat(type=2 全量 SUM),同步写回 `placement.state_json` 并按所有投放合并重算
  快照(后续快照轮绝不覆盖回退);读数稳定**且距禁用 ≥3 分钟**才收官(20 分钟硬截止)。
  单位未知的站点不落快照且**绝不关闭核对行**,延期重试等单位就绪。每日账单冻结
  (`FreezeDailyBills`)与快照同步均带 `IncludeDeleted: true`,软删渠道照常出账平账。
- **全量对账与日志尾随**:指纹漂移、重启、1 小时兜底走全量;稳态走消耗日志尾随
  (按过滤 `channel==0` 前的 `RawCount < 100` 判尾,大流量触发成本熔断直切全量,
  页帽截断按 `Oldest` 缩窗推进不死循环)。
- **Redis + Asynq + `redis_rate` 基础设施**(`service/syncinfra/`):
  配置 `extend.nasub.redisaddr` 后启用 Asynq 四档优先级队列(`critical > high > default > low`、
  `TaskID` 无滞留去重)、`go-redis/redis_rate` GCRA 全链路统一平滑限流(`Budget.Wait` 匀速发包 +
  解析上游 HTTP 429 精确 `Retry-After` 退避，pusher 读写 / board / site 共用)以及每站点游标、
  `pass_seen` Redis Set 和 `backlog` 持久化(重启秒级续传且零误判缺席风暴;MySQL 仍是账单/快照
  唯一真相源,启动时自动将未结 `BillCheck` 补种入队)。未配 Redis 时自动退回进程内 `x/time/rate`。
- **new-api 原生高速通道(自动能力探测 + 老版本/受限角色静默降级)**:
  不改上游一行代码,通过可选能力接口(`newapi/{FastBulkAPI,LogExportAPI,BatchStatusAPI,AuditEventsAPI}`)
  自动启用四条提速路径:
  1. `GET /api/log/export` 10 秒级 NDJSON 流式消耗同步(1 次 GA 配额、零分页截断,无权限自动降级 `LogTailPage`);请求日志落库每十分钟另起一次导出,不搭这一拍(见下文「请求日志落库」);
  2. `GET /api/audit` 10 秒级人工操作审计感知(单渠道改/禁/删秒级点读,批量/Tag 变动即时唤醒全量,每拍至多点读 30 个;渠道 id 在 `other.op.params.id`;接口是 2026-09 才有的,更早的版本与无权限一样静默降级);
  3. `GET /api/channel/search` 按 `type` 分片 2000 行大页直拉(50× 提速;若魔改版截断 ≤100 自动降级 `RecentEnabled`);
  4. `POST /api/channel/status/batch` 50 条聚合批量启停(100× 写提速;老版 404 自动回退单条 `SetStatus`)。
- **预算与五分钟契约**:读预算 `extend.nasub.statecalls`(每出口每 180s,
  默认 240,界 30–2000)。上游 GA 桶默认 360/180s 按源 IP 计(**不改上游**),
  支持高速通道的标准站点单出口几十秒完成 10 万渠道校对 + 10 秒级准实时消耗更新;
  受限站点走标准分页时,配置 3 个 `syncproxies` SOCKS5 出口即可将 10 万渠道压进 ~4 分钟。
  Drain / Refresh / Realtime 独立 goroutine,每池互斥锁防重入——同一个站点同一时刻
  只跑一个导出,请求日志的十分钟一轮也排这把锁。

### 看板数据同步（同一逻辑）

boardLoop(boardevery 一轮,默认 180s)按同一模式收口。首页前端取同一节奏
轮询(每 3 分钟一次,读缓存包不触碰站点),内容未变的轮询由版本短路兜成空响应:

- **抓取事件化**:`/api/log/stat` 的窗口聚合答案(quota/rpm/tpm)是站点的
  变化指纹——指纹没动且小时边界未滚(序列切片的边界全在整点),上一轮的
  29 天用量序列(`/api/data/`,重查询)原样复用,静默站点每轮只花一次
  stat 调用。
- **写侧守卫**:包内容(站点行 × 字段)没变就不重写、不换版本——
  `generated_at` 从"每轮刷新"改为**内容版本**(只在数据变化时移动),读侧
  轮询 `version` 命中即回 `{unchanged:true}`,零载荷;整包 JSON 不再每分钟
  重写一次。
- **心跳判活**:版本不随轮次移动后,"没有新包"不再等于"链路停了"。worker
  每轮 touch 缓存行的 `updated_at`(`board.Touch`),读侧按服务端时钟算
  `worker_stale`(>5×boardevery)随响应下发,前端据此提示——不受客户端
  时钟偏差影响,也不再把静默误报成停摆。
- 顺带修掉折叠 Top-N 的存量 flaky:并列配额时排序不稳定,同一份数据
  轮与轮可折出不同的模型名集合(也会假触发内容守卫),并列改按名字定序。

### 用量口径（日志同步已下线）

日志同步链路（nasub_site_log 表、pool_sync 游标、冲突队列、站点日志导出）
已整体移除（查询用的请求日志副本是另一条链路，见下一节）。结算与对账的「已用」口径是渠道快照：worker 的渠道推送循环按
站点巡检刷新 nasub_channel 的 CachedUsedQuota，reconciliationOf 按归属人家族
汇总即为已用。账单的粒度是**上传批次**（渠道主表 nasub_supply）：每日出账把
批次下全部渠道的快照合计与其出账水位之差记成一条账单。登记结账弹窗按
批次账单勾选（`settle-items`），提交带 billIds；消耗与面额由服务端从账单
冻结值算出。不勾账单的手工金额提交也可（只记结账行，无明细）。

快照口径是站点渠道行的 used_quota，个别站点部署的中继从不回写该列（恒 0，
消耗日志却照记）。worker 对**活跃集合**（本轮日志尾随/逐 id 读到的渠道）中
的 0 值行追加一次 `/api/log/stat`（type=2，不限时间窗），取大者修正
placement 缓存行，列表、汇总与结算随之一致；该读取
与渠道行读取共享站点级读限速，且只对活跃的 0 值渠道发起——正常站点不多花
一次调用（全量对账轮不再对所有 0 值渠道逐个 stat：十万渠道的库上那是几天
的调用量）。状态、名称、模型等其余字段仍以渠道行为准，照常整行同步。

### 请求日志落库（只读副本，不进任何金额口径）

「供货管理 · 请求日志」页的数据源（`service/requestlog/`）。worker 按自己的
节奏（`requestlogevery`，默认每 2 分钟）发起一轮 `/api/log/export` 导出（不搭十秒级实时消耗那一拍），把**有归属的
消费日志**按行抄进应用库，只保留 15 天。它是查询副本：结算与对账的「已用」
仍是上面渠道快照的口径；页面上的数字比站点晚几分钟。

- **只保存有归属的消费日志**：类型是消费（一次成功请求的用量），且站点的
  渠道 id 要对得上本系统的投放（`nasub_channel_placement` → 归属人 / 批次）。
  错误、退款不是请求的用量，充值 / 管理 / 系统 / 登录更不是；站点上不属于
  本系统渠道的日志没有归属人——全部在入库前丢弃。渠道在本系统里被删之后，
  它删除前产生的日志仍然有归属，照样落库。
- **自己的节奏，不碰实时**：实时消耗照旧走它十秒一拍的消费导出；请求日志的
  同步是 worker 里每个站点一条循环，启动 15 秒后第一轮、此后每 `requestlogevery`
  （默认 2 分钟）一轮，一轮
  把每个站点读到「现在」，读完重写小时汇总。站点每个用户同一时刻只允许一个
  导出，所以同步的每个窗口都和实时导出排同一把站点锁：实时正占着就留给下一轮
  （下一轮的窗口本来就回退一个重叠期），窗口之间松锁，实时那一拍不会被同步
  挡住。欠账的站点一轮里一个窗口接一个窗口地读，每个站点一轮至多 12 个窗口、
  2 分钟，剩下的下一轮接着。
- **窗口与游标**（`sync.go`）：结算期 30 s（窗口上界离「现在」留一截）、重叠
  120 s（每轮起点回退，吃掉迟到与时钟偏差的行）、单次导出至多 3600 s、失败
  减半到 15 s、行数上限 20 万、每 2000 行连游标一起落库。游标存在
  `nasub_request_log_cursor`，与行同一事务推进；主键
  `(pool_id, created_at, log_id)` 是幂等键，重读的第二份被键挡掉——崩溃只会
  重读一小段，不会跳。流是从新到旧的，所以断流的存档点是「已读到的最旧
  时间 − 1」，已读的行先入库。没读全的窗口若读到的行全在旧游标之前（流已经
  从它们上面走过），按读全算——站点报的行数对不上、或流总断在同一行时，游标
  才不会永远停在那一点；原因记在游标行的 `last_error`。
- **站点时钟**：游标最多推到站点 `Date` 头 − 结算期，站点时钟慢也不会把稍后
  写进「已读窗口」的行永久跳过。没有日志 id 的站点（ClickHouse）写负数的
  内容哈希。
- **小时汇总**（`rollup.go`，每轮同步之后）：主表读 `nasub_request_log_hour`
  （批次 × 小时 × 渠道），每个小时从明细**整段重写**、绝不累加——重读的重叠段
  不会被数两次。
- **保留期**（`retention.go`，worker 的维护循环每 10 分钟跑一遍）：MySQL 上明细表按 `created_at` 按天
  分区，预建到今天 +3 天，过期整分区 DROP；非 MySQL 退化为按键分批删除。
  汇总行同一边界清理，主表不会汇总一个明细已经没了的日子。站点落后超过
  保留期时直接丢缺口，缺口区间记在游标行里。
- **查询**（`apis/request_logs.go`）：主表 = 批次 × 时间范围（必填，单次最多
  15 天——保留期、单次查询的上限、日期选择器能选到的最早日期是同一个数；按
  模型时主表改读明细，上限不变），只列有请求的批次、消耗多的在前，带
  筛选结果的合计；明细 = 一个批次的逐条行，时间倒序，游标续页、不算总数。
  可见范围与其它读侧同一把尺（供应商本人 / 总代家族 / 管理员自建链 / 全量），
  「按人」只收窄不放大；可见集解析为空时主表答空、明细答 404。供应商工作台
  另有一个 portal 读侧（`RequestLogOwn`，/nasub/portal/request-logs…）：同一份
  数据、同一套筛选，归属由服务端写死为调用者本人——不接受 user_id 参数，
  总代也只见自己名下的，不含家族。
- **配置** `extend.nasub.requestlog`：`enabled`（默认开）、`keepdays`（1–15，
  默认 15）、`backfilldays`（0–keepdays，默认 0 = 从启用时刻起记；只对某个
  站点的首次同步生效，删掉该站点的 `nasub_request_log_cursor` 行即可重新回填）。
- 指标 `nasub_request_log_synced_total{pool}`、`nasub_request_log_lag_seconds{pool}`。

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

供应商可见面还有一条字段级红线(不在路由层,在 service 的 DTO 收口):
模板出口代理与模板 base_url 一样不下发(`Types`)——那是运营方基础设施,
供应商无权得知。

### 供应商家族(供应商/总代/子供应商)

供应商分三级,档案行 `nasub_portal_profile.level` 记层级(1 供应商 / 2 总代 /
3 子供应商),**父子链复用 `sys_user.create_by`**(总代创建子供应商时,
子供应商的 create_by 即总代)——所有权链那一列兼任家族链,不加冗余父列:

- **建号与角色矩阵**:管理员经 `POST /nasub/users` 建供应商(1)与总代(2);
  总代经工作台 `POST /nasub/portal/subs` 建子供应商(3)。该路由组**不挂
  SupplierGuard**(调用者是供应商),「仅总代」由 casbin 与服务内层级校验
  双重把守。三个工作台角色按矩阵下发菜单:
  `nasub_portal`(供应商)=全部基础页(我的渠道/添加供货/结账
  记录/操作记录/折扣申请);`nasub_portal_master`(总代)=再含「子供应商
  管理」;`nasub_portal_sub`(子供应商)=仅 添加供货/我的渠道
  (建子供应商即赋此角色,存量 level=3 由迁移批量降级)
- **家族查询**:`familyUserIDs`(总代=自己+名下子供应商)、
  `settleOwnerOf`(子供应商→其总代,其余=自己)、`profileLevelOf`
  (service/suppliers.go)
- **总代的渠道视野=家族**:`Caller{Level, FamilyUserIDs}` → `Scope()`
  对总代返回家族 owner 集合——「我的渠道」/渠道操作覆盖名下
  子供应商的渠道(归属列下发 owner);普通供应商与子供应商只看自己
- **家族操作面**:上号归属不放开——供应商(含总代)一律只能为自己上号
  (resolveOwner);**折扣申请覆盖家族**(EffectiveRates 候选:渠道 owner 的
  最新通过申请 > 其总代的同类型申请 > 类型默认折扣 > 1——子代理无需重复申请,
  子代理自己的申请仍优先);**对账单(Statement)的期间渠道消耗按家族账单
  聚合**,与三数口径一致

### 结算体系

账单的粒度是**上传批次**（渠道主表 `nasub_supply`，一次上号提交一行），不是
渠道子表：渠道必挂批次，批次的增量 = 其全部渠道（含软删）`cached_used_quota`
合计 − 主表的出账水位。

- **出账水位**:`nasub_supply.billed_quota` / `billed_at` 是节点——上一次
  计入账单的期末读数与时刻。**主表即水位**:账单落库与水位推进在同一事务
  (`commitBills`),每条账单的 `quota_start` = 主表当前水位、`quota_end` = 本次
  读数,账单链（每条期初 = 上一条期末）由此保证
- **每日出账**(`FreezeDailyBills`,service/bills.go;worker/daily.go 只管
  节奏:UTC 00:05 一轮,失败后每 2 分钟重试、当天续跑;清扫(核对行补登记与兜底
  复核)每天一遍,重试只接着冻结):只给供应商名下的批次记账
  (归属人没有 portal 档案的批次没有结算对象),批次合计不高于水位就不出账;
  面额/折扣/应付在记账时点冻结,永不更新;状态 1 未结算 / 2 已结算 / 3 已结转
  (口径切换时被并入期初批次账单的存量渠道账单),结算后 `settlement_id`
  指向结账流水;(supply_id, bill_date) 唯一,同日重跑幂等;站点重置读数跌破
  水位不记账(涨回水位以上才再计费),错过的日子不按日插值,一条账单覆盖
  实际跨度
- **高并发口径**(与推送同步同一套):单写者锁下只有一个副本出账;一轮的
  运行台账 `nasub_settle_run` 按账单日唯一(running / done / failed,带游标、
  心跳、尝试次数),重启或失败从游标续跑,心跳停了 30 分钟的 running 行视同
  残行;按批次 id 分块(500 一块),每块内「查重 → 批量插入(行数须等于条数)
  → 按旧水位推进(带比较的 UPDATE,行数须等于条数)」,任一步不符整块回滚;
  读数走按 supply_id 聚合的一条索引查询,没有渠道的批次不读
- **折扣**:渠道表与模板表都不存折扣——按「渠道分组」配置
  (`nasub_channel_group.settle_rate`)。生效价 = 归属人最新通过的特殊折扣
  申请(`nasub_rate_apply`,供应商按分组发起、管理员审批)> 总代的通过申请
  (家族折扣,`admin_id` = owner 的 create_by)> 批次 `group_id` 的分组折扣
  (启用中的分组)> 1(`channels.RateIndex`,每轮加载一次);改价只影响之后
  出的账单
- **append-only 流水**:`nasub_settlement` 只有插入;冲正写负数行
  (`ReversesId` 指向被冲销原行,只能冲普通行、不得把原行冲成负)。
  冲销是钱的更正,不回退账单的已结算状态
- **结算动作**:管理员在结账弹窗勾选未结算的批次账单(可部分,可跨页)→
  落一笔流水 + 账单置为已结算(`RecordSettlement`),**全有或全无**:勾选里
  混进别家的、已结算的或不存在的账单整笔拒绝,带状态条件的批量更新行数须
  等于勾选数;本笔的消耗/面额由服务端从账单冻结值算出,前端不传;不再写
  `nasub_settlement_item`(账单即冻结明细,流水回放按 kind 分 supply /
  channel / item 兼容旧数据)
- **期间**:`paid_at` 是该笔自身的结算期间(nil = 录入即期间),期间过滤一律
  `COALESCE(paid_at, created_at)`;对账单(`Statement`)的期间消耗按批次
  聚合
- 对账三数(`reconciliationOf`):已用(家族渠道快照合计,软删渠道在内,
  一条聚合 SQL)/ 已结(已结算账单面额合计)/ 待结(已用 − 已结,含尚未
  出账的增量)
- **家族归属**:管理员只与供应商/总代结算,子供应商归结到其总代——
  账单挂在各自 owner 名下,总代的结算弹窗按家族账单展开;对子供应商
  直接登记结账被拒,总代行名下还有子供应商不得取消
- **口径切换**(迁移 1803400000000):渠道必挂批次——无主表的存量渠道
  (supply_id 为空或指向不存在的批次)连同投放/核对行/账单/旧冻结明细硬删,
  站点上的远端渠道不动(清单写进 `settle.cutover` 审计日志,由运营清理);
  归属人不是供应商的、已结算却找不到流水的、渠道已不存在的账单删除;
  其余未结算的渠道账单按批次并成一条期初批次账单;出账水位按各渠道最新
  账单的期末(没账单的退回旧冻结明细)初始化;批次缺分组的按子渠道模板回填

### 同步异常台账(nasub_channel_anomaly)

worker 的同步轮把它读到的每个渠道与上一轮落库值、与配置对一遍,对不上的
记进台账(`service/channels/anomalies.go`;`nasub_data_alert` 表与「数据预警」
页已随迁移 1801500000000 下线):

- **消耗变少**(`quota_drop`):本轮读到的消耗低于上一轮落库值——站点重置了
  读数,或渠道被带外重建
- **站点模型超出配置**(`models_mismatch`):远端 models 多出配置外的模型
- **远端已删**(`remote_deleted`):站点上的渠道已不在
- 同一问题(渠道 + 站点 + 类型 + 形状)按指纹并成一行:重复出现只累加次数与
  最近发现时刻,不每轮新增行;名称/分组/站点/归属人是发现时刻的快照,渠道
  改名或删除后仍读得出问题在哪
- 后台「同步异常台账」页(`GET /nasub/channel-anomalies`)按类型/时间查询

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
