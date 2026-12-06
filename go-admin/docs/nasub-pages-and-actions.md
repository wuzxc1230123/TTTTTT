# nasub 页面与交互设计文档

> 本文是 nasub 模块的**页面与按钮级**设计总账:每个页面长什么样、每个按钮
> 做什么(文案 key/动作/权限/API)、谁可见。回答「为什么这样设计」见
> `architecture.md`,对外契约见 `contract.md`,运维见 `operations.md`。
> 素材口径:2026-11 代码现状(含模板 extra/代理快照与渠道级高级编辑)。

---

## 1. 系统一句话与角色

nasub = **供应商上号 + 结算系统**:管理员在「站点(new-api 实例)」上配置
「渠道模板」,供应商按模板提交密钥,系统异步推送渠道到远端 new-api,并按
面额 × 折扣结算。

| 角色(role_key) | DataScope | 侧 | 能做什么 |
|---|---|---|---|
| `admin` 系统管理员 | 1 | 后台 | 全部管理:站点/模板/模型配置/供应商/结算/所有渠道;账号豁免 Casbin,菜单走 sys_role_menu 固化 |
| `nasub_portal` 供应商 | 5 | 工作台 | 上号、看/改/测自己的渠道、看自己的结账;后台管理 API 被 SupplierGuard 硬拒 |
| `nasub_portal_master` 总供应商 | 5 | 工作台 | 同供应商,另可发展子供应商(家族归结结算) |
| `nasub_portal_sub` 子供应商 | 5 | 工作台 | 仅添加供货/我的渠道 |

> 早期的 `nasub_super`/`nasub_admin` 两个「上号管理员」模板已下线
> (1805000000000):后台统一由 admin 角色承担,种子与存量库均已清理。

三层防线:**菜单过滤(可配错)→ Casbin(可配错)→ SupplierGuard(代码,
不可绕过)**(`middleware/supplier_guard.go:26-51`)。路由全部由后端菜单
动态下发(前端 `permission.ts` 按 component 字段 glob 加载);菜单标题
存库为中文,英文界面菜单仍显示中文(en-US/menu.ts 无 nasub 条目,有意
为之)。

**Dashboard 快捷卡**:admin 显示 站点管理/渠道管理/供应商管理/
结账日志 四卡;工作台三角色显示 我的渠道/结账记录 两卡。

---

## 2. 页面地图

| MenuId | 菜单 | 路径 | 组件 | 角色 |
|---|---|---|---|---|
| 9500 | 上号管理 | /nasub | 目录 | admin |
| 9501 | 站点管理 | /nasub/pools | views/nasub/pools/index.vue | admin(按钮权限 admin 通配 `*:*:*`) |
| 9510 | 渠道管理 | /nasub/admin/channels | → ChannelsPanel(**admin**) | admin |
| 9516 | 供应商管理 | /nasub/users | views/nasub/users/index.vue | admin |
| 9520 | 结账日志 | /nasub/settlement-log | views/nasub/settlement-log/index.vue | admin |
| 9522 | 渠道模板 | /nasub/templates | → TemplatesPanel | admin(**菜单已隐藏** 1797500000000,入口=站点行「渠道模板」弹窗;直连路由兜底) |
| 9526 | 数据预警 | /nasub/alerts | views/nasub/alerts/index.vue | admin |
| 9528 | 模型配置 | /nasub/type-models | views/nasub/type-models/index.vue | admin |
| 9538 | 折扣模板 | /nasub/type-rates | views/nasub/type-rates/index.vue | admin(1801600000000 改名「渠道分组」) |
| 9540 | 代理池 | /nasub/admin/proxy-pool | → ProxyPoolPanel | admin(入库/删除走 proof `proxypool.save`,无按钮位) |
| 9541 | 请求日志 | /nasub/admin/request-logs | → RequestLogsPanel | admin(只读,后台专用) |
| 9600 | 供应商工作台 | /portal | 目录 | portal(总供应商同;子供应商裁剪,见 1800100000000) |
| 9601 | 我的渠道 | /portal/channels | → ChannelsPanel(非 admin) | portal |
| 9605 | 结账记录 | /portal/settlements | views/nasub/settlements/index.vue | portal |
| 9615 | 请求日志 | /nasub/portal/request-logs | → RequestLogsPanel(portal) | portal(只读,仅名下,归属服务端写死) |

> 「角色」列为默认种子的可见面:后台页统一 admin(sys_role_menu 固化,
> 1800700000000/1805000000000),工作台页授 nasub_portal;`nasub_super`/
> `nasub_admin` 两个旧「上号管理员」模板已下线,不再出现在任何授权里。

**按钮权限点(F 级,= v-permisaction 值)**:
`nasub:pools:add/edit/delete/test`(9502-9505)、
`nasub:channels:add`(9511,portal 侧 9608 同串)、
`nasub:users:supplier/settle`(9517/9518)、
`nasub:templates:add/edit/delete`(9523-9525)、
`nasub:type-models:edit`(9529)、`nasub:type-rates:edit`(9539)。
渠道 CRUD 六条按钮位已删(1796700000000)——「渠道不可改不可删,上错就停用」。

渠道页后台/工作台是**同一组件** `ChannelsPanel.vue`(`props.admin` 分叉),
两侧交互不漂移。

**admin(系统管理员)的菜单同样走角色配置**(1800700000000):「admin 返回
全量菜单」的代码旁路已删,`getByRoleName` 一律按 `sys_role_menu` 查——
初始授权= 系统管理 + 供货管理全部,唯独不含供应商工作台 9600 子树;此后
增减 admin 菜单在「角色管理」里配(API 层 admin 仍走 Casbin 旁路,不受
影响)。

---

## 3. 安全骨架(按钮背后的三道闸)

1. **按钮显隐**:`v-permisaction`——只是 UI 收敛。
2. **Casbin**:API 按 role_key+path+method 授权。
3. **SupplierGuard**:pools/templates/type-models/type-rates/users 五族后台
   API 对有 `nasub_portal_profile` 的调用者一律 403 + 审计
   `user.backend_forbidden`。
4. **proof 密码二验**(`middleware/proof.go`):敏感操作前弹 ProofDialog
   输登录密码 → `POST /nasub/security/proof` 签发 `X-NaSub-Proof` 令牌
   (**会话窗口复用**,TTL 默认 300s 上限 1800s;错 5 次锁 15 分钟)。
   purpose 分布:pools/index=`pool.save`、TemplatesPanel=`template.save`、
   ChannelsPanel=`channel.save`、users=`settlement.save`、
   type-models=`typemodels.save`、type-rates=`typerates.save`。
   **供应商在渠道族豁免**(`RequireProofUnlessSupplier`):上号/启停/改
   Key 后端直放(定价已下线渠道覆盖列,折扣走特殊折扣申请审批流,
   审批 `rate.review` 用 `RequireProof`)。
   前端配合:portal 的 save/runKey 以空 token 直发,被拒时自动补弹
   proof(fallback)。
5. **密文**(secret.Box AES-256-GCM,AAD 绑字段,页面永不回显):渠道密钥
   `channel:<id>:key`、站点 PAT `pool:<id>:pat`、模板出口代理
   `template:proxy`。

---

## 4. 逐页面设计(每按钮:文案 key → 动作 → 权限 → API)

> 所有列表页共用 ProTable 内建按钮:搜索面板「重置 common.reset」「查询
> common.search」、卡片模式折叠切换、刷新 common.refresh、移动端 FAB 刷新。

### 4.1 站点管理(pools)

**数据源**:`listPools`。搜索:名称、状态(enabled/disabled/all)。

| 按钮 | i18n key | 动作 | 权限 | API |
|---|---|---|---|---|
| 新建 | common.add | `openCreate` 弹表单 | nasub:pools:add | addPool(+proof) |
| 行内接收新渠道开关 | nasub.pools.enabled | `toggleAccept` | — | updatePool(+proof) |
| 测试连接 | nasub.pools.test | `openTest`(el-steps 结果弹窗) | — | testPool(只试不存) |
| 修改 | common.edit | `openEdit`(getPool 回填) | nasub:pools:edit | updatePool(+proof) |
| 渠道模板 | nasub.pools.templates | `openTemplates`:弹窗内嵌 `TemplatesPanel :pool-id`(站点钉死,v-if 重建) | — | (模板族 API) |

表单:方言下拉(>1 种才显示;清单来自免鉴权 `GET /nasub/pool-dialects`,
当前仅 newapi)、名称(uniq)、地址 http(s)、**登录用户名/密码**(编辑
留空=保持;PAT 密封)。**改地址需 ElMessageBox 二次确认**
(nasub.pools.addressConfirm)。

### 4.2 渠道模板(TemplatesPanel)

**数据源**:`listTemplates`(SupplierGuard 后仅管理员)。搜索:名称、站点
(非钉死场景)、状态(默认仅启用)。

| 按钮/控件 | i18n key | 动作 | 权限 | API |
|---|---|---|---|---|
| 新建 | common.add | `openCreate`(等 pools/dialects/channelGroups 就绪;自动选第一个接收新渠道的站点并拉远端分组;默认绑第一个可选分组并按它带出模型) | nasub:templates:add | — |
| 行内启停开关 | nasub.templates.enabled | `toggleEnabled`→withProof | — | setTemplateStatus(+proof) |
| 修改 | common.edit | `openEdit`(回填+loadGroups;已绑定分组锁定) | nasub:templates:edit | — |
| 删除(popconfirm) | nasub.templates.deleteConfirm | `remove`;被存活渠道引用后端拒(报引用数) | nasub:templates:delete | delTemplate(**无 proof**) |
| autoBan 开关 | nasub.templates.autoBan | v-model | — | — |
| 「格式化」×4 | nasub.templates.formatJson | `formatJson`(非法就地报错) | — | — |
| 清除代理 checkbox | nasub.templates.proxyClear | 仅 hasProxy 时显示 | — | — |
| 保存 | common.dialogConfirm(:disabled=!ready) | `save`:JSON 就地校验→withProof→add/update | — | addTemplate/updateTemplate(+proof) |

**表单结构**(720px):基础字段(名称≤128 唯一含软删/**站点:自动选定后
锁定不可改(添加自动选第一个接收新渠道的站点,服务端同样拒绝改站点——
换站点=新建模板,设计 B3 修订)**/**渠道分组绑定(1801800000000 起):
不再选渠道类型——类型随分组派生快照落库,绑定创建后锁定不可换(换绑须
新建;存量未绑定行编辑时补选一次,服务端同样拒绝换绑)/远端分组下拉**
换站点重取/地址:Azure 显示「上号时随密钥填」/模型:**整单从所绑分组的
可用范围带出可删减**,范围空=textarea 自由填写/优先级/权重)+
**高级选项折叠区**(el-collapse 默认收起):
区域 other **按派生类型换装**(Azure→API 版本、Vertex→部署地区,纯区域名包
`{"default":…}`)、测试模型(留空=上号取所选第一个)、自动禁用开关、
标签、四个 JSON 字段(等宽+格式化+保存前校验先于 proof)、**出口代理**
(password 输入,密封不回显;留空=保持,勾选=清除)。

**合并语义**(上号时 `settings()`):模板基线垫底、请求 extra 逐字段
覆盖;Vertex/Azure 的 other「请求或模板任一提供即可」。代理**快照**进
渠道 Spec。

### 4.3 渠道管理(ChannelsPanel,admin/portal 共用)

**数据源**:`listChannels`(含消耗汇总 usage;30s 自动刷新,弹窗打开或
toggling 时跳过)。搜索:名称、站点、模板、状态、**归属(仅 admin)**。

| 按钮/控件 | i18n key | 动作 | 可见 | API |
|---|---|---|---|---|
| 顶部消耗汇总条 | nasub.channels.usageSummary | 只读 | 全部 | — |
| 添加供货 | nasub.channels.addTitle | `goUpload`:跳整页表单(后台 /nasub/admin/upload、工作台 /portal/upload);空态里的同一个按钮也走它 | nasub:channels:add | — |
| 行内启停开关 | nasub.channels.enabled | `toggleStatus`→withProof;平台管控站点被远端拒→警示 tag 并 localStorage 记忆 | **仅 admin**(portal 只读 tag;status=3 附「!」tooltip 状态原因) | setChannelStatus(+proof 供应商豁免) |
| 重试投放 | nasub.channels.retry(v-if push_state=failed) | `retryPush` | 全部 | retryPlacement |
| 生效折扣列(只读) | — | 类型折扣申请>类型默认折扣>1,改价走「折扣申请」审批 | 全部可见(admin 列) | — |
| 修改 | nasub.channels.keyAction | `openKey`(§4.5) | 全部 | — |
| 测试 | nasub.channels.test | `openTest`(§4.4) | 全部 | — |

列:本地 ID+远端 ID 次行、名称、站点、模板、模型摘要、推送状态 tag
(done/failed/partial/pushing/pending)+平台管控/禁用失败警示、消耗美元、
归属、折扣(类型折扣申请 vs 类型默认折扣)。

**单模板上号弹窗已下线**(原 AddSupplyDialog / ModelRangePanel 已删):渠道
管理页不再有页内上号表单,「添加供货」只保留整页入口(§4.2 的 /portal/upload
与 /nasub/admin/upload,共用 UploadPanel,按渠道分组匹配上号);`POST
/nasub/channels` 带 `template_id` 直接 400(提示改传 `group_id`)。

### 4.4 渠道测试弹窗(ChannelTestDialog)

| 按钮 | i18n key | 动作 |
|---|---|---|
| 模型筛选输入 | nasub.channels.testFilter | 过滤+回第一页 |
| 批量测试 | nasub.channels.testMatching/testAll(带数量) | `runBatch`:并发 5、间隔 100ms,逐行 testChannel |
| 停止测试 | nasub.channels.testStop/testStopping | `stopBatchRun`;**弹窗关闭即停** |
| 行内测试 icon | nasub.channels.test | `runOne` |
| 失败行「详情」 | nasub.channels.testDetails | 打开抽屉展示完整报错 |
| 抽屉「复制」 | nasub.channels.testCopy | 剪贴板复制 |
| 分页器 30/50/100 | — | — |

「默认」tag 标记行 = `channel.test_model || channel.spec_test_model`
(pending 渠道也有值)。行状态 tag success/error/testing/info+耗时。
API:`testChannel`(`POST /:id/test?pool_id`,timeout 100s;**带模板代理
的渠道,测试请求同走该 SOCKS5 出口**)。

### 4.5 修改渠道弹窗(keyDlg,680px)

站点/模板/标识/类型/模型**只读**(领域红线:渠道不可改名改模型)。可改:

| 区块 | 内容 | 说明 |
|---|---|---|
| 动态配置 | 同上号 schema,回填 spec 冻结值(EditExtra) | 可清空;Azure 地址对供应商隐藏,留空=不动(服务端回填) |
| **高级选项(仅 admin)** | 测试模型(留空保持,须在模型清单内)/autoBan/tag/四个 JSON 覆盖(格式化+校验) | **键感知合并**:请求出现的键替换(空串=清除)、缺的保留;改的是本渠道 spec 快照 |
| 密钥 | textarea 留空=保持密封密钥 | Vertex JSON 同上号校验 |

提交 `keyRun`:Vertex JSON+advJsonError 校验 → admin withProof/portal
直发 → `setChannelKey`(admin 带全量基线键+test_model;portal 只带动态
字段)。**服务端角色即规则**:供应商提交的基线字段一律以 spec 冻结值
覆盖(`overlayEditExtra`),管理员走 `mergeEditExtra`;供应商回填只含
other/settings/组织三字段(基线含 header_override 凭据不回显)。修改
同步全部投放,离线站点标 config_dirty 由 worker 重推。

### 4.6 proof 弹窗(ProofDialog)

密码输入(enter=确认,打开即清空)→ `nasub.proof.confirm`「验证并继续」;
`nasub.proof.dialogTitle`/`password`。useProof:令牌缓存
(expires_in−5s)复用;被拒「需要先验证身份」时 clear 重弹。

### 4.7 供应商管理与结算(users)

**数据源**:`listSuppliers`。列:用户名/昵称/类型/设为供应商时间/名下渠道
(批次数,总代行 = 家族合计)。提示条 `nasub.users.makeHint`。

| 按钮 | i18n key | 权限 | 动作 |
|---|---|---|---|
| 渠道管理 | nasub.users.channelManage | — | SupplierSuppliesDialog:按该供应商 user_id 复用主表面板 SuppliesPanel |
| 创建供应商 | nasub.users.createTitle | nasub:users:supplier | 一步建账号+工作台角色+profile(用户名/密码/昵称/类型) |
| 登记结账 | nasub.users.settle | nasub:users:settle | 两步弹窗(子供应商行的账归结到总代,不给入口) |
| 结账记录 | nasub.users.payments | nasub:users:settle | 支付记录弹窗 |

**登记结账两步弹窗**(账单的粒度是上传批次):
1. 勾选账单:过滤(批次标识模糊/渠道分类/渠道分组,分类联动分组下拉)、
   勾选表格(reserve-selection 跨页保留 + 服务端分页),一行 = 一个批次在
   一个账单日的增量:账单日/批次(标识 · #id)/渠道分类/渠道分组/渠道数/
   面额/折扣/应付(都是出账时点冻结的值);数据 `listSettleItems`
   (`label` / `type` / `group_id` 与后端 form 标签同名),合计覆盖全部筛选行;
   「结算所选」(:disabled=无勾选)。
2. 确认:descriptions(结算账单数/勾选面额合计)+汇率(默认 6.7)+支付金额
   (= 应付合计 ÷ 汇率,两位小数,可改;`nasub.users.resetAuto`「恢复自动」)
   +结算期间(可补记过去)+备注≤200 → `recordSettlement`(带 billIds)。
   **消耗与面额前端不传**:服务端从勾选账单的冻结值算出并随流水冻结;全有或
   全无(混进别家的/已结算的/不存在的账单整笔拒绝)。

**结账记录弹窗**:时间范围+搜索;点流水时间弹**结账明细**(共享组件
SettlementDetailDialog:这笔结账覆盖了哪些批次账单);合计条。

**冲销**:后端支持(`recordSettlement` 带 `reversesId`:负数金额、同供应商的
普通行、累计不超原额,容差 1e-9;冲销不回退账单的已结算状态),列表里原行
标「已冲销」、冲销行标「冲销 #id」;**页面暂无冲销入口**。对账单 CSV
(`GET /nasub/users/:id/statement`,期间批次消耗 + 结账流水)同样只有接口、
页面暂无入口。

### 4.8 结账日志(settlement-log,后台只读)

筛选:供应商下拉/昵称/时间范围;点流水时间弹**结账明细**(共享组件
SettlementDetailDialog:账单日/批次 · #id/分类 · 分组/渠道数/面额/折扣/
应付,均为冻结值;存量渠道账单显示模板与站点;更早的冻结明细没有账单日,
退回结算窗口列);窗口合计条。数据:`listAllSettlements`(super=全部,
admin=名下)。

### 4.9 数据预警(alerts,后台只读)

筛选:状态(open/recovered)/类型(渠道/站点)/时间范围;顶部未恢复计数。
worker 检测 used_quota_drop / quota_per_unit_drop,含旧→新值、跌幅、
次数、首末发现、恢复时间。数据:`listAlerts`。

### 4.10 模型配置(type-models,super)

按 8 个渠道类型维护**可选模型白名单**(约束模板模型取值;未配置=不限;
种子 1797400000000 可重置 1797700000000)。母表选类型(**dirty 切换需
确认**);每类型卡片:模型输入(回车/「添加」,逗号分隔批量)、筛选框、
行内「移除」、「保存」(:disabled=!dirty‖空)→ withProof
(typemodels.save)→ `saveTypeModels`。

### 4.11 折扣模板(type-rates,super)

按渠道类型配置**默认结算折扣**（折扣不再落在模板上；无行 = 面额 1，
种子 1801200000000 全部置 1）。单表 7 行（类型+分类 tag）：行内
el-input-number（4 位小数，0.0001–1000）+ 行内「保存」（:disabled=该行
无改动）→ withProof(typerates.save)→ `saveTypeRate`；改折扣只影响下一
张账（历史账冻结）。

### 4.12 结账记录(portal/settlements,只读)

时间范围筛选;顶部 descriptions 汇总(已用/已结/待结/快照时间 =
`getOwnSettlements`:已用 = 家族渠道快照合计,已结 = 已结算账单面额,
待结 = 已用 − 已结)+结算说明(出账时间 UTC 00:05 按批次出账、结算逻辑、
折扣、数字口径;家族一条仅总代可见);行点时间弹**结账明细**(与结账日志
同一个 SettlementDetailDialog);净额口径,含冲销/补记标记
(`listAllSettlements` 服务端过滤本人)。

### 4.13 请求日志(admin/request-logs,后台只读)

主表 = **批次 × 时间范围**的请求汇总:一行一个上传批次(请求数 / 有请求的
渠道数 / Tokens 入出 / 已用额度 $ / 平均耗时 / 首末请求时间),只列时间范围内
有请求的批次、消耗多的在前;页脚是筛选结果的合计。子表 = 点批次弹
**请求明细**(RequestLogDetailDialog):该批次的逐条消费日志(时间 / 类型 /
模型 / Tokens 入出 / 额度 / 耗时 / 渠道),时间倒序,游标翻页、不提供总数。

- 筛选(主表 search 槽):时间范围(必填,默认就是整段保留期即最近 15 天;单次
  最多 15 天,按模型时一样——超了按终点收窄并提示,更早于 15 天的日期不可选)、
  归属人(`user_id`,总代含名下家族)、批次标识(模糊)、类型、状态、模型(精确;
  填了主表改读明细)。
- 明细弹窗沿用主表**实际生效**的时间范围与模型筛选(模型可在弹窗里清掉),
  另可按该批次的渠道收窄;每页 20/50/100/200。
- 数据是 worker 每 10 分钟一轮从站点 `/api/log/export` 抄进应用库的**有归属的
  消费日志**(页面上的数字最多晚十几分钟),只保留 15 天
  (`extend.nasub.requestlog`,默认开启);不进任何金额口径(见
  docs/architecture.md「请求日志落库」)。美元列按站点单位换算,单位未知时为 0。
- API:`GET /nasub/request-logs/supplies`(start/end 必填)、`GET /nasub/request-logs`
  (supply_id/start/end 必填,续页带 cursor_at/cursor_log_id/cursor_pool_id)。
  SupplierGuard 挡供应商;「按人」只收窄调用者的可见集。
- 工作台入口(9615,/nasub/portal/request-logs):同一面板 `portal` 模式——同一份
  数据、同一套筛选,**归属由服务端写死为调用者本人**(`GET
  /nasub/portal/request-logs/supplies`、`GET /nasub/portal/request-logs`,接口
  不采信 user_id 参数),没有归属人筛选与归属人账号表;明细弹窗没有渠道筛选
  (渠道列表接口是后台专用)。总代也只见自己名下的,不含家族。casbin/菜单授
  nasub_portal 与 nasub_portal_master(1803600000000)。

---

## 5. 关键业务流程

```
上号:表单校验 → settings()(模板基线+请求 extra 合并,TestModel/代理快照
      进 Spec)→ 渠道行+pending placement 落库 → 返回 ids
      → worker 5s Drain:ClaimJob(租约 5min)→ 解密密钥(+解密代理走
      WithProxy)→ CreateChannel(按 remark 幂等查重)→ record 回填远端 id
      → 失败:拒收/10 次放弃(审计 channel.push),否则指数退避 30s→1h
匹配上号(template_id=0,上传页):分类+模型必填 → EnabledTemplates(type)
      ∩ 请求模型,交集非空即命中 → shapeMatched 逐命中定型(模板基线垫底,
      失败只判该命中)→ 逐命中同步推送(命中级 all-or-nothing 补偿)→
      nasub_supply 主表一行(提交配置,密钥不存)+ 渠道挂 supply_id 落库
      → 响应 {supply_id, ids, matches}:逐命中回执(模板/站点/交集/状态)。
      单模板上号(template_id>0)已下线:直接 400
修改:PUT /:id/key → overlay/merge 合并 → 同步全部投放(离线标 dirty)
      → UpdateChannelEdit 重写 spec(代理快照保留)
出账:worker 每天 UTC 00:05 → FreezeDailyBills:批次合计 − 主表出账水位 =
      增量 → 账单(批次 × 账单日,冻结面额/折扣/应付)与水位推进同事务,
      分块提交、台账(nasub_settle_run)断点续跑
结算:勾选批次账单 → 账单置为已结算并指向流水(全有或全无)→ append-only,
      消耗/面额由服务端从账单冻结值算出;冲销=负数行(reversesId)
测试:POST /:id/test → 远端渠道测试;带代理的渠道测试同走出口
状态同步:worker 5min Refresh 拉远端列表 diff 快照 → 金额回落→数据预警
```

## 6. 前端 API 映射表(api/nasub/index.ts)

| 函数 | 方法+URL | 页面 |
|---|---|---|
| listPoolDialects | GET /nasub/pool-dialects(免鉴权) | pools、TemplatesPanel |
| listPools / getPool / addPool / updatePool / testPool | /nasub/pools…(+proof) | pools |
| listTemplates / addTemplate / updateTemplate / setTemplateStatus / delTemplate | /nasub/templates…(+proof,删除无) | TemplatesPanel |
| listPoolGroups | GET /nasub/pools/:id/groups | TemplatesPanel |
| listTypeModels / saveTypeModels | /nasub/type-models…(+proof) | type-models、TemplatesPanel |
| listTypeRates / saveTypeRate | /nasub/type-rates…(+proof) | type-rates |
| listChannels / addChannel | GET、POST /nasub/channels(+proof) | ChannelsPanel |
| testChannel | POST /:id/test?pool_id | ChannelTestDialog |
| setChannelStatus / setChannelKey / setChannelRate / retryPlacement | /nasub/channels/:id…(+proof) | ChannelsPanel |
| listChannelTypes / listPoolNames | GET /nasub/channel-types、/pool-names | ChannelsPanel、users |
| listSuppliers / createSupplier | GET、POST /nasub/users | users、ChannelsPanel 归属、settlement-log |
| listSettleItems / listSettlements / recordSettlement | /nasub/users/:id/settle-items(label/type/group_id)、/settlements | users(登记结账、结账记录) |
| downloadStatement | GET /nasub/users/:id/statement(CSV) | 接口在,页面暂无入口 |
| listAllSettlements / getOwnSettlements | GET /nasub/settlements/all、/settlements | settlement-log、settlements |
| listAlerts | GET /nasub/alerts | alerts |
| listRequestLogSupplies / listRequestLogs | GET /nasub/request-logs/supplies、/nasub/request-logs | request-logs(请求日志) |
| listOwnRequestLogSupplies / listOwnRequestLogs | GET /nasub/portal/request-logs/supplies、/nasub/portal/request-logs | request-logs(请求日志,工作台入口:同一份数据,归属服务端写死为调用者) |
| issueProof | POST /nasub/security/proof | useProof(全部敏感操作) |

## 7. 数据模型速览(nasub_ 前缀)

`channel`(spec json+key_sealed+快照列;折扣列已删)、
`channel_placement`(state 机+dirty 标志+租约)、`template`(extra json+
test_model+proxy_sealed;settle_rate 列已删——折扣按类型配置)、
`pool`(pat 密封+dialect)、
`portal_profile`(供应商唯一判据,level 三级)、`settlement`/`settlement_item`、
`supply`(渠道主表/上传批次:提交配置 + 分组 + **出账水位** billed_quota/
billed_at)、`settle_bill`(批次账单:批次 × 账单日,冻结面额/折扣/应付;
状态 1 未结算 / 2 已结算 / 3 已结转;存量渠道账单靠 channel_id 回链)、
`settle_run`(每日出账的运行台账,按账单日唯一,带游标/心跳/尝试次数)、
`rate_apply`(特殊折扣申请,按渠道分组)、`channel_group`(渠道分组:折扣/
可用模型范围/启停)、`audit_log`(只写)、`auth_flow`(proof 令牌)、`data_alert`、
`type_models`。渠道本地 id 从 10000 起(与远端 id 不混淆)。
请求日志三张表(只插不改、无自增 id、无软删):`request_log`(明细:站点消费
日志的副本,主键 `(pool_id, created_at, log_id)` 是幂等键,MySQL 上按天分区,
15 天过期整分区丢弃)、`request_log_hour`(小时汇总:批次 × 小时 × 渠道,主表读
它;每轮同步后从明细整段重写)、`request_log_cursor`(每站点的同步游标 / 汇总进度 /
丢弃的缺口 / 最近一次错误,与行同事务推进)。

## 8. worker 与审计

单写者锁(nasub_worker)下:Pusher(5s Drain:推送/调和/补偿删孤儿)、
Refresh(5min 快照+预警)、retryLoop(30s 重开站点)、siteLoop(5min
单位巡检)、auditPurgeLoop(90 天保留期)、dailyLoop(每天 UTC 00:05 出账,
失败后每 10 分钟重试)、Pusher 的请求日志同步(启动 15 秒后第一轮、此后每 10
分钟一轮:各站点读至现在后重写小时汇总)、requestLogMaintainLoop(每小时维护
请求日志的按天分区与保留期)。指标
`nasub_placement_pending/push_failures_total/pool_up`、
`nasub_request_log_synced_total{pool}`/`nasub_request_log_lag_seconds{pool}`。

审计 Action 全集:pool.create/update、template.create/update/delete/
status、channel.create(v1/token)/test/rate/status/edit/delete/
placement_retry/push/create_compensate、user.*(supplier/create_supplier/
unsupplier/backend_forbidden/supplier_role_mismatch)、
settlement.create/statement、settle.cutover(口径切换迁移,Detail 是清理与
结转的报告)、auth.proof(失败)、type_models.save。
**只记键名不记值**(extra_keys/proxy set-clear)。

## 9. 设计原则(红线)

1. **渠道不可改不可删**——上错就停用;改名/改模型不提供(CRUD 死接口已拆)。
2. **地址永远模板说了算**(SSRF):提交的 base_url 一律忽略(Azure 逐
   资源地址例外,随密钥)。
3. **基线归管理员**:模板 extra 与渠道高级覆盖只对管理员可见可改;供应
   商提交的基线字段服务端强制以冻结值覆盖。
4. **快照语义**:代理/extra/折扣在提交时冻结,改模板只影响下一批;账单
   冻结当时折扣,改折扣只影响下一张账。
5. **面额是唯一事实源**:日志口径永不改写,折扣只做账口径。
6. **密文不回显**:渠道密钥/站点 PAT/模板代理;留空=保持,勾选=清除。
7. **敏感动作三闸**:按钮权限 → casbin → proof;动钱(settlement)与动
   配置(template/pool/channel/type-models)必须二验;供应商渠道族豁免
   (同一密码会话已验)。
8. **异步可观测**:上号即返回,推送状态/失败原因/离线补偿对操作者可见。
9. **门户/后台同源**:ChannelsPanel 一组件两态,交互不漂移;工作台数据
   服务端过滤,不靠前端藏。

## 10. i18n 命名空间(zh/en 镜像,check:i18n 强制)

`nasub.pools / users / channels(+channels.tf 类型动态字段)/
settlements / settlementLog / alerts / templates(+templates.category)/
typeModels / proof / requestLogs(请求日志页)`。公共按钮文案走 `common.*`(add/edit/delete/
dialogCancel/dialogConfirm/dialogBack/search/save/refresh/close…)。
