# nasub 同步 Runbook：指标 → 动作

> 指标端点是框架自带的 `/metrics`。调速的依据是数据，不是感觉——先看指标，再动参数，动完写回 ADR-001 的复核记录。

## 一、调速仪表（看板的四条健康线）

| 指标 | 含义 | 正常态 |
|---|---|---|
| `nasub_upstream_calls_total{pool,outcome}` | 每池上游读调用（allowed/limited） | limited ≈ 0 |
| `nasub_upstream_rate_limited_total{pool}` | 上游 429 计数 | ≈ 0，持续增长即越界 |
| `nasub_refresh_age_seconds{pool}` | 缓存新鲜度（距最近一次确认新鲜） | 活跃池 ≤ 2×channelevery；静默池 ≤ 30min |
| `nasub_budget_remaining{pool}` | 当前 180s 窗口预算余量 | > 0（贴 0 = 预算打满） |
| `nasub_request_log_lag_seconds{pool}` | 请求日志落后 | ≤ 2×requestlogevery + 积压追赶期 |
| `nasub_refresh_changed_total{pool}` | 实际写入行数（哈希 diff 后） | 活动信号，驱动自适应 |

## 二、症状 → 动作

| 症状 | 诊断 | 动作 |
|---|---|---|
| `rate_limited` 持续增长 | 同步密度超上游 GLOBAL_API_RATE_LIMIT | 先降 `extend.nasub.channelevery`（→60 或更高）；仍越界再考虑 `statecalls` 与上游 GA 同步抬高（StateCalls 实际上限 ≈ 上游 GA−100） |
| `budget_remaining` 长期贴 0 且 429 少 | 预算被对账/日志吃满（正常挤压） | 无需动作；若影响新鲜度，加出口代理 `syncproxies`（每出口独立配额桶） |
| `refresh_age` 超过 30min（自适应上限） | 审计轮询被降级（站点不支持）→ 静默池漏检兜底拉长 | 查该池 audit 降级原因；必要时手工触发 `POST /nasub/channels/resync` |
| worker 日志出现 "lease lost" / "waiting it out" | 写者被顶替或 GC 停顿超租约 | 单次=正常切换；频繁=查容器 OOM/GC/网络抖动；同时确认没有第二个进程共享同一 DB 在跑 worker |
| `request_log_lag` 持续走高 | 导出慢或积压超单轮预算 | 看游标行 unsupported/last_error；必要时降 `requestlogevery` 或接受分钟级延迟（查询口径不受影响） |
| 熔断频繁 open（日志 "circuit breaker open"） | 站点持续故障或大范围 429 | 先修上游；长期频繁→`NASUB_BREAKER=off` 评估是否误伤（业务拒绝不计入，误伤概率低） |
| 结算金额与站点不符 | quota_per_unit 漂移 | 看站点巡检日志与 `nasub_pool.quota_per_unit`；巡检修复后同步重算 |

## 三、参数复查节奏（每季度）

对照上表指标复查，结论追加到 `nasub-sync-architecture.md` 的 ADR-001：

1. `channelevery`（默认 60）：allowed/limited 比例 >10:1 且 429≈0 → 可试 30；出现 limited → 回调。
2. `requestlogevery`（默认 120）：确认无叠加导出负载（429≈0）→ 可维持；预算紧张 → 回到 300。
3. `statecalls`（默认 240）：对账全量圈耗时长 → 评估加大（须同步抬高上游 GA）。
4. 自适应上限（代码常量 idleMax=30min）：静默池新鲜度需求变化时调整。
5. **ADR-001 触发器状态检查**：第 4 个同步域是否排期？是否发生护栏复制？团队是否多人并行？任一是 → 启动 Driver 建设。
