# 供应商门户体验重构方案（对标 TokenRIO）

面向 nasub 门户（供应商工作台）与管理台渠道页的体验重构。方法：逐页面对比
TokenRIO（tokenrio.com，同类供给门户的体验标杆）与 nasub 现状，找出"不人性
化、不直观、页面不整洁"的具体成因，给出分级改造方案。**不放松任何既有治理
红线**（模板即下发物、渠道不可改删、proof、密钥密封、SSRF 防线），只改
"呈现与交互层"和少量读侧数据。

## 0. 结论摘要

nasub 是"治理优先"的设计：模板、密封、状态机、结算水位都严谨，但**把内部
概念直接暴露给了供应商**。TokenRIO 是"供给体验优先"：供应商只需理解
"分类 → 密钥 → 提交"三步，其余概念全部被系统吸收。差距不在能力，在
**概念负担、信息密度、反馈闭环**三处：

| 差距维度 | 现状痛点 | TokenRIO 做法 | 改造方向 |
| --- | --- | --- | --- |
| 概念负担 | 上号前须懂"站点→模板→标识→密钥模式" | 选分类、贴密钥，两步完成 | 合并选择器、标识自动生成、密钥模式自动识别 |
| 信息密度 | 列表 9-10 列平铺 + 30s 自动刷新 + 680px 弹窗塞满动态表单 | 分组/列表双视图，列少而清，上号是独立页 | 拆页、分组视图、复合状态列 |
| 反馈闭环 | 首页只有欢迎语；消耗只有累计水位 | 控制台统计卡、每日快照、需求缺口、公告、令牌自助 | 补读侧数据，零治理风险 |
| 配置负担 | 管理台建一个模板跨 3 页 4 步、每步被 proof 密码打断；术语黑话（"供应商"=渠道类型、"方言"） | 上号是唯一核心流，配置概念全被系统吸收 | proof 会话化、表单分区、快捷值、向导引导 |

## 1. 定位差异（先讲清楚，避免照搬跑偏）

| | TokenRIO | nasub |
| --- | --- | --- |
| 业务形态 | 平台自营聚合，供应商只交 key，平台自己建渠道 | 供应商向多个 new-api 站点上号，站点是外部主体 |
| 治理模型 | 供应商可自填 base_url、代理、按模型覆盖 | 模板即下发物，`base_url` 一律忽略（SSRF 防线） |
| 渠道生命周期 | 可编辑、可删除 | 不可改不可删，上错就停用（`1796700000000`） |
| 结算 | 额度 + 约合美元双口径 | 快照水位 + 冻结 + 冲销，严谨度更高 |
| 敏感操作 | Turnstile 人机验证 | proof 二次密码（供应商豁免） |

结论：TokenRIO 的**交互组织**值得学；它的**自由度**不能学。下文每项改造
都标注是否触碰红线。

## 2. 逐页面对比与重构项

### 2.1 信息架构

| TokenRIO | nasub 现状 | 问题 |
| --- | --- | --- |
| 概览/控制台（统计+健康度） | dashboard 欢迎语 + 2 个快捷卡 | 供应商登录后看不到任何自己的数据 |
| 上传密钥（独立页，批量/单个页签） | 上号藏在列表页工具栏弹窗 | 核心动作没有专属入口 |
| 渠道管理（管理表格） | admin/channels（同组件） | 可对齐 |
| 我的渠道（分组视图/列表视图） | portal/channels 平铺 | 无聚合视角 |
| 模型缺口（实时需求） | 无 | 供给侧无引导 |
| 消费快照（每日明细） | 无（只有累计水位 + 结账记录） | 消耗趋势不可见 |

**重构目标菜单树**（供应商工作台 /portal）：

```
工作台
├── 控制台        /portal/dashboard     统计卡 + 需关注 + 最近结账（新增）
├── 上传密钥      /portal/upload        独立分步页（从弹窗升级）
├── 我的渠道      /portal/channels      分组视图/列表视图（增强）
└── 结账记录      /portal/settlements   现状保留，顶部汇总已有
```

管理台 /nasub 侧同步：渠道管理复用增强后的 ChannelsPanel；上号入口同样
指向 /portal/upload（admin 代上场景走同一页面，传 user_id）。

### 2.2 上号（改造最大项）

现状（`go-admin-ui/src/components/nasub/ChannelsPanel.vue`，956 行）：
680px 弹窗内装"站点→模板→标识→动态 schema（类型附加字段）→模型只读→
密钥三模式→Vertex JSON 上传区"，全量平铺。供应商第一次面对：两个下拉
联动（`channel-filter-options.ts`）、必填标识（要想名字）、三选一密钥
模式 radio。

TokenRIO 对应页：分类卡片一次点选 → 贴密钥 → 高级选项默认折叠（快捷值
按钮）→ 提交。标识可不填（自动生成）。

**重构设计（不放松治理）**：

1. **独立页面 + 分步表单** `/portal/upload`（新文件
   `views/nasub/portal/upload/index.vue`，ChannelsPanel 只留列表职责）：
   - Step 1 「上到哪」：把 站点+模板 合并成**模板卡片选择器**——每张卡片
     展示 类型 tag + 站点名 + 分组 + 状态，点选即同时确定 pool/template
     （数据源 `GET /nasub/channel-types` + 模板列表已够）。卡片按供应商
     类型分组，停用模板不出。
   - Step 2 「贴密钥」：textarea + 自动模式识别（单行=单个、多行=批量、
     Vertex API Key 模式强制单个、.json 拖入=批量多行）。三选 radio 降级
     为自动识别结果的可覆盖标签，不再是必答项。
   - Step 3 「高级选项」：类型附加字段（Azure 地址等）默认折叠（沿用
     `ProviderFields.vue` 渲染器，改 collapsible 容器）。模型只读区随
     Step 1 卡片展示，不单独占一屏。
2. **标识（label）改为可选**：空则后端生成 `auto-YYYYMMDD-HHMMSS-<4位>`。
   - 后端 `app/nasub/service/channels/create.go`：`validLabel` 改为
     "空→生成、非空→校验 1-40"；批量提交时同一请求共享一个自动 label
     （与 TokenRIO"同批归同标签"语义一致，天然成为分组视图的批次键）。
   - 弹窗内 40 字输入框 + 推送名规则长文案可以整段删除。
3. **本批去重**：`CleanKey` 逐行 trim 时顺带按行去重（保序），返回
   `提交 N / 去重 M` 提示。跨批次不去重（保持"同 label 每次独立渠道"
     的现有领域规则）。
4. 上传结果反馈：成功提示从"已提交 N 个渠道，后台推送中"升级为
   **跳转我的渠道（分组视图）并高亮该批次行**，推送状态在列表里可见，
   形成闭环。

红线检查：base_url 仍一律忽略；密钥密封、幂等 remark、50 个上限、
Codex/Vertex 模式约束全部不动。

### 2.3 我的渠道 / 渠道管理（页面整洁主战场）

现状痛点（具体到列）：
- 平铺列：渠道ID（本地+远端双行）、推送名称、站点、模板、模型（折叠）、
  状态（开关+警示）、消耗、推送（5 态 tag + 2 警示 tag）、归属、折扣、
  操作——**同一屏幕 10+ 信息通道**。
- 30 秒自动刷新（弹窗打开时跳过）会打断阅读/勾选。

**重构设计**：

1. **分组视图（默认）**：按 label 聚合行——批次标识、Key 数量、状态
   汇总（启用 x / 停用 y / 自动禁用 z）、该批累计消耗（$）、推送汇总
   （完成/失败/排队）、操作（展开/重试/测试）。数据全部来自现有列表接口
   的行分组，前端聚合即可，`useTable` 改为"取全量后本地分页"或后端加
   `group_by=label` 参数（推荐后端，`service.go` 查询层加聚合分支）。
2. **列表视图（精简列）**：
   - 渠道ID 列只显本地 id，远端 id 移入行 hover/详情。
   - **状态、推送、警示三列合并为一个复合状态列**（一个 tag 图标 +
     popover 展开明细），屏幕列数从 10 降到 6-7。
   - 消耗列保留（供应商最关心钱）。
3. **30s 自动刷新降为默认关**：改为"手动刷新 + 有 pending/failed 行时
   该行级自动轮询"；或至少改 60s 并加视觉节流提示。勾选/勾账场景不受
   打断。
4. ChannelsPanel.vue 956 行按视图拆组件：
   `ChannelsTable.vue`（列表）/ `ChannelsGrouped.vue`（分组）/
   `ChannelStatusCell.vue`（复合状态列）/ 上号弹窗迁出后主文件预计
   降到 400 行内。

### 2.4 控制台（反馈闭环第一块）

现状：`views/dashboard/index.vue` 供应商只见欢迎卡 + 快捷卡（用量看板
接口已随 `1794997549121` 下线）。

**重构设计（全部用现有数据，零新表）**：
- 统计卡四枚：我的渠道数、启用中、累计已用（$）、待结（$）——数据源
  `GET /nasub/channels` 的 UsageSummary + `GET /nasub/settlements`
  汇总（两个接口均已存在）。
- 「需关注」列表：推送失败/禁用失败/自动禁用渠道（列表接口的
  cached_status=3 与 placement failed 过滤即可，admin 侧另有数据预警页）。
- 「最近结账」三行（settlements 前 3 条）。
- 分时段问候保留。

### 2.5 消费趋势（补一张读侧表）

现状：消耗只有 `cached_used_quota` 累计水位（worker 每 5 分钟刷新），
没有按日切片；供应商看不到"今天用了多少"。

**重构设计**：
- 新表 `nasub_daily_usage`（date, user_id, channel_id?, used_quota,
  按日冻结快照差量）——worker `pusher.go snapshots()` 已在刷新水位，
  顺手落"当日首见水位/当前水位"，日终结算差量（单写者已保证幂等）。
- 工作台加「消费快照」页（或并入控制台图表）：日消耗、折线、占比、
  涉及渠道数。口径与结账水位完全一致（同一 `cached_used_quota` 源），
  不产生第二口径——这是结算系统，**绝不能像 TokenRIO 那样出现
  "额度/约合美元"双轨**。
- 「刷新今日实时」= 触发一次 worker 快照（现有 channelevery 参数即可）。

### 2.6 供给侧引导（模型缺口）

TokenRIO 的模型缺口页是"平台缺什么，供应商补什么"。nasub 的对应物：
**模板/类型的渠道缺口**——每个模板现有渠道数、最近推送失败率、站点
是否停收，向 admin 展示"哪个模板供给不足"；供应商侧展示"平台当前
最欢迎的类型"（引导上号方向）。
- P2 期做，数据源：placement 状态 + 渠道聚合，无新概念。
- 可选：缺口卡片带"一键复制通知"（发供应商群用），对齐 TokenRIO 运营
  手法。

### 2.7 令牌自助与公告（运营触达）

- **ptl_ 令牌自助管理**：现状令牌只能直插数据库（token_hash 是
  SHA-256）。表 `nasub_api_token` 已在，补三个接口
  （list/create/revoke）+ 工作台「API 令牌」页（生成一次明文展示、
  作废、最近使用时间）。权限裁剪说明照抄 TokenRIO 的披露风格
  （"令牌仅程序 API 域，不能做结算/账号操作"——nasub 天然如此，
  写出来即可）。
- **公告**：新表 `nasub_announcement`（标题/正文/生效窗口）+ 管理台
  发布页 + 工作台顶栏铃铛（未读计数 localStorage）。替代现在
  "政策变更靠口头传达"的现状。

## 3. 配置侧（管理台）体验分析与重构

供应商侧之外，管理台的配置链路是"不人性化"的另一重灾区：接入一个新类型
须跨三个页面走四步，且**每一步都被 proof 密码弹窗打断**。

### 3.1 现状链路（admin 视角）

```
① 站点管理   建站+登录凭据 → proof 密码 → 另点"测试连接"弹窗
② 可选模型   母表选类型 → 子表逐个/逗号加模型 → proof 密码
③ 渠道模板   9 字段 640px 弹窗（选完站点+类型才出动态区）→ proof 密码
④ 上号       站点+模板联动下拉 → proof 密码（admin 代上时）
```

### 3.2 痛点清单（定位到行）

| # | 痛点 | 代码位置 |
| --- | --- | --- |
| C-1 | **proof 每动作必弹**：连续配置要反复输密码；且 proof 弹窗 + withProof/proofRun 逻辑在四个页面复制粘贴（每处约 30 行） | pools:159-196、templates:378-401、type-models:216-239、ChannelsPanel |
| C-2 | 模板表单"**供应商**"实指渠道类型（OpenAI/Azure/Anthropic…），不是人——术语误导；可选模型页却叫"类型"，上号页叫"供应商"，三页三个叫法 | templates:99-106 |
| C-3 | 结算折扣 0–1000、4 位精度、后端"0 视为 1"——语义反直觉且无快捷值、无"应付=面额×折扣"预览；优先级/权重两个裸数字无任何 hint | templates:140-149 |
| C-4 | 编辑模板时切换渠道类型**静默清空** baseUrl/models/priority/weight，无确认 | templates:346-351 `onTypeChange` |
| C-5 | 模板动态区选完站点+类型才出现，表单高度跳变；9 字段平铺无分区 | templates:109-150 |
| C-6 | 站点"**方言**"只剩 newapi 一种仍要用户先选；且登录密码的 hint 复用了方言 note（`selectedSecretHint` 与 `selectedDialectNote` 返回同一数据） | pools:80-85、211-214 |
| C-7 | 改地址确认是表单底部**复选框**，易忽略，保存被拒才知道 | pools:101-103 |
| C-8 | 建完站点要另点"测试连接"；跨页无"下一步"引导（站点→模板→上号断链） | pools:64 |
| C-9 | 可选模型子表无搜索过滤（50+ 模型找目标费劲）、无复制/导入快捷 | type-models:60-87 |

### 3.3 改造项

1. **proof 会话化（配置侧最大减负项）**：
   - 后端：`nasub_auth_flow` 的 proof TTL 从 60 秒改为可配置（默认 300 秒），
     窗口内同 purpose 令牌可复用（`middleware/proof.go`）。
   - 前端：抽 `composables/useProof.ts` + 共享 `ProofDialog`，替换四处复制的
     proof 代码；同 purpose 令牌缓存 5 分钟，弹窗可"清除验证"强制重输。
   - 安全边界不缩水：审计照写、TTL 有界、purpose 之间不互通、供应商侧
     敏感操作依旧豁免逻辑不变。比现状（每动作一密码）体验大幅提升。
2. **术语统一**：全部页面统一叫"**渠道类型**"（模板表单"供应商"、
   可选模型"类型"、上号页"供应商"三处归一），语言包一次性改名，
   zh/en 同步。
3. **模板表单分区（不增删字段）**：三区块——基本信息（名称/站点/渠道
   类型）→ 路由配置（分组/地址）→ 结算参数（优先级/权重/折扣），用
   el-divider 分隔（templates 页已有 divider 先例）；折扣加快捷值
   0.5/0.8/0.9/1 + 底部实时预览"面额 $1.00 → 应付 $0.80"；优先级/权重
   各补 form-hint；编辑时切渠道类型先 ElMessageBox 确认再清空。
4. **站点表单**：方言仅一项时默认选中并折叠为一行 tag（选择能力保留、
   视觉降级）；改地址确认从复选框改为保存时 ElMessageBox；修正登录
   密码 hint 重复绑定；**保存成功后自动跑一次测试连接**（复用现有
   el-steps 结果弹窗），toast 附"去建模板"入口。
5. **可选模型**：子表加过滤框；加"复制全部""从模板导入"（选一个模板
   带入其 models）两个快捷按钮——对齐 TokenRIO"复制所有模型"手法，
   数据全在本地。
6. **三步接入向导（P2）**：站点/模板列表空态与控制台给"建站点 → 建模板
   → 上号"引导卡，每步完成 toast 带下一步按钮。新管理员不看文档走完
   接入。

## 4. 页面逻辑与风格一致性规范

本节是硬约束：P0-P2 所有新增/改造页面必须通过本规范，避免"新页面像另一个
系统"。**学 TokenRIO 的结构，不搬它的皮肤**——统计卡行、分段视图切换、
分步表单、高级项折叠全部用现有 Element Plus 体系实现，视觉与站点管理/
供应商管理页无差异。

### 4.1 逻辑一致性（交互契约）

| 契约 | 规则 | 现有先例 |
| --- | --- | --- |
| 页面骨架 | 一律 PageContainer + （可选汇总条）+ 筛选区 + 工具栏 + 表格 + 分页；上号独立页也走 PageContainer，标题/面包屑来自菜单 Title | pools/users/settlement-log 全部如此 |
| 筛选契约 | 筛选项 ≤4；状态默认"已启用"；日期默认当月；站点↔模板联动只允许出现在渠道域 | ChannelsPanel 现状 |
| 状态语义 | 全模块一张状态映射表（启用=success、停用=info、自动禁用/失败=danger、排队/推送中=warning、平台管控=warning tag），抽成共享组件，禁止每页自配色自文案 | 现各页 tag 已基本一致，固化成代码 |
| proof 流 | 上号/启停/改密钥/折扣/结算/模板保存统一走共享 `useProof()` + `ProofDialog`（zh/en `proof.*` 文案已有），会话窗口内同 purpose 复用（见 3.3-1），不发明第二种确认方式 | middleware/proof.go + 前端弹窗 |
| 弹窗 vs 页面 | 简单确认=ElMessageBox/popconfirm；小表单（改密钥、折扣）=弹窗；多步/大表单（上号）=独立页 | 现有规律，固化 |
| 空状态 | el-empty + 引导动作按钮（如"去上传密钥"），不再出现纯"暂无数据" | type-models 子表自定义空提示先例 |
| 刷新逻辑 | 手动刷新优先；自动刷新只在存在 pending/failed 行时开启且可关 | P0-4 落地 |
| 数字口径 | 消耗展示 2 位、结算 4 位、折扣 4 位；负数红色 + tooltip 口径说明 | users 页待结列先例 |
| 路由/keep-alive | `defineOptions({ name })` 必须等于菜单 menu_name；菜单种子同步迁移 | CI 已守护 |

### 4.2 风格一致性（视觉契约）

1. **组件库唯一**：Element Plus ^2.14.4，不引入第二套 UI。TokenRIO 的
   分类卡片→`el-card` 选择器；分段视图切换→`el-segmented`（或 el-radio-group
   按钮态）；统计卡→`el-statistic`/desc 与 settlements 顶部
   `el-descriptions` 汇总同款。
2. **语义色唯一**：只用 Element Plus 语义色（success/warning/danger/
   info/primary），tag size 统一 small；自定义色需评审。
3. **图标**：`@element-plus/icons-vue`，与菜单 icon 语义对齐
   （上传=Upload、渠道=Connection、账务=TrendCharts）。
4. **间距/栅格**：沿用 PageContainer/ProTable 现值；统计卡条 el-row
   gutter 与 settlements 汇总一致；分步表单用 el-steps + 每步独立卡片
   （pools 测试连接弹窗的 el-steps 是现成先例）。
5. **字号层级**：跟随现有 nasub 页（H2 页题 + 表格正文 + 辅助小字）；
   不引入 TokenRIO 的营销大字重与品牌标语风。
6. **文案语气**：沿用 nasub.ts 现有风格——短句、说结果不说术语
   （"后台推送中"而非"placement 已入队"）；中英两侧同步新增 key，
   过 `parity.spec.ts` 与 `check:i18n` CI。

### 4.3 一致性走查清单（每个新页面合并前过一遍）

- [ ] 骨架=PageContainer，与相邻页无结构跳变
- [ ] 状态 tag 全部来自共享 StatusTag 映射，无本页私有色
- [ ] 敏感操作走 proof 弹窗，purpose 复用既有命名
- [ ] 空态有引导动作；加载有 v-loading/:loading
- [ ] 金额精度/颜色规则与 users/settlements 一致
- [ ] zh/en 语言包同步，CI 绿
- [ ] defineOptions name = 菜单 menu_name，keep-alive 生效

## 5. 框架层对比与优化

对比 TokenRIO 可观测到的框架事实（React 18 + React Router 7.18.5、history
干净 URL、Turnstile/Insights、后端下发 menus/permissions）与 go-admin-ui
现状。结论先行：**不换框架**——Vue 3.5 + Element Plus 2.14 是现代栈，
§4 一致性规范已锁定组件库唯一；React 迁移零净收益。优化集中在路由模式、
按需引入、依赖瘦身三件实事。

### 5.1 已做对的（比想象中好，先守住）

- 路由级懒加载 + `manualChunks` 精细分块（element-plus / vue 独立 chunk、
  EP locale 包刻意保持分割），vite.config.mjs 注释记录过 echarts 370KB
  进 entry 的真实回归与修复；
- gzip 压缩（vite-plugin-compression2）+ **首屏预算守护**
  （`scripts/check-first-paint.mjs`，500KB 预算，`pnpm check:size`）；
- 工程化体系完整：vitest + playwright e2e（mocked/live/shots 三项目）+
  api 契约检查 + i18n 奇偶校验，`test:ci` 一条链全绿门禁；
- i18n 就绪后才 mount（首屏语言正确）；后端 sys_menu 驱动动态路由 +
  Casbin——与 TokenRIO 的 menus/permissions 下发思想一致，架构不落后。

### 5.2 差距与优化项

| 维度 | TokenRIO | nasub 现状 | 优化项 |
| --- | --- | --- | --- |
| 路由模式 | history 干净 URL（/login、/dashboard） | **hash 模式**（/#/nasub/pools）；GA 因此手动 page_view | F-1 |
| 组件引入 | — | `app.use(ElementPlus)` 全量 + 全部图标全局注册 | F-2 |
| 依赖健康 | — | **五个零引用死依赖**（见下） | F-3 |
| 挂载包袱 | — | globalMethods 双前缀注册、$filters、Pagination/AppPagination 双名、main/router 仍是 JS | F-4/F-5 |

**依赖体检结果**（grep src 全量验证）：`moment`、`core-js`、`codemirror`、
`vue-codemirror`、`vue-count-to` 在源码中**零引用**——codemirror 是 Demo/
开发工具模块下线后的遗留，moment/core-js 是 Vue CLI 时代产物。仍在用的：
fuse.js（HeaderSearch）、vue-cropper（头像）、screenfull、write-excel-file、
js-cookie、nprogress。

### 5.3 优化项明细

1. **F-1 hash → history 路由**：
   - 前端：`createWebHashHistory` → `createWebHistory`；删除 hash 时代
     遗留的 auth-redirect 中转页；
   - 后端：gin 加 no-route fallback 返回 index.html（`/api` 与静态资源
     除外）——部署侧仅需一处；
   - 联动收益：`utils/analytics.ts` 里 `send_page_view: false` 本是为
     hash 路由打的补丁（hash 应用在 GA 眼里是单页），切 history 后
     恢复自动 page_view；
   - 收益：供应商门户 URL 干净可分享（把"我的渠道"链接发给合作方）、
     直链/刷新不再依赖 hash 解析。
2. **F-2 Element Plus 按需引入**：`unplugin-vue-components` +
   ElementPlusResolver 替代全量 `app.use`；全量 CSS → 按需样式
   （dark css-vars.css 与 tokens.css 保留全局，dark 主题依赖它）；
   图标从全局注册 300+ 收敛为按需。验收：`check:size` 首屏预算对比
   + e2e 三项目回归（ProTable 814 行及历史模板有隐式组件引用，
   是主要回归面）。
3. **F-3 依赖瘦身（零风险，当天可完成）**：`pnpm remove moment core-js
   codemirror vue-codemirror vue-count-to` + 清理 shims-vendor.d.ts
   对应声明。
4. **F-4 全局挂载收敛（渐进，不单独立项）**：新代码直接 import 的约定
   已有（main.js 注释），旧的双前缀/双名注册随页面重构顺手清理。
5. **F-5 TS 渐进（P2）**：main.js、router/index.js 迁 TS；动态路由
   （stores/permission.ts 已是 TS）是类型收益最大处。

## 6. 分阶段实施

### P0 快赢（1-2 天级，纯前端 + label/proof 两处后端）

| # | 事项 | 涉及文件 | 验收 |
| --- | --- | --- | --- |
| P0-1 | label 可选 + 自动生成（空→auto-…，同批共享） | `service/channels/create.go`、上号表单 | 空标识提交成功，列表可见 auto 批次 |
| P0-2 | 批量密钥行去重提示 | `create.go CleanKey` | 重复行只建一个渠道，提示"N 提交 / M 去重" |
| P0-3 | 状态/推送/警示三列合一 | ChannelsPanel.vue → ChannelStatusCell.vue | 列数 ≤7，popover 可看明细 |
| P0-4 | 自动刷新默认关 + 失败行级轮询 | ChannelsPanel.vue | 勾选不再被打断 |
| P0-5 | 上号弹窗内"类型附加字段"默认折叠 | ProviderFields.vue 外层 | 默认只看到 密钥+标识，字段数 ≥2 才出现折叠区 |
| P0-6 | dashboard 供应商统计卡（现有接口拼装） | views/dashboard/index.vue | 四卡 + 需关注 + 最近结账可见 |
| P0-7 | proof 会话化（TTL 60s→默认 300s 可配置）+ useProof composable 去重 | middleware/proof.go、新 composables/useProof.ts、四页接入 | 连续配置 5 分钟窗口只输一次密码；四处复制的 proof 代码归一 |
| P0-8 | 模板表单术语/快捷值/hint（"供应商"→"渠道类型"，折扣快捷值+应付预览，优先级/权重 hint） | templates/index.vue + 语言包 | 三页叫法统一；填折扣即可见应付金额 |
| P0-9 | 站点表单修正（单方言折叠、改地址保存时确认、hint 重复绑定修正） | pools/index.vue | 方言一项时不占一步；改地址不再靠复选框 |
| P0-10 | 依赖瘦身：移除五个零引用死依赖（moment/core-js/codemirror/vue-codemirror/vue-count-to）+ 清 shims 声明 | package.json、shims-vendor.d.ts | `pnpm test:ci` 全绿；安装体积下降 |

### P1 结构化（一周级）

| # | 事项 | 涉及文件 | 验收 |
| --- | --- | --- | --- |
| P1-1 | 上号独立页 + 分步（模板卡片/贴密钥/高级折叠） | 新 views/nasub/portal/upload/、菜单种子迁移 | 供应商两步完成上号，无站点/模板联动认知负担 |
| P1-2 | 我的渠道分组视图（默认）+ 列表精简 | ChannelsGrouped.vue、后端 group_by | 批次聚合行含 Key 数/状态汇总/该批消耗 |
| P1-3 | ChannelsPanel 拆分瘦身 | components/nasub/ | 主文件 <400 行，三视图组件独立 |
| P1-4 | nasub_daily_usage 表 + 消费快照页 | worker/pusher.go、新迁移、新页面 | 日消耗曲线与结账口径一致（同水位源） |
| P1-5 | 上号成功跳转批次高亮 | upload 页 + channels 页 | 提交后自动定位新批次 |
| P1-6 | 共享 StatusTag 组件（状态映射表固化） | 新 components/nasub/StatusTag.vue | 渠道/推送/结账/预警四域 tag 同源，无私有色 |
| P1-7 | 模板表单三区块 + 换渠道类型确认 | templates/index.vue | 表单高度稳定；结算参数成组；切类型不再静默清空 |
| P1-8 | 建站后自动测试连接 + "去建模板"引导 | pools/index.vue | 保存→测试结果弹窗→下一步入口 |
| P1-9 | 可选模型搜索/复制/从模板导入 | type-models/index.vue | 50+ 模型可过滤；一键复制/导入清单 |
| P1-10 | hash → history 路由（F-1） | router/index.js、gin no-route fallback、删 auth-redirect、analytics.ts | URL 无 `#` 可直链分享；GA 自动 page_view 恢复 |
| P1-11 | Element Plus 按需引入（F-2） | vite.config.mjs、main.js | check:size 首屏预算下降；e2e 三项目回归绿 |

### P2 运营闭环（按需排期）

| # | 事项 | 说明 |
| --- | --- | --- |
| P2-1 | ptl_ 令牌自助页 | 3 接口 + 1 页，表已存在 |
| P2-2 | 公告系统 | 表 + 管理发布 + 工作台铃铛 |
| P2-3 | 模板缺口/供给引导 | admin 侧缺口看板 + 供应商侧引导卡片 |
| P2-4 | 登录安全验证页 | Turnstile 级别人机验证（现仅 proof 密码） |
| P2-5 | 三步接入向导 | 站点/模板空态 + 控制台引导卡（建站→建模板→上号），完成一步 toast 带下一步 |
| P2-6 | main.js / router/index.js 迁 TS（F-5） | 渐进 TS 化，动态路由类型收益最大 |

## 7. 明确不做的（对标后仍保留的 nasub 设计）

1. **供应商自填 base_url / 代理 / 按模型覆盖**——TokenRIO 开放这些，
   nasub 的模板即下发物 + base_url 一律忽略是 SSRF 防线，不动。
2. **渠道编辑/删除/按模型覆盖**——nasub"上错就停用"的领域规则
   （`1796700000000`）不动，TokenRIO 的完整编辑表单不引入。
3. **双口径消费展示**——TokenRIO"额度/约合美元"双轨容易引发对账争议，
   nasub 保持单一水位口径，快照页只做切片不做第二套数。
4. **Access Token 全权限**——TokenRIO 令牌≈网页权限（事后裁剪四项），
   nasub 的 ptl_ 继续只开程序 API 域。
5. **Turnstile 风控体系**——nasub 用 proof 密码已覆盖敏感面；人机验证
   待登录暴露面真实出现再上（P2-4 预留）。
6. **框架迁移（Vue→React）**——TokenRIO 用 React 只是它的历史选择；
   nasub 的 Vue 3.5 + EP 2.14 + 现有工程化体系（e2e/契约/i18n/首屏四重
   门禁）不输对方，迁移零净收益且推翻 §4 一致性规范。

## 8. 涉及文件总表

前端框架层（F 系列）：
`router/index.js`（history 模式）、`vite.config.mjs`（unplugin 按需）、
`main.js`（全量引入收敛）、`utils/analytics.ts`（page_view 恢复）、
`package.json` + `shims-vendor.d.ts`（五个死依赖移除）、
`views/login/auth-redirect`（hash 遗留删除）。

前端业务层（go-admin-ui/src）：
`components/nasub/ChannelsPanel.vue`（拆分）、`components/nasub/ProviderFields.vue`、
`components/nasub/ChannelTestDialog.vue`（保留）、新 `components/nasub/StatusTag.vue`
（状态映射共享）、新 `composables/useProof.ts` + `components/nasub/ProofDialog.vue`
（四处 proof 复制归一）、新 `views/nasub/portal/upload/`、
新 `views/nasub/portal/dashboard` 区块（或增强 `views/dashboard/index.vue`）、
新 `components/nasub/ChannelsGrouped.vue`、
`views/nasub/templates/index.vue`（术语/分区/快捷值）、
`views/nasub/pools/index.vue`（方言折叠/确认/hint）、
`views/nasub/type-models/index.vue`（搜索/复制/导入）、
`api/nasub/index.ts`（新增 type-models/upload 分组接口类型）、
`lang/{zh-CN,en-US}/nasub.ts`（新增文案，两侧同步，过 `parity.spec.ts`）。

后端（go-admin/app/nasub）：
`service/channels/create.go`（label 自动生成、CleanKey 去重）、
`service/channels/service.go`（列表 group_by 聚合分支）、
`middleware/proof.go`（TTL 配置化，默认 300 秒）、
`worker/pusher.go`（日用量切片）、gin no-route fallback（history 路由
配套，index.html 回退）、新迁移（daily_usage 表、菜单种子
/portal/upload 与 /portal/dashboard）、`router/channels.go`（如需
分组参数透传）。

测试：`service/type_models_test.go` 同级补 `create_label_test.go`
（自动 label、同批共享、去重）；proof TTL 会话化补中间件用例；
`router_test.go` 补新路由用例；
前端 `tests/unit/lang/parity.spec.ts` 自动覆盖新文案。

## 9. 一句话验收

供应商从登录到完成第一次上号：**打开控制台看到"上传密钥"大入口 →
两步提交（选卡片、贴密钥）→ 自动跳到批次视图看到推送进度**；
全程不需要理解"站点、模板、密钥模式"三个词。

管理员从零接入一个新类型：**建站点（保存即测）→ 建模板（分区表单、
填折扣见应付）→ 上号，全程只在开始输一次密码**，每步完成都有
下一步入口。

工程线：**URL 无 `#` 可直链分享、五个死依赖清零、首屏预算只降不升**，
`test:ci` 四重门禁全绿——这就是本次重构的完成线。
