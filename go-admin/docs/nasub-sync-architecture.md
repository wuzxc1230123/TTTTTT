# nasub 同步子系统架构（护栏契约 + ADR-001）

> 维护提示：改同步代码前先读本文；改护栏语义后必须更新本文。
> 配套：`nasub-sync-runbook.md`（指标→动作）、`service/syncinfra/contractkit.go`（契约的强制执行半边）。

## 一、五层模型

所有同步业务（渠道快照、请求日志、站点巡检，以及未来的价格/结算对账）共享同一分层，边界如下：

```
L5 数据同步协议   渠道=内容哈希 diff(state_hash)；日志=时间窗游标(settle/overlap/debt)；
                 站点=单值探针(值变化才写)         ← 永远留在各域包内，禁止上收
L4 编排骨架       节奏、自适应回退、互斥、singleflight、降级旗标、指标   ← ADR-001：缓建 Driver
L3 任务调度       定时/重试/去重/事件触发            ← Asynq（已接入，可选依赖）
L2 限流熔断       每池 GCRA 预算(240/180s)、429 冷却、多出口代理、熔断   ← redis_rate + sentinel（已接入）
L1 单写者选举     advisory lock(GET_LOCK/pg) + fencing 租约(nasub_worker_lease) ← 已建成
```

**边界宣言（一句话版）：协议永远在域内，护栏永远在 syncinfra/worker 公共层。**

## 二、护栏契约（任何同步域必须具备的四件套）

| # | 契约 | 内容 | 现有落点 |
|---|---|---|---|
| 1 | 预算守恒 | 读调用统一走 `Egress.TakeWait(ctx, Budget, pool, …)`：多出口分桶 + 平滑令牌 + 429 冷却一并生效；禁止手写 `budget.Allow`(唯一例外是写路径的预算闸 `pusher.takeWrite`:写走直连,固定记在 0 号槽) | `worker/pusher.go takeReadWait`、`worker/site.go siteRound`、`worker/board.go newBoardRunner` |
| 2 | fence 拒写 | 所有改状态写之前原子续约 `LeaseGuard.Fence(ctx)`；失败即放弃——被顶替的写者不得落库 | `pusher.applyRows`、`requestlog/store.go commit`、`site.go` 单位写 |
| 3 | 幂等重放 | 相同内容重放零写入：渠道=state_hash、日志=主键 (pool_id,created_at,log_id)+游标、站点=值比较 | `channels.CacheStates`、`requestlog` |
| 4 | 静默回退界 | 静默时间隔从基准指数拉伸到上限，有变更回到基准；429 与变更计数驱动 | `pusher.refreshOne/stretchIdle` |
| + | 429 统一处理 | `noteUpstreamLimit(budget, pool, slot, err)`：精确 Retry-After 冷却 + 计数 | `worker/pusher.go` |

**强制执行**：`syncinfra.AuditContract(SyncContract{…})` 在各域测试里运行四条契约（预算守恒/fence 拒写/幂等重放/静默回退界），违例即测试失败。参考接线见 `syncinfra/contractkit_test.go`。新同步域合入前必须带契约审计测试。

## 三、三个域的接线现状

| 域 | L5 协议 | L4 编排（SyncDriver） | 护栏完成度 |
|---|---|---|---|
| 渠道 (`worker/pusher.go`) | state_hash 事务内 diff + 批量 CASE + Redis 游标 | **已接入**（自适应节奏/单飞/四旗标收编） | 全（契约 1–4 + 降级旗标 + singleflight） |
| 日志 (`service/requestlog`) | 窗口协议 + MySQL 游标 + 幂等键 | 暂不接入（协议的一部分，随第 4 域评估） | 全（契约 1–3；节奏固定、无自适应——按需补） |
| 站点 (`worker/site.go`) | 单值探针 + fence 门禁写 | **已接入**（清扫轮经 driver.Do） | 全（契约 1–3；节奏固定不拉伸） |

## 四、留缝纪律（长期维护的四条规则）

组件（L4 Driver）缓建期间，靠纪律保证未来抽取是"机械搬运"而不是"考古重构"：

1. **重复保持同形**：域间允许复制护栏样板，但函数名、调用序、错误路径必须一致（都以 `takeRead`/`noteUpstreamLimit`/`Fence` 为锚点）。同形重复的合并是 diff，异形重复的合并是事故。
2. **接缝收敛在域边界**：护栏调用经每域唯一入口，禁止域内散点直调 `budget.Allow`(写路径的 `pusher.takeWrite` 是唯一例外)。
3. **语义变更只落 syncinfra**：节奏/预算/fence 语义的修改写进公共函数，域内只留调用。
4. **每个护栏带关闭开关**：`NASUB_BREAKER=off`、间隔全部配置化——护栏自己的逃生门是它被保留的前提。

## 五、ADR-001：同步编排组件（L4 Driver）

- **状态**：~~缓建~~ → **已执行（2026-12-06，负责人决策提前触发）**。组件以最小形态落地为 `worker/driver.go` 的 `SyncDriver`。
- **背景**：三个同步域的编排样板（tick/timer、预算入口、旗标、互斥）存在三份完成度不同的实现，曾产生漂移（站点域绕过 egress 分桶、无 429 计数，2026-12 已点修复）。
- **原决定（缓建）与理由**：五项必要性检验当时全不通过——痛点可点修复、第 4 同步域未排期、护栏语义待浸泡、刚落语义重构不宜叠结构重构、单维护者下复制成本低。
- **执行决定**：负责人权衡后决策提前建设。**落地范围（刻意最小）**：
  - `SyncDriver`（worker/driver.go）：每池自适应节奏 `Rhythm`、单飞合并（`Do`）、能力降级旗标、（调用方传入的）每池互斥——**性能无关紧要已论证（编排开销与 I/O 预算差 6 个数量级）**；
  - 渠道域接入：refreshOne 的锁/单飞/自适应、四个降级旗标 map 全部收编；
  - 站点域接入：清扫轮经 `driver.Do`；
  - **日志域暂不接入**：窗口协议 + 每站 goroutine 组是域协议的一部分，等第 4 个域出现时随该需求评估。
- **保持不变的硬边界**：进程内（永远不做 RPC/调度服务）、不懂任何业务协议、锁所有权不 fork（driver.Do 接收调用方的每池锁，与 TryLock 路径同一把）。
- **若当初触发器全部未命中时的遗留风险**：Driver 级回归会同时影响渠道+站点的节奏——由 driver_test.go（单飞合并/锁持有/旗标隔离）与各域行为等价测试兜底。
- **复核节奏**：每季度对 Runbook 指标复查参数；日志域接入与否随第 4 个域一并评估，结论追加到本 ADR。
