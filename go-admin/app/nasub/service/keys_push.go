package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	plog "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/platform"
	"go-admin/app/nasub/service/secret"
	"go-admin/app/nasub/service/syncinfra"
)

// keys_push.go —— 渠道子表的推送 worker：认领到期行 → 按冻结的分流阈值
// 聚批 → 在站点上建渠道 → 按结果推进状态机。最终一致的真源是子表状态机
// 本身：kick（Asynq）丢了、Redis 宕了、进程重启了，都只是触发变慢——
// sweep 定期把有到期行的 (站点, 规则) 分组补一遍，欠的账不会丢。
//
// 歧义结果（超时/5xx/断连）不当作失败：先按推送名找回（随机段唯一），
// 找到即成功；真没建成才退回 pending 走指数退避。站点明确拒绝（业务拒绝
// 或 4xx）不重试——同一把密钥对同一站点再试一万次也是这个答复。

const (
	// SweepEvery 是对账 sweep 的节拍（worker.go 的 ticker 与这里一致）。
	SweepEvery = 30 * time.Second
	// claimLimit 一次认领的行数上限：单组到期行再多也分拍推，避免一个
	// 慢站点把整轮 sweep 拖住。
	claimLimit = 200
	// sweepGroupsMax 一轮 sweep 最多处理的分组数：余下的留给下一拍
	// （Asynq kick 的组不受此限——它们本来就是单组点名）。
	sweepGroupsMax = 20
	// pushParallel 组间并发的上限：多站点并行建渠道，站点内串行。
	pushParallel = 4
)

// KeyPush 渠道子表的推送执行器；Sweep 由 worker 的 ticker 驱动，
// ProcessGroup 由 sweep 与 Asynq 的 kick 共用。租约（多实例单写者）在
// Start 里挂上——nil（测试）= 不设防。
type KeyPush struct {
	service.Service
	// nowf 让测试把时钟拨快拨慢（nil = 真实时间）。
	nowf  func() int64
	lease *syncinfra.Lease
}

// Start runs rounds on the ticker; the first round answers immediately so a
// restart picks up whatever the queue missed. In its own goroutine. 每轮：
// 推送 sweep + 生命周期对账；每 StateEveryTicks 轮加一次状态回读。全部
// 只在租约持有轮执行——多实例部署一台在跑，其余静默待命（租约独占一
// 行，不与日志同步互相挤占）。
func (e *KeyPush) Start() {
	e.StartContext(context.Background())
}

// StartContext drives worker rounds until the host is shutting down.
func (e *KeyPush) StartContext(ctx context.Context) {
	host, _ := os.Hostname()
	e.lease = syncinfra.NewLease(e.Orm, fmt.Sprintf("%s:%d:%d:push", host, os.Getpid(), time.Now().UnixNano()), syncinfra.LeaseSlotPush)
	ticker := time.NewTicker(SweepEvery)
	defer ticker.Stop()
	tick := 0
	e.round(ctx, tick)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick++
			e.round(ctx, tick)
		}
	}
}

// round runs only while holding the two-minute fleet lease.
func (e *KeyPush) round(ctx context.Context, tick int) {
	// 轮级兜底：后台 goroutine 里的 panic 没人接就是整个进程退出——记下
	// 来，下一轮照常跑。
	defer func() {
		if r := recover(); r != nil {
			e.errorf("nasub key push round panic: %v", r)
		}
	}()
	now := e.now()
	if e.lease != nil && !e.lease.Acquire(now) {
		return
	}
	if e.lease != nil {
		var stop context.CancelFunc
		ctx, stop = e.lease.KeepAlive(ctx)
		defer stop()
	}
	e.Sweep(ctx)
	if e.lease != nil && !e.lease.Renew(e.now()) {
		return
	}
	e.ReconcileUpdates(ctx)
	if e.lease != nil && !e.lease.Renew(e.now()) {
		return
	}
	e.ReconcileStates(ctx)
	// 预警恢复扫描：推送 sweep 分频轮（AnomalyEveryTicks ≈ 5 分钟）——超时
	// 类候选落台账 + 开放行复评销警，见 key_anomaly.go
	if tick%AnomalyEveryTicks == 0 {
		e.SweepAnomalies(ctx)
	}
}

// errorf 日志兜底：worker 裸构造的实例可能没接 Log（不走 MakeService）——
// 兜回包级 logger，别让「记日志」自己成为新的崩溃点。
func (e *KeyPush) errorf(template string, args ...interface{}) {
	if e.Log != nil {
		e.Log.Errorf(template, args...)
		return
	}
	plog.Errorf(template, args...)
}

// Sweep 处理一轮：有到期行（待推、租约超时）的分组逐组认领推送。返回本
// 轮处理的分组数——worker 日志与测试都拿它当节拍的心跳。
func (e *KeyPush) Sweep(ctx context.Context) int {
	now := e.now()
	var groups []struct {
		SiteId int
		RuleId int
	}
	// abandoned = false：撤下的行（Offline 转 removed + 废弃标）不再入选
	// ——两个条件各带一份，防认领与撤下的事务赛跑
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Select("site_id, rule_id").
		Where("state = ? AND abandoned = false AND next_attempt_at <= ?", models.SupplyKeyChannelPending, now).
		Or("state = ? AND abandoned = false AND next_attempt_at < ?", models.SupplyKeyChannelPushing, now).
		Group("site_id, rule_id").Order("MIN(next_attempt_at) ASC, site_id ASC, rule_id ASC").
		Limit(sweepGroupsMax).Scan(&groups).Error; err != nil {
		e.errorf("nasub key push sweep: %s", err)
		return 0
	}
	n := 0
	if len(groups) > 0 {
		// 组间并行（有界）：多站点并行建渠道，站点内串行；守门（限流+熔
		// 断）在站点粒度上拦——跳闸的站点本轮让路
		sem := make(chan struct{}, pushParallel)
		var wg sync.WaitGroup
		for _, g := range groups {
			wg.Add(1)
			sem <- struct{}{}
			go func(siteId, ruleId int) {
				defer wg.Done()
				defer func() { <-sem }()
				e.ProcessGroup(ctx, siteId, ruleId)
			}(g.SiteId, g.RuleId)
			n++
		}
		wg.Wait()
	}
	return n
}

// ProcessGroup 认领并推送一个 (站点, 规则) 分组的到期行：先收回超时租约，
// 再按分流阈值切块建渠道。单组失败不影响 sweep 的其他组（错误只进行上的
// last_error 与日志）。
func (e *KeyPush) ProcessGroup(ctx context.Context, siteId, ruleId int) {
	now := e.now()
	// 租约回收：pushing 且租约已过的行（进程崩溃/网络挂死）收回重排。
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("site_id = ? AND rule_id = ? AND state = ? AND next_attempt_at < ?",
			siteId, ruleId, models.SupplyKeyChannelPushing, now).
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelPending, "next_attempt_at": now, "push_lease_token": ""}).Error; err != nil {
		e.errorf("nasub key push reclaim site=%d rule=%d: %s", siteId, ruleId, err)
		return
	}
	// 认领：候选行查出来，CAS 置 pushing 并盖上租约——WHERE 复查 state，
	// sweep 与 kick 同组赛跑时第二次到达者落空，不会双推。真正归我们的
	// 行以复查（state=pushing 且租约是我们这一拍）为准。
	owned, claimToken, err := e.claimPushRows(ctx, siteId, ruleId, now)
	if err != nil {
		e.errorf("nasub key push claim site=%d rule=%d: %s", siteId, ruleId, err)
		return
	}
	if len(owned) == 0 {
		return
	}
	// 撤下先行：认领与撤下赛跑，认领之后才挂上 want_delete 的行不再建渠道
	// ——就地收口（行保留供日志归属）；建成行的撤下走对账轮的 DeleteChannel
	var live []models.SupplyKeyChannel
	for i := range owned {
		if owned[i].WantDelete && owned[i].PushBatchName == "" {
			e.withdrawn(owned[i:i+1], "密钥已撤下", claimToken)
			continue
		}
		live = append(live, owned[i])
	}
	owned = live
	if len(owned) == 0 {
		return
	}

	// 站点不存在 = 行永久没有可推的目标：收口（removed+abandoned，日志归
	// 属保留）——与生命周期侧同场景对齐（reconcileSite 的站点消失分支）；
	// 旧口径是无限 pause，行每轮被认领再让路，永远空转且 last_error 停在
	// 「站点不存在」污染排查视图。站点停用仍是 pause（配置态，重新启用
	// sweep 自动续上）。
	var site models.Site
	if err := e.Orm.WithContext(ctx).First(&site, "id = ?", siteId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			e.withdrawn(owned, "站点不存在或已删除", claimToken)
			return
		}
		e.errorf("nasub key push site=%d: %s", siteId, err)
		return
	}
	if !site.Enabled {
		e.pause(owned, "站点已停用", claimToken)
		return
	}
	box, err := requireMasterBox()
	if err != nil {
		e.pause(owned, "主密钥未配置", claimToken)
		return
	}
	// 守门：限流最小间隔内不敲站点（本轮让路下轮再来），熔断跳闸同样让路
	if !AllowSite(siteId, time.Unix(now, 0)) {
		e.pause(owned, "站点限流窗口内，稍后重试", claimToken)
		return
	}
	client, err := SiteClient(e.Orm, box, site)
	if err != nil {
		ReportSite(siteId, false, time.Unix(now, 0))
		e.pause(owned, MaskClientErr(err), claimToken)
		return
	}
	if err := client.SetProxy(site.Proxy); err != nil {
		ReportSite(siteId, false, time.Unix(now, 0))
		e.pause(owned, MaskClientErr(err), claimToken)
		return
	}

	// 密钥解封：主表行一起取，标签作 tag、密文现场解——明文只活在本次推送。
	keyIds := make([]int, 0, len(owned))
	for i := range owned {
		keyIds = append(keyIds, owned[i].SupplyKeyId)
	}
	var keyRows []models.SupplyKey
	if err := e.Orm.WithContext(ctx).Where("id IN ?", keyIds).Find(&keyRows).Error; err != nil {
		e.errorf("nasub key push keys site=%d rule=%d: %s", siteId, ruleId, err)
		return
	}
	keyById := make(map[int]models.SupplyKey, len(keyRows))
	for i := range keyRows {
		keyById[keyRows[i].Id] = keyRows[i]
	}

	// 按钥数攒批（每个推送规则独立计数）：一把密钥命中该规则记 1，跨提交
	// 凑满冻结阈值的一整块才冲——pushChunk 建一条 multi_to_single 渠道装
	// 下块内全部钥。块配置整包沿用块首行（模型/速率/分组/优先级/权重/地
	// 区/地址，与渠道名同源）。不足阈值的尾块攒着等：不推、不罚（攒批是
	// 设计不是错误），下一次有钥匙到达（Redis 计数到阈值 kick，或 sweep
	// 轮到）凑满即冲。重建/补推的行由生命周期路径落 split=1——恢复不是
	// 攒批，启用一把钥不能等一个可能永不到来的伙伴凑数。
	// Recover existing batches separately; they must never absorb fresh rows.
	byBatch := map[string][]models.SupplyKeyChannel{}
	var fresh []models.SupplyKeyChannel
	for _, row := range owned {
		if row.PushBatchName == "" {
			fresh = append(fresh, row)
		} else {
			byBatch[row.PushBatchName] = append(byBatch[row.PushBatchName], row)
		}
	}
	for _, chunk := range byBatch {
		e.pushChunk(ctx, client, site.Id, chunk, keyById, box, claimToken)
	}
	owned = fresh
	start := 0
	for start < len(owned) {
		size := max(1, owned[start].Split)
		if start+size > len(owned) {
			break // 尾块不足阈值：攒着等
		}
		e.pushChunk(ctx, client, site.Id, owned[start:start+size], keyById, box, claimToken)
		start += size
	}
	if start < len(owned) {
		e.holdBack(owned[start:], claimToken)
	}
}

// channelSettingJson 是渠道 setting 的冻结形态：tpm/rpm 恒带（0 = 不限，
// 站点侧照 0 处理），proxy 仅在提交带了代理时出现（omitempty）。
type channelSettingJson struct {
	Tpm   int    `json:"tpm"`
	Rpm   int    `json:"rpm"`
	Proxy string `json:"proxy,omitempty"`
}

// marshalChannelSetting 出渠道 setting JSON：proxy 空时输出与历史
// {"tpm":N,"rpm":M} 逐字节一致。
func marshalChannelSetting(tpm, rpm int, proxy string) string {
	raw, _ := json.Marshal(channelSettingJson{Tpm: tpm, Rpm: rpm, Proxy: proxy})
	return string(raw)
}

// pushChunk 推一个块：一把（single）或 N 把（multi_to_single + random），
// 结果推进块内全部行。解密失败的行单独记终态、退出本块——建渠道与后续
// 收口都只带解密成功的行（valid），坏行不许被整块的 created 掩盖。渠道分
// 类取块首冻结行（一个块内的行同规则同分类），平台原生的类型翻译在
// adapter 的建渠道入口做。
func (e *KeyPush) pushChunk(ctx context.Context, client platform.SiteAPI, siteId int,
	chunk []models.SupplyKeyChannel, keyById map[int]models.SupplyKey, box *secret.Key, claimToken string) {
	if err := e.renewPushClaim(ctx, chunk, claimToken); err != nil {
		e.errorf("nasub key push renew claim: %s", err)
		return
	}
	if err := e.freezePushBatch(ctx, chunk, claimToken); err != nil {
		e.errorf("nasub key push freeze batch: %s", err)
		return
	}
	// Recover before withdrawal/decryption: the channel may already contain
	// these keys even if our last acknowledgement never reached the database.
	if id, found, err := client.FindChannelByName(ctx, chunk[0].PushBatchName); err != nil {
		e.retryChunk(chunk, MaskClientErr(err), claimToken)
		return
	} else if found {
		e.created(chunk, id, claimToken)
		return
	}
	keys := make([]string, 0, len(chunk))
	valid := make([]models.SupplyKeyChannel, 0, len(chunk))
	label := ""
	status := models.SiteChannelStatusEnabled
	for i := range chunk {
		if chunk[i].WantDelete {
			e.withdrawn(chunk[i:i+1], "密钥已撤下，远端未找到渠道", claimToken)
			continue
		}
		kr, ok := keyById[chunk[i].SupplyKeyId]
		if !ok {
			e.failChunk(chunk[i:i+1], "密钥主表行缺失", claimToken)
			continue
		}
		plain, err := box.Open("supply_key", kr.KeySealed)
		if err != nil {
			e.failChunk(chunk[i:i+1], "密钥解密失败，主密钥可能已更换", claimToken)
			continue
		}
		keys = append(keys, string(plain))
		valid = append(valid, chunk[i])
		// 块首有效行的标签：跨提交聚批时渠道名与标签同源于块首
		if label == "" {
			label = kr.Label
		}
		// 主表已停用的密钥：渠道按停用建——停用发生在推送前时，SetStatus
		// 的脏标记只打建成行，这里不尊重它，pending 行就会建成启用渠道
		if kr.Status == models.SupplyKeyStatusOff {
			status = models.SiteChannelStatusDisabled
		}
	}
	if len(keys) == 0 {
		return // 整块解密失败，行上已落原因
	}
	var modelNames []string
	if err := json.Unmarshal([]byte(chunk[0].Models), &modelNames); err != nil || len(modelNames) == 0 {
		e.failChunk(valid, "冻结的模型名单损坏", claimToken)
		return
	}
	// Setting 是渠道的速率保护与出口代理（new-api 渠道级 setting）：tpm/rpm
	// 恒带（0 = 不限），proxy 仅在提交带了代理时出现——站点侧对 proxy 键
	// 严格校验，空串不上送。
	creq := newapi.CreateRequest{
		Mode: "single",
		Channel: newapi.ChannelInput{
			ChannelType: chunk[0].ChannelType, Key: keys[0],
			Setting: marshalChannelSetting(chunk[0].Tpm, chunk[0].Rpm, chunk[0].Proxy),
			Other:   chunk[0].VertexRegion,
			Name:    chunk[0].ChannelName, BaseURL: chunk[0].BaseURL,
			Models: strings.Join(modelNames, ","), Group: chunk[0].GroupName,
			Status: status, Remark: chunk[0].Remark, Extra: newapi.Extra{Tag: label},
		},
	}
	if priority := chunk[0].Priority; priority != nil {
		creq.Channel.Priority = int64(*priority)
	}
	// 权重同法冻结下发：旧记录（列出现前落库）没有冻结值就不带，走站点默认
	if weight := chunk[0].Weight; weight != nil {
		creq.Channel.Weight = *weight
	}
	if len(keys) > 1 {
		creq.Mode = "multi_to_single"
		creq.MultiKeyMode = "random"
		creq.Channel.Key = strings.Join(keys, "\n")
	}
	// A timeout or local acknowledgement failure can leave a channel created
	// remotely while its DB rows remain pushing. Check the deterministic name
	// before every create; if lookup is ambiguous, retry rather than duplicate.
	ids, err := client.CreateChannel(ctx, creq)
	ReportSiteError(siteId, err, time.Unix(e.now(), 0))
	switch {
	case err != nil:
		if newapi.IsConfirmedRejection(err) {
			e.failChunk(valid, MaskClientErr(err), claimToken)
			return
		}
		// 歧义：按名找回——找到即成功，否则退回重试。
		if id, found, lerr := client.FindChannelByName(ctx, chunk[0].ChannelName); lerr == nil && found {
			e.created(valid, id, claimToken)
			return
		}
		e.retryChunk(valid, MaskClientErr(err), claimToken)
		e.fileAmbiguousAnomaly(ctx, valid, MaskClientErr(err))
	case len(ids) > 0:
		e.created(valid, ids[0], claimToken)
	default:
		// 受理了但没回 id、按名找回也没找到：当作歧义退回重试（真没建成
		// 的，重试会再建一次——按名兜底在多数部署上已把这条压住）。
		e.retryChunk(valid, "站点未回渠道 id", claimToken)
		e.fileAmbiguousAnomaly(ctx, valid, "站点未回渠道 id")
	}
}

// fileAmbiguousAnomaly 歧义重试超阈值的台账（best effort）：行还在退避重
// 试、按名一直找不回——可能已在站点建成（重试会建重复渠道），也可能真
// 没建成。只看冻结名行（无批次名行到封顶即终态失败，不存在无限重试），
// attempts 到 AnomalyAmbiguousAfter 起落 push_ambiguous、每轮复现涨次数
// （指纹去重）；行最终收口由复评销警自动平息。
func (e *KeyPush) fileAmbiguousAnomaly(ctx context.Context, rows []models.SupplyKeyChannel, reason string) {
	for i := range rows {
		if rows[i].PushBatchName == "" || rows[i].Attempts+1 < AnomalyAmbiguousAfter {
			continue
		}
		if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalyPushAmbiguous,
			anomalySnapshot{Row: rows[i]},
			map[string]interface{}{"attempts": rows[i].Attempts + 1, "reason": reason}); err != nil {
			e.errorf("nasub key push ambiguous anomaly row=%d: %s", rows[i].Id, err)
		}
	}
}

// created 块成功：落站点渠道 id，并把块内各行的推送名统一成块首行的那个
// ——站点上真实存在的名字只有一个（聚批的 N 行共享一个渠道），建渠道前
// 的预分配名只是占位，不归一的话名字列会谎报站点事实。updates 不含
// want_delete：撤下先于推送落库的行建成即带着待撤标记，由对账轮删除。
func (e *KeyPush) created(chunk []models.SupplyKeyChannel, id int, claimToken string) {
	now := e.now()
	e.applyChunk(chunk, map[string]interface{}{
		"state": models.SupplyKeyChannelCreated, "newapi_channel_id": id,
		"channel_name": chunk[0].ChannelName, "last_error": "", "push_lease_token": "",
		"state_read_status": models.StateReadHealthy, "state_read_changed_at": now,
		"state_snapshot_changed_at": now, "state_read_error_since": 0,
	}, "created", claimToken)
	if len(chunk) > 0 {
		siteId := chunk[0].SiteId
		if err := e.Orm.Model(&models.Site{}).Where("id = ?", siteId).
			Updates(map[string]interface{}{"state_read_next_at": 0, "state_scan_page": 0,
				"state_scan_token": "", "state_scan_started_at": 0}).Error; err != nil {
			e.errorf("nasub key state reset after create site=%d: %s", siteId, err)
		}
		if err := e.Orm.Model(&models.KeyLogCursor{}).Where("site_id = ?", siteId).
			Updates(map[string]interface{}{"stop_after": 0, "stopped_at": 0}).Error; err != nil {
			e.errorf("nasub key log resume after create site=%d: %s", siteId, err)
		}
	}
}

// failChunk 块终态失败：确认被拒或不可恢复——不重试。块内已挂待撤标记的
// 行（撤下与推送赛跑）就地转 removed，不留挂着 want_delete 的死行。
func (e *KeyPush) failChunk(chunk []models.SupplyKeyChannel, reason, claimToken string) {
	var rest, gone []models.SupplyKeyChannel
	for i := range chunk {
		if chunk[i].WantDelete {
			gone = append(gone, chunk[i])
			continue
		}
		rest = append(rest, chunk[i])
	}
	if len(rest) > 0 {
		e.applyChunk(rest, map[string]interface{}{
			"state": models.SupplyKeyChannelFailed, "last_error": clipErr(reason), "push_lease_token": "", "push_batch_name": "",
		}, "failed", claimToken)
	}
	if len(gone) > 0 {
		e.withdrawn(gone, reason, claimToken)
	}
}

// withdrawn 撤下先行收口：want_delete 已落库而渠道终归没建成（认领与撤下
// 赛跑输了、或在途推送失败/被拒）——就地转 removed 不再建渠道；站点无须
// 动作（没有建成物），行与日志保留。
func (e *KeyPush) withdrawn(rows []models.SupplyKeyChannel, reason, claimToken string) {
	e.applyChunk(rows, map[string]interface{}{
		"state": models.SupplyKeyChannelRemoved, "abandoned": true,
		"want_delete": false, "last_error": clipErr(reason), "push_lease_token": "",
	}, "withdrawn", claimToken)
}

// retryChunk uses capped backoff; persisted unknown creates remain recoverable.
func (e *KeyPush) retryChunk(rows []models.SupplyKeyChannel, reason, claimToken string) {
	for i := range rows {
		row := rows[i]
		attempts := row.Attempts + 1
		if attempts >= models.SupplyKeyChannelAttemptMax && row.PushBatchName == "" {
			e.failChunk(rows[i:i+1], reason+"（重试已耗尽）", claimToken)
			continue
		}
		attempts = min(attempts, models.SupplyKeyChannelAttemptMax)
		backoff := models.SupplyKeyChannelBackoffMin << (attempts - 1)
		if backoff > models.SupplyKeyChannelBackoffMax {
			backoff = models.SupplyKeyChannelBackoffMax
		}
		e.applyChunk(rows[i:i+1], map[string]interface{}{
			"state": models.SupplyKeyChannelPending, "attempts": attempts,
			"next_attempt_at": e.now() + int64(backoff), "last_error": clipErr(reason), "push_lease_token": "",
		}, "retry", claimToken)
	}
}

// pause 配置类顺延：站点停用/主密钥缺失不是行的错——租约时长后原样回
// pending，不计失败次数。
func (e *KeyPush) pause(rows []models.SupplyKeyChannel, reason, claimToken string) {
	for i := range rows {
		e.applyChunk(rows[i:i+1], map[string]interface{}{
			"state":           models.SupplyKeyChannelPending,
			"next_attempt_at": e.now() + models.SupplyKeyChannelLeaseSec,
			"last_error":      clipErr(reason), "push_lease_token": "",
		}, "paused", claimToken)
	}
}

// holdBack 让凑不满阈值的尾块回 pending 攒批等待：不推不罚——攒批是设计
// 不是错误，不动 last_error（那列只装失败原因）。next_attempt_at 归 now，
// 下一次 kick/sweep 立刻重判；等待行每轮被重认领再让路的代价是两次小
// UPDATE，换冲刷零延迟。
func (e *KeyPush) holdBack(rows []models.SupplyKeyChannel, claimToken string) {
	e.applyChunk(rows, map[string]interface{}{
		"state":           models.SupplyKeyChannelPending,
		"next_attempt_at": e.now(), "push_lease_token": "",
	}, "holdback", claimToken)
}

// applyChunk 把一份 updates 落到块内各行，失败记日志（best effort：行已经
// 在 pushing 租约里，落空的那部分等租约回收重排，不会丢）。
func (e *KeyPush) applyChunk(rows []models.SupplyKeyChannel, updates map[string]interface{}, what string, claimToken string) {
	ids := make([]int, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].Id)
	}
	query := e.Orm.Model(&models.SupplyKeyChannel{}).Where("id IN ?", ids)
	if claimToken != "" {
		query = query.Where("state = ? AND push_lease_token = ?", models.SupplyKeyChannelPushing, claimToken)
	}
	res := query.Updates(updates)
	if res.Error != nil {
		e.errorf("nasub key push %s rows=%d: %s", what, len(ids), res.Error)
		return
	}
	if claimToken != "" && res.RowsAffected == 0 {
		e.errorf("nasub key push %s rows=%d: claim lost before local acknowledgement", what, len(ids))
	}
}

func newClaimToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func (e *KeyPush) now() int64 {
	if e.nowf != nil {
		return e.nowf()
	}
	return time.Now().Unix()
}

// MaskClientErr 站点答复里的密钥引文先打码再落 last_error——错误列会进
// 回执与排查视图，不该带着明文密钥。
func MaskClientErr(err error) string {
	return newapi.MaskKeys(err.Error())
}

// clipErr 把失败原因收进行宽（last_error 列 512 字符）。
func clipErr(s string) string {
	r := []rune(s)
	if len(r) > 512 {
		return string(r[:512])
	}
	return s
}

// ---- 生命周期对账：把「建站后的变更」下发站点（状态/换钥/配置/撤下）----
//
// 本地意图（WantStatus/KeysDirty/ConfigDirty/WantDelete 脏标记）先落库再
// 下发，下发失败留在脏标记上退避重试——本地意图永不丢，直到站点应答成功
// 或确认渠道已不存在。

// updateLeaseSec 是生命周期认领的租约（与推送租约分列互不挤占）。
const updateLeaseSec = 120

// ReconcileUpdates 认领带脏标记的建成行，按站点分组逐行下发。同一站点的
// 行串行（一个 client 一份登录会话），站点间并行 pushParallel。
func (e *KeyPush) ReconcileUpdates(ctx context.Context) {
	now := e.now()
	// 租约过期的对账行先收回（崩溃/挂死恢复）
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("state = ? AND update_next_at < ?", models.SupplyKeyChannelCreated, now).
		Updates(map[string]interface{}{"update_next_at": now, "update_lease_token": ""}).Error; err != nil {
		e.errorf("nasub key update reclaim: %s", err)
		return
	}
	var rows []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("state = ? AND newapi_channel_id IS NOT NULL AND abandoned = false AND remote_deleted = false AND "+
			"(status_dirty OR keys_dirty OR config_dirty OR want_delete) AND update_next_at <= ?",
			models.SupplyKeyChannelCreated, now).
		Order("site_id ASC, id ASC").Limit(claimLimit).Find(&rows).Error; err != nil {
		e.errorf("nasub key update claim: %s", err)
		return
	}
	if len(rows) == 0 {
		return
	}
	// Lifecycle writes affect a whole remote channel (for example, deleting
	// its last active key transitions every local sibling row). Claim every
	// sibling together, but wait if any sibling already has a live lease.
	type updateChannelKey struct{ siteId, channelId int }
	groups := make(map[updateChannelKey]struct{})
	for i := range rows {
		if rows[i].NewapiChannelId != nil {
			groups[updateChannelKey{rows[i].SiteId, *rows[i].NewapiChannelId}] = struct{}{}
		}
	}
	var claimRows []models.SupplyKeyChannel
	seenClaim := make(map[int]bool)
	for group := range groups {
		var siblings []models.SupplyKeyChannel
		if err := e.Orm.WithContext(ctx).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false AND remote_deleted = false",
				group.siteId, group.channelId, models.SupplyKeyChannelCreated).
			Order("id ASC").Find(&siblings).Error; err != nil {
			e.errorf("nasub key update sibling claim site=%d channel=%d: %s", group.siteId, group.channelId, err)
			return
		}
		blocked := false
		for i := range siblings {
			if siblings[i].UpdateNextAt > now {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		for i := range siblings {
			if !seenClaim[siblings[i].Id] {
				seenClaim[siblings[i].Id] = true
				claimRows = append(claimRows, siblings[i])
			}
		}
	}
	rows = claimRows
	if len(rows) == 0 {
		return
	}
	claimToken, err := newClaimToken()
	if err != nil {
		e.errorf("nasub key update claim token: %s", err)
		return
	}
	ids := make([]int, 0, len(rows))
	bySite := make(map[int][]models.SupplyKeyChannel)
	for i := range rows {
		ids = append(ids, rows[i].Id)
		bySite[rows[i].SiteId] = append(bySite[rows[i].SiteId], rows[i])
	}
	lease := now + updateLeaseSec
	claim := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("id IN ? AND state = ? AND newapi_channel_id IS NOT NULL AND abandoned = false AND remote_deleted = false AND "+
			"update_next_at <= ?", ids, models.SupplyKeyChannelCreated, now).
		Updates(map[string]interface{}{"update_next_at": lease, "update_lease_token": claimToken})
	if claim.Error != nil {
		e.errorf("nasub key update lease: %s", claim.Error)
		return
	}
	var owned []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("id IN ? AND update_next_at = ? AND update_lease_token = ?", ids, lease, claimToken).
		Find(&owned).Error; err != nil {
		e.errorf("nasub key update recheck: %s", err)
		return
	}
	if len(owned) != len(ids) {
		e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("id IN ? AND update_lease_token = ?", ids, claimToken).
			Updates(map[string]interface{}{"update_next_at": now, "update_lease_token": ""})
		return
	}
	bySite = map[int][]models.SupplyKeyChannel{}
	for i := range owned {
		bySite[owned[i].SiteId] = append(bySite[owned[i].SiteId], owned[i])
	}
	// 密钥行一起取（换钥要解封新钥、状态要查标签）
	keyIds := make([]int, 0, len(owned))
	seen := map[int]bool{}
	for i := range owned {
		if !seen[owned[i].SupplyKeyId] {
			seen[owned[i].SupplyKeyId] = true
			keyIds = append(keyIds, owned[i].SupplyKeyId)
		}
	}
	var keyRows []models.SupplyKey
	if err := e.Orm.WithContext(ctx).Where("id IN ?", keyIds).Find(&keyRows).Error; err != nil {
		e.errorf("nasub key update keys: %s", err)
		return
	}
	keyById := make(map[int]models.SupplyKey, len(keyRows))
	for i := range keyRows {
		keyById[keyRows[i].Id] = keyRows[i]
	}

	sem := make(chan struct{}, pushParallel)
	var wg sync.WaitGroup
	for siteId, siteRows := range bySite {
		wg.Add(1)
		sem <- struct{}{}
		go func(siteId int, siteRows []models.SupplyKeyChannel) {
			defer wg.Done()
			defer func() { <-sem }()
			e.reconcileSite(ctx, siteId, siteRows, keyById, now, claimToken)
		}(siteId, siteRows)
	}
	wg.Wait()
}

// reconcileSite 把一个站点的对账行逐行下发。
func (e *KeyPush) reconcileSite(ctx context.Context, siteId int, rows []models.SupplyKeyChannel,
	keyById map[int]models.SupplyKey, now int64, claimToken string) {
	box, err := requireMasterBox()
	if err != nil {
		return
	}
	var site models.Site
	if err := e.Orm.WithContext(ctx).First(&site, "id = ?", siteId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 站点没了：行放弃（历史保留），脏标记清掉
			e.clearDirty(ctx, rows, map[string]interface{}{
				"abandoned": true, "status_dirty": false, "keys_dirty": false,
				"config_dirty": false, "want_delete": false,
				"update_next_at": 0, "update_lease_token": "",
			}, claimToken)
			return
		}
		e.errorf("nasub key update site=%d: %s", siteId, err)
		return
	}
	if !AllowSite(siteId, time.Unix(now, 0)) {
		return
	}
	client, err := SiteClient(e.Orm, box, site)
	if err != nil {
		ReportSite(siteId, false, time.Unix(now, 0))
		return
	}
	if err := client.SetProxy(site.Proxy); err != nil {
		ReportSite(siteId, false, time.Unix(now, 0))
		for _, row := range rows {
			e.deferUpdate(ctx, row, MaskClientErr(err), now, claimToken)
		}
		return
	}
	// 聚批去重：共享同一站点渠道 id 的多行只下发一次（同行余下的脏标记
	// 由处理成功的组级清理带走）
	handled := map[int]bool{}
	for i := range rows {
		if !rows[i].StatusDirty && !rows[i].KeysDirty && !rows[i].ConfigDirty && !rows[i].WantDelete {
			e.releaseUpdateClaim(ctx, rows[i].Id, claimToken)
			continue
		}
		if rows[i].NewapiChannelId != nil && handled[*rows[i].NewapiChannelId] {
			e.releaseUpdateClaim(ctx, rows[i].Id, claimToken)
			continue
		}
		if rows[i].NewapiChannelId != nil {
			handled[*rows[i].NewapiChannelId] = true
		}
		e.reconcileRow(ctx, client, siteId, rows[i], keyById, box, now, claimToken)
		e.releaseUpdateClaim(ctx, rows[i].Id, claimToken)
	}
}

// reconcileRow 下发一行：按脏标记逐项执行（撤下优先——都脏了也要先删）。
// 失败分类只有两档：站点明说渠道不存在（HTTP 404）→ 意图就地了结并落
// remote_deleted；其余（业务拒绝、瞬态错误、5xx、超时）一律保脏标记退避
// ——本地意图永不丢，权限/校验类问题修复后自动续推。渠道是否真被删由
// 状态回读轮（ReconcileStates）翻完整清单说了算，不靠失败应答猜。
func setStatusConfirmed(ctx context.Context, client platform.SiteAPI, id, status int) error {
	changed, err := client.SetStatus(ctx, id, status)
	if err != nil || changed {
		return err
	}
	actual, err := client.Channel(ctx, id)
	if err != nil {
		return err
	}
	if actual.Status != status {
		return fmt.Errorf("站点尚未确认目标状态，稍后重试")
	}
	return nil
}

func (e *KeyPush) reconcileRow(ctx context.Context, client platform.SiteAPI, siteId int,
	row models.SupplyKeyChannel, keyById map[int]models.SupplyKey, box *secret.Key, now int64, claimToken string) {
	// ---- 撤下 ----
	if row.WantDelete {
		// 聚批语义：渠道里还有别的密钥 = 部分撤下——整串重写（不含本钥），
		// 本行转 removed，站点渠道与同伴密钥保留；没有同伴 = 整渠道删除。
		// 同伴计数失败按退避重试——数错了会把「部分撤下」走成整渠道删除，
		// 同伴密钥会跟着下线。
		var sibCount int64
		if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false AND excluded = ? AND supply_key_id <> ?",
				siteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated, false, row.SupplyKeyId).
			Count(&sibCount).Error; err != nil {
			e.errorf("nasub key update sib count: %s", err)
			e.deferUpdate(ctx, row, "同伴计数失败: "+MaskClientErr(err), now, claimToken)
			return
		}
		if sibCount > 0 {
			key, _, err := e.rebuildChannelKeys(ctx, row, keyById, box, row.SupplyKeyId, 0)
			if err != nil {
				e.deferUpdate(ctx, row, err.Error(), now, claimToken)
				return
			}
			kr := keyById[row.SupplyKeyId]
			serr := client.SetKey(ctx, *row.NewapiChannelId, key, row.ChannelName, frozenModelsCSV(row.Models), kr.Label)
			ReportSiteError(siteId, serr, time.Unix(now, 0))
			if serr != nil {
				// 渠道若已被站点删掉，状态回读轮会确认并就地收口本行
				e.deferUpdate(ctx, row, MaskClientErr(serr), now, claimToken)
				return
			}
			// 站点渠道钥串已不含本钥：本行收口
			e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
				Updates(map[string]interface{}{
					"state": models.SupplyKeyChannelRemoved, "abandoned": true, "want_delete": false,
					"status_dirty": false, "keys_dirty": false, "config_dirty": false,
				})
			return
		}
		err := client.DeleteChannel(ctx, *row.NewapiChannelId)
		ReportSiteError(siteId, err, time.Unix(now, 0))
		if err == nil {
			// 删成功（站点对缺失渠道幂等应答成功）：整渠道收口
			e.updateClaim(ctx, claimToken).
				Where("site_id = ? AND newapi_channel_id = ? AND state = ?",
					siteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated).
				Updates(map[string]interface{}{
					"state": models.SupplyKeyChannelRemoved, "abandoned": true, "want_delete": false,
					"status_dirty": false, "keys_dirty": false, "config_dirty": false,
				})
			return
		}
		e.deferUpdate(ctx, row, MaskClientErr(err), now, claimToken)
		return
	}
	// ---- 状态：逐钥摘/接（Excluded）或渠道级启停（本钥还在串里）----
	if row.StatusDirty {
		if row.Excluded {
			e.reconcileExcluded(ctx, client, siteId, row, keyById, box, now, claimToken)
		} else {
			err := setStatusConfirmed(ctx, client, *row.NewapiChannelId, row.WantStatus)
			ReportSiteError(siteId, err, time.Unix(now, 0))
			switch {
			case err == nil:
				// 状态快照按行落（同伴行由状态回读轮刷新）；意图列归各行。
				// 清脏带 want_status CAS：下发在途时意图被改过（管理端开关/
				// 行级开关抢先落新值）就不清——新意图保脏下一轮续推，本地
				// 意图永不丢
				e.updateClaim(ctx, claimToken).
					Where("id = ? AND want_status = ?", row.Id, row.WantStatus).
					Updates(map[string]interface{}{"status_dirty": false,
						"cached_status": row.WantStatus, "cached_updated_at": now})
			case newapi.StatusOf(err) == http.StatusNotFound:
				e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
					Updates(map[string]interface{}{"status_dirty": false, "remote_deleted": true, "cached_status": 0})
			default:
				e.deferUpdate(ctx, row, MaskClientErr(err), now, claimToken)
			}
		}
	}
	// ---- 换钥 ----
	if row.KeysDirty {
		key, observed, err := e.rebuildChannelKeys(ctx, row, keyById, box, 0, 0)
		if err != nil {
			e.deferUpdate(ctx, row, err.Error(), now, claimToken)
			return
		}
		kr := keyById[row.SupplyKeyId]
		serr := client.SetKey(ctx, *row.NewapiChannelId, key, row.ChannelName, frozenModelsCSV(row.Models), kr.Label)
		ReportSiteError(siteId, serr, time.Unix(now, 0))
		switch {
		case serr == nil:
			// 清脏带主表版本 CAS：rebuild 读钥之后 SetKey 往返期间，换钥可
			// 能已落库——只清「读到的还是当前版本」的行，被换过的留脏下一
			// 轮按新钥重推，换钥意图不丢
			e.clearKeysDirty(ctx, row.NewapiChannelId, observed, claimToken)
		case newapi.StatusOf(serr) == http.StatusNotFound:
			e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
				Updates(map[string]interface{}{"keys_dirty": false, "remote_deleted": true})
		default:
			e.deferUpdate(ctx, row, MaskClientErr(serr), now, claimToken)
		}
	}
	// ---- 配置 ----
	if row.ConfigDirty {
		err := client.UpdateChannel(ctx, *row.NewapiChannelId, row.ChannelName, frozenModelsCSV(row.Models), row.Priority)
		ReportSiteError(siteId, err, time.Unix(now, 0))
		switch {
		case err == nil:
			e.updateClaim(ctx, claimToken).
				Where("site_id = ? AND newapi_channel_id = ? AND state = ?",
					siteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated).
				Update("config_dirty", false)
		case newapi.StatusOf(err) == http.StatusNotFound:
			e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
				Updates(map[string]interface{}{"config_dirty": false, "remote_deleted": true})
		default:
			e.deferUpdate(ctx, row, MaskClientErr(err), now, claimToken)
		}
	}
}

// reconcileExcluded 落一把已摘/待摘密钥的启停意图：停用 = 摘出（整串重
// 写不含本钥），启用 = 接回（重写带上本钥）。渠道状态不动——同伴密钥不
// 受牵连；摘出后串里再无可写钥（整批都摘了）= 退化为渠道级停用。
func (e *KeyPush) reconcileExcluded(ctx context.Context, client platform.SiteAPI, siteId int,
	row models.SupplyKeyChannel, keyById map[int]models.SupplyKey, box *secret.Key, now int64, claimToken string) {
	rejoin := row.WantStatus == models.SupplyKeyStatusOn
	if !rejoin {
		// 摘出后串里是否还有同伴钥：没有 = 整批都摘了，退化为渠道级停用
		// （与站点语义一致，渠道留着，同伴接回时再启用）。计数失败按退
		// 避重试——数错会把「摘钥」走成渠道级停用，同伴被连带。
		var active int64
		if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false AND excluded = ? AND supply_key_id <> ?",
				row.SiteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated, false, row.SupplyKeyId).
			Count(&active).Error; err != nil {
			e.errorf("nasub key update excluded count: %s", err)
			e.deferUpdate(ctx, row, "同伴计数失败: "+MaskClientErr(err), now, claimToken)
			return
		}
		if active == 0 {
			err := setStatusConfirmed(ctx, client, *row.NewapiChannelId, models.SiteChannelStatusDisabled)
			ReportSiteError(siteId, err, time.Unix(now, 0))
			switch {
			case err == nil:
				e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
					Updates(map[string]interface{}{"status_dirty": false,
						"cached_status": models.SiteChannelStatusDisabled, "cached_updated_at": now})
			case newapi.StatusOf(err) == http.StatusNotFound:
				e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
					Updates(map[string]interface{}{"status_dirty": false, "remote_deleted": true, "cached_status": 0})
			default:
				e.deferUpdate(ctx, row, MaskClientErr(err), now, claimToken)
			}
			return
		}
	}
	// 整串重写：摘出（本行已挂摘除标，重建自然跳过）；接回（本行还挂着摘
	// 除标，includeRowId 把它带回来——摘除标在重写成功后才落目标态，失败
	// 重试的判别面不变）
	includeRow := 0
	if rejoin {
		includeRow = row.Id
	}
	key, _, err := e.rebuildChannelKeys(ctx, row, keyById, box, 0, includeRow)
	if err != nil {
		e.deferUpdate(ctx, row, err.Error(), now, claimToken)
		return
	}
	kr := keyById[row.SupplyKeyId]
	serr := client.SetKey(ctx, *row.NewapiChannelId, key, row.ChannelName, frozenModelsCSV(row.Models), kr.Label)
	ReportSiteError(siteId, serr, time.Unix(now, 0))
	switch {
	case serr == nil:
		// 摘除标与状态脏标一起收口（重建用的就是这次落的目标态）。清脏带
		// want_status CAS：在途意图被改过就不收口，新意图下一轮续推
		e.updateClaim(ctx, claimToken).
			Where("id = ? AND want_status = ?", row.Id, row.WantStatus).
			Updates(map[string]interface{}{"status_dirty": false, "excluded": !rejoin, "last_error": ""})
		if rejoin {
			// 渠道可能因整批摘除退化为停用：接回后拨回启用
			if serr2 := setStatusConfirmed(ctx, client, *row.NewapiChannelId, models.SiteChannelStatusEnabled); serr2 == nil {
				e.updateClaim(ctx, claimToken).
					Where("id = ? AND want_status = ?", row.Id, row.WantStatus).
					Updates(map[string]interface{}{"cached_status": models.SiteChannelStatusEnabled, "cached_updated_at": now})
			} else {
				e.updateClaim(ctx, claimToken).Where("id = ? AND want_status = ?", row.Id, row.WantStatus).
					Update("status_dirty", true)
				e.deferUpdate(ctx, row, MaskClientErr(serr2), now, claimToken)
			}
		}
	case newapi.StatusOf(serr) == http.StatusNotFound:
		e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
			Updates(map[string]interface{}{"status_dirty": false, "remote_deleted": true})
	default:
		e.deferUpdate(ctx, row, MaskClientErr(serr), now, claimToken)
	}
}

// rebuildChannelKeys 重建一个站点渠道的完整钥串：共享同一站点渠道 id 的
// 全部建成行（聚批的多把密钥）各自解封、按行序拼接——一行换钥，整串重
// 写。excludeSupplyKeyId > 0 时把该密钥的行排除在外（部分撤下的重写）；
// includeRowId > 0 时该行即使挂着摘除标也带上（接回的重写）。已摘出的行
// 不在站点钥串里，一律跳过。同时返回逐把读钥时的主表版本快照
// （key_updated_at），供清脏 CAS 比对。
func (e *KeyPush) rebuildChannelKeys(ctx context.Context, row models.SupplyKeyChannel,
	keyById map[int]models.SupplyKey, box *secret.Key, excludeSupplyKeyId, includeRowId int) (string, map[int]int64, error) {
	q := e.Orm.WithContext(ctx).
		Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false",
			row.SiteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated)
	if excludeSupplyKeyId > 0 {
		q = q.Where("supply_key_id <> ?", excludeSupplyKeyId)
	}
	var siblings []models.SupplyKeyChannel
	if err := q.Order("id ASC").Find(&siblings).Error; err != nil {
		return "", nil, verrf("读同渠道行失败: %s", err)
	}
	observed := make(map[int]int64, len(siblings))
	var lines []string
	for i := range siblings {
		if siblings[i].Excluded && siblings[i].Id != includeRowId {
			continue // 已摘出的钥不在站点钥串里
		}
		kr, ok := keyById[siblings[i].SupplyKeyId]
		if !ok {
			// 同渠道但本轮没取到的密钥行：单独补取
			var kr2 models.SupplyKey
			if err := e.Orm.WithContext(ctx).First(&kr2, "id = ?", siblings[i].SupplyKeyId).Error; err != nil {
				return "", nil, verrf("密钥主表行缺失")
			}
			kr = kr2
		}
		plain, err := box.Open("supply_key", kr.KeySealed)
		if err != nil {
			return "", nil, verrf("密钥解密失败，主密钥可能已更换")
		}
		observed[kr.Id] = kr.KeyUpdatedAt
		lines = append(lines, string(plain))
	}
	if len(lines) == 0 {
		return "", nil, verrf("渠道没有可写的密钥")
	}
	return strings.Join(lines, "\n"), observed, nil
}

// clearKeysDirty 清换钥脏标记，带主表版本 CAS：observed 是 rebuild 重建钥
// 串时逐把读到的 key_updated_at——SetKey 往返期间又被换过的钥（版本对不
// 上）其行保留脏标记，下一轮按新钥重推，换钥意图不丢。
func (e *KeyPush) clearKeysDirty(ctx context.Context, channelId *int, observed map[int]int64, claimToken string) {
	if channelId == nil {
		return
	}
	for keyId, seenAt := range observed {
		e.updateClaim(ctx, claimToken).
			Where("supply_key_id = ? AND newapi_channel_id = ? AND state = ? AND keys_dirty = ?",
				keyId, *channelId, models.SupplyKeyChannelCreated, true).
			Where("? = (SELECT key_updated_at FROM nasub_supply_key WHERE id = ?)", seenAt, keyId).
			Update("keys_dirty", false)
	}
}

// deferUpdate 对账下发失败：退避重试（脏标记保留——本地意图永不丢）。固定
// 60s 一拍：脏标记操作是定点单行下发，坏与好都是配置态；节奏由站点守门
// （限流+熔断）在外层统一兜着，不在此处再做指数。
func (e *KeyPush) deferUpdate(ctx context.Context, row models.SupplyKeyChannel, reason string, now int64, claimToken string) {
	backoff := models.SupplyKeyChannelBackoffMin
	if backoff > models.SupplyKeyChannelBackoffMax {
		backoff = models.SupplyKeyChannelBackoffMax
	}
	e.updateClaim(ctx, claimToken).Where("id = ?", row.Id).
		Updates(map[string]interface{}{
			"update_next_at": now + int64(backoff), "last_error": clipErr(reason), "update_lease_token": "",
		})
}

// releaseUpdateClaim clears ownership after a row is clean. Dirty rows retain
// their retry deadline and will receive a fresh fencing token when due.
func (e *KeyPush) releaseUpdateClaim(ctx context.Context, rowId int, claimToken string) {
	e.updateClaim(ctx, claimToken).Where("id = ? AND status_dirty = false AND keys_dirty = false AND config_dirty = false AND want_delete = false", rowId).
		Updates(map[string]interface{}{"update_next_at": 0, "update_lease_token": ""})
}

// clearDirty 批量清脏标记（站点消失时的收口）。
func (e *KeyPush) clearDirty(ctx context.Context, rows []models.SupplyKeyChannel, updates map[string]interface{}, claimToken string) {
	ids := make([]int, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].Id)
	}
	e.updateClaim(ctx, claimToken).Where("id IN ?", ids).Updates(updates)
}

// updateClaim fences every lifecycle checkpoint with the exact token that
// claimed the row. A slow worker may still finish a remote call after its
// lease expired, but it cannot clear the newer worker's dirty intent.
func (e *KeyPush) updateClaim(ctx context.Context, claimToken string) *gorm.DB {
	return e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("update_lease_token = ?", claimToken)
}

// frozenModelsCSV 冻结名单 JSON → 逗号串（站点渠道的 models 列形态）。
func frozenModelsCSV(raw string) string {
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return ""
	}
	return strings.Join(names, ",")
}

// ---- 状态回读：站点渠道现状对账（停用/自动禁用/删除感知 + 用量快照）----
const (
	statePagesMax          = 10
	StateReadBackEvery     = 120 * time.Second
	stateReadIdleEvery     = 30 * time.Minute
	stateReadSlowEvery     = 6 * time.Hour
	stateReadProblemEvery  = 3 * time.Minute
	stateReadIdleAfter     = 30 * time.Minute
	stateReadDeepIdleAfter = 24 * time.Hour
	stateReadProblemAfter  = 15 * time.Minute
	stateReadMoribundAfter = time.Hour
	stateReadDeadAfter     = 24 * time.Hour
)

// ReconcileStates 每站翻渠道清单对账本系统的建成行：状态/用量落快照列；
// 清单完整翻完仍不见的渠道标记「站点侧已删除」。自动禁用（状态 3）即异
// 常检测——页面上点名。
func (e *KeyPush) ReconcileStates(ctx context.Context) {
	now := e.now()
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE state = ? AND abandoned = false AND remote_deleted = false AND state_read_status <> ?)",
			models.SupplyKeyChannelCreated, models.StateReadDead).
		Where("state_read_next_at <= ?", now).
		Order("id ASC").Find(&sites).Error; err != nil {
		e.errorf("nasub key state sites: %s", err)
		return
	}
	if len(sites) == 0 {
		return
	}
	box, err := requireMasterBox()
	if err != nil {
		return
	}
	sem := make(chan struct{}, pushParallel)
	var wg sync.WaitGroup
	for i := range sites {
		// 模块门控（2026-12-12）：未勾「渠道读取」的站点不做状态回读——
		// 清单/详情接口不在该站点的启用范围。state_read_next_at 不推进：
		// 重新勾选后下一拍即跑。方式2结算的收盘快照是独立强制读，不走这里。
		if !models.ParseSiteModules(sites[i].Modules)[models.SiteModuleStateRead] {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(site models.Site) {
			defer wg.Done()
			defer func() { <-sem }()
			e.reconcileSiteStates(ctx, box, &site, now)
		}(sites[i])
	}
	wg.Wait()
	e.rollupKeyStatuses(ctx)
}

// rollupKeyStatuses 密钥状态的定时收敛（停用方向）：全行熄灯——没有在
// 途/建成且意图启用的行（终态 failed、撤下、逐钥摘除都算熄灯）——的密
// 钥收成停用。「渠道都报错 → 密钥状态也该改」的落点。启用方向只在显式
// 动作里回卷（行级开关/重推/密钥级开关，见 key_lifecycle.go），worker 不
// 擅自复活密钥。软删列两表都要手写（原生 SQL 不走 gorm 的自动补）。
func (e *KeyPush) rollupKeyStatuses(ctx context.Context) {
	if err := e.Orm.WithContext(ctx).Exec(
		"UPDATE "+(&models.SupplyKey{}).TableName()+" SET status = ? WHERE status = ? AND deleted_at = 0 AND NOT EXISTS ("+
			"SELECT 1 FROM "+(&models.SupplyKeyChannel{}).TableName()+" c"+
			" WHERE c.supply_key_id = "+(&models.SupplyKey{}).TableName()+".id"+
			" AND c.deleted_at = 0 AND c.abandoned = 0 AND c.excluded = 0 AND c.want_status = ?"+
			" AND c.state IN (?, ?, ?))",
		models.SupplyKeyStatusOff, models.SupplyKeyStatusOn, models.SupplyKeyStatusOn,
		models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing, models.SupplyKeyChannelCreated,
	).Error; err != nil {
		e.errorf("nasub key status rollup: %s", err)
	}
}

func (e *KeyPush) reconcileSiteStates(ctx context.Context, box *secret.Key, site *models.Site, now int64) {
	var rows []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("site_id = ? AND state = ? AND abandoned = false AND remote_deleted = false AND state_read_status <> ?",
			site.Id, models.SupplyKeyChannelCreated, models.StateReadDead).
		Find(&rows).Error; err != nil || len(rows) == 0 {
		return
	}
	if !AllowSite(site.Id, time.Unix(now, 0)) {
		_ = e.setStateReadNextAt(ctx, site.Id, now+int64(stateReadProblemEvery/time.Second))
		return
	}
	client, err := SiteClient(e.Orm, box, *site)
	if err != nil {
		ReportSiteError(site.Id, err, time.Unix(now, 0))
		e.recordStateReadFailure(ctx, rows, now)
		return
	}
	if err := client.SetProxy(site.Proxy); err != nil {
		ReportSiteError(site.Id, err, time.Unix(now, 0))
		e.recordStateReadFailure(ctx, rows, now)
		return
	}
	remote := make(map[int]newapi.ListedChannelRow)
	complete := false
	var total int64
	token, scanStarted := site.StateScanToken, site.StateScanStartedAt
	if token == "" {
		var err error
		token, err = newClaimToken()
		if err != nil {
			e.errorf("nasub key state scan token: %s", err)
			return
		}
		scanStarted = e.now()
		q := e.fenceWorker(e.Orm.WithContext(ctx).Model(&models.Site{}).Where("id = ? AND state_scan_token = ''", site.Id))
		res := q.Updates(map[string]interface{}{"state_scan_token": token, "state_scan_page": 1, "state_scan_started_at": scanStarted})
		if res.Error != nil || res.RowsAffected == 0 {
			return
		}
	}
	// Replay a boundary page to tolerate small list shifts during the scan.
	firstPage := max(1, site.StateScanPage-1)
	nextPage := firstPage
	for page := firstPage; page < firstPage+statePagesMax; page++ {
		if ctx.Err() != nil || (e.lease != nil && !e.lease.Renew(e.now())) {
			return
		}
		items, t, err := client.ChannelPage(ctx, page, 100)
		ReportSiteError(site.Id, err, time.Unix(now, 0))
		if err != nil {
			if rateLimitedErr(err) {
				_ = e.setStateReadNextAt(ctx, site.Id, stateReadRetryAt(err, now))
			} else {
				e.recordStateReadFailure(ctx, rows, now)
			}
			return // Keep the checkpoint; replay this chunk on the next round.
		}
		total = t
		nextPage = page + 1
		for i := range items {
			remote[items[i].ID] = items[i]
		}
		if err := e.recordStateScanSeen(ctx, site.Id, token, items, now); err != nil {
			e.errorf("nasub key state scan seen site=%d: %s", site.Id, err)
			_ = e.setStateReadNextAt(ctx, site.Id, now+int64(stateReadProblemEvery/time.Second))
			return
		}
		if int64(page*100) >= total || len(items) == 0 {
			complete = true
			break
		}
	}
	seenIDs := make(map[int]bool, len(remote))
	if complete {
		var seen []models.ChannelStateScanSeen
		if err := e.Orm.WithContext(ctx).Where("site_id = ? AND scan_token = ?", site.Id, token).Find(&seen).Error; err != nil {
			e.errorf("nasub key state scan read seen site=%d: %s", site.Id, err)
			return
		}
		for i := range seen {
			seenIDs[seen[i].ChannelId] = true
		}
	}
	for i := range rows {
		r := rows[i]
		if r.NewapiChannelId == nil {
			continue
		}
		seen, ok := remote[*r.NewapiChannelId]
		if ok {
			if err := e.recordChannelSnapshot(ctx, r, seen, now); err != nil {
				e.errorf("nasub key state write row=%d: %s", r.Id, err)
				return
			}
			continue
		}
		if complete && !seenIDs[*r.NewapiChannelId] && r.CreatedAt.Unix() <= scanStarted {
			if err := e.markRemoteDeleted(ctx, r, now); err != nil {
				e.errorf("nasub key state deleted row=%d: %s", r.Id, err)
				return
			}
		}
	}
	// 未完扫描只进页码、不推 state_read_next_at：翻页进行中的站点下一拍
	// 立即续翻——推了会把 10 页/轮的大站拖成 4 倍周期（回读阶梯排程是「完
	// 成一次完整翻页」之后的事，见下方 complete 分支），remote_deleted 的
	// 判定与状态快照也跟着滞后。
	progress := map[string]interface{}{"state_scan_page": nextPage}
	if complete {
		updatedRows, err := e.stateRows(ctx, site.Id)
		if err != nil {
			e.errorf("nasub key state schedule rows site=%d: %s", site.Id, err)
			return
		}
		nextAt := nextStateReadAt(updatedRows, now)
		progress = map[string]interface{}{"state_scan_page": 0, "state_scan_token": "",
			"state_scan_started_at": 0, "state_read_next_at": nextAt}
	}
	if err := e.fenceWorker(e.Orm.WithContext(ctx).Model(&models.Site{}).Where("id = ? AND state_scan_token = ?", site.Id, token)).Updates(progress).Error; err != nil {
		e.errorf("nasub key state checkpoint site=%d: %s", site.Id, err)
	}
}

func (e *KeyPush) recordStateScanSeen(ctx context.Context, siteId int, token string, rows []newapi.ListedChannelRow, now int64) error {
	if len(rows) == 0 {
		return nil
	}
	seen := make([]models.ChannelStateScanSeen, 0, len(rows))
	for i := range rows {
		seen = append(seen, models.ChannelStateScanSeen{SiteId: int64(siteId), ChannelId: rows[i].ID, ScanToken: token, SeenAt: now})
	}
	return e.Orm.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "site_id"}, {Name: "channel_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{"scan_token": token, "seen_at": now}),
	}).Create(&seen).Error
}

func (e *KeyPush) recordChannelSnapshot(ctx context.Context, row models.SupplyKeyChannel, seen newapi.ListedChannelRow, now int64) error {
	changed := row.CachedStatus != seen.Status || row.CachedUsedQuota != seen.UsedQuota || row.RemoteDeleted
	updated := row
	updates := map[string]interface{}{}
	if changed {
		updated.CachedStatus, updated.CachedUsedQuota = seen.Status, seen.UsedQuota
		updated.RemoteDeleted = false
		updated.StateSnapshotChangedAt = now
		updated.CachedUpdatedAt = now
		updates["cached_status"] = seen.Status
		updates["cached_used_quota"] = seen.UsedQuota
		updates["remote_deleted"] = false
		updates["state_snapshot_changed_at"] = now
		updates["cached_updated_at"] = now
	}
	if row.StateReadErrorSince != 0 {
		updated.StateReadErrorSince = 0
		updates["state_read_error_since"] = 0
	}
	if updated.StateSnapshotChangedAt == 0 {
		updated.StateSnapshotChangedAt = now
		updates["state_snapshot_changed_at"] = now
	}
	state := deriveStateReadStatus(updated, now)
	if state != row.StateReadStatus {
		updated.StateReadStatus = state
		updated.StateReadChangedAt = now
		updates["state_read_status"] = state
		updates["state_read_changed_at"] = now
	}
	if len(updates) == 0 {
		return nil
	}
	if err := e.fenceWorker(e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("id = ? AND state = ?", row.Id, models.SupplyKeyChannelCreated)).Updates(updates).Error; err != nil {
		return err
	}
	// 预警检测点（best-effort，台账失败不影响回读主链路）：站点回读恢复即
	// 销站点级回读异常；快照变化后按最新现状落/销行级预警（自动禁用/停用
	// 未生效的落点，其余档位的销警镜像见 anomalyStillOpen）
	if row.StateReadErrorSince != 0 {
		if err := resolveKeyAnomaliesForSite(ctx, e.Orm, row.SiteId, models.KeyAnomalySiteReadError); err != nil {
			e.errorf("nasub anomaly resolve read error site=%d: %s", row.SiteId, err)
		}
	}
	if changed {
		e.recordAnomalyObservations(ctx, updated)
	}
	return nil
}

// recordAnomalyObservations 是状态回读的预警检测点：快照落库后按最新现状
// 落行级预警（站点自动禁用 / 停用未生效——want 与现状相悖的两种）并销掉
// 不再成立的档位。落与销的尺子分别在 anomalyStillOpen 与它的镜像注释里。
func (e *KeyPush) recordAnomalyObservations(ctx context.Context, row models.SupplyKeyChannel) {
	switch {
	case row.CachedStatus == models.SiteChannelStatusAuto && row.WantStatus == models.SupplyKeyStatusOn && !row.Excluded:
		if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalyAutoDisabled,
			anomalySnapshot{Row: row}, anomalyRowDetail(row)); err != nil {
			e.errorf("nasub anomaly file auto_disabled row=%d: %s", row.Id, err)
		}
	case row.CachedStatus == models.SiteChannelStatusEnabled && row.WantStatus == models.SupplyKeyStatusOff && !row.Excluded &&
		!row.StatusDirty && !row.KeysDirty && !row.ConfigDirty && !row.WantDelete:
		// 干净行快照仍启用 = 停用没生效（带外重开或假确认）——钱还在漏
		if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalyStillEnabled,
			anomalySnapshot{Row: row}, anomalyRowDetail(row)); err != nil {
			e.errorf("nasub anomaly file still_enabled row=%d: %s", row.Id, err)
		}
	}
	for _, kind := range []string{
		models.KeyAnomalyAutoDisabled, models.KeyAnomalyStillEnabled, models.KeyAnomalyRemoteDeleted,
	} {
		if !anomalyStillOpen(kind, row) {
			if err := resolveKeyAnomaliesForRow(ctx, e.Orm, row.Id, kind); err != nil {
				e.errorf("nasub anomaly resolve %s row=%d: %s", kind, row.Id, err)
			}
		}
	}
}

func (e *KeyPush) recordStateReadFailure(ctx context.Context, rows []models.SupplyKeyChannel, now int64) {
	updated := make([]models.SupplyKeyChannel, 0, len(rows))
	for i := range rows {
		row := rows[i]
		updates := map[string]interface{}{}
		if row.StateReadErrorSince == 0 {
			row.StateReadErrorSince = now
			updates["state_read_error_since"] = now
		}
		state := deriveStateReadStatus(row, now)
		if state != row.StateReadStatus {
			row.StateReadStatus = state
			row.StateReadChangedAt = now
			updates["state_read_status"] = state
			updates["state_read_changed_at"] = now
		}
		if len(updates) > 0 {
			if err := e.fenceWorker(e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
				Where("id = ? AND state = ?", row.Id, models.SupplyKeyChannelCreated)).Updates(updates).Error; err != nil {
				e.errorf("nasub key state error row=%d: %s", row.Id, err)
			}
		}
		updated = append(updated, row)
	}
	_ = e.setStateReadNextAt(ctx, rows[0].SiteId, nextStateReadAt(updated, now))
	// 预警检测点（best-effort）：连续回读失败超过 problem 阈值 = 站点级回读
	// 异常，按站点落一行台账（指纹并档，复现只涨次数）
	for i := range updated {
		if updated[i].StateReadErrorSince != 0 && now-updated[i].StateReadErrorSince >= int64(AnomalyReadErrorAfter/time.Second) {
			if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalySiteReadError,
				anomalySnapshot{Row: models.SupplyKeyChannel{SiteId: rows[0].SiteId},
					ExtraKind: anomalySiteFingerprint(rows[0].SiteId)},
				map[string]interface{}{"since": updated[i].StateReadErrorSince, "rows": len(updated)}); err != nil {
				e.errorf("nasub anomaly file site_read_error site=%d: %s", rows[0].SiteId, err)
			}
			break // 一站点一行，首轮命中即止
		}
	}
}

func (e *KeyPush) markRemoteDeleted(ctx context.Context, row models.SupplyKeyChannel, now int64) error {
	updates := map[string]interface{}{
		"remote_deleted": true, "cached_status": 0, "cached_updated_at": now,
		"state_read_status": models.StateReadDead, "state_read_changed_at": now,
		"state_snapshot_changed_at": now, "state_read_error_since": 0,
	}
	if row.WantDelete {
		updates["state"] = models.SupplyKeyChannelRemoved
		updates["abandoned"] = true
		updates["want_delete"] = false
	}
	if err := e.fenceWorker(e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("id = ? AND state = ?", row.Id, models.SupplyKeyChannelCreated)).Updates(updates).Error; err != nil {
		return err
	}
	// 预警检测点（best-effort）：want_delete 的删除是我方撤下收口——不是异
	// 常，销掉该行全部开放预警；否则是站点带外删除（回读完整翻完清单确认
	// 的事实），落 remote_deleted 台账
	if row.WantDelete {
		if err := resolveKeyAnomaliesForRow(ctx, e.Orm, row.Id); err != nil {
			e.errorf("nasub anomaly resolve row=%d: %s", row.Id, err)
		}
		return nil
	}
	if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalyRemoteDeleted,
		anomalySnapshot{Row: row}, anomalyRowDetail(row)); err != nil {
		e.errorf("nasub anomaly file remote_deleted row=%d: %s", row.Id, err)
	}
	return nil
}

func (e *KeyPush) stateRows(ctx context.Context, siteId int) ([]models.SupplyKeyChannel, error) {
	var rows []models.SupplyKeyChannel
	err := e.Orm.WithContext(ctx).Where("site_id = ? AND state = ? AND abandoned = false AND remote_deleted = false",
		siteId, models.SupplyKeyChannelCreated).Find(&rows).Error
	return rows, err
}

func (e *KeyPush) setStateReadNextAt(ctx context.Context, siteId int, nextAt int64) error {
	return e.fenceWorker(e.Orm.WithContext(ctx).Model(&models.Site{}).Where("id = ?", siteId)).
		Update("state_read_next_at", nextAt).Error
}

func deriveStateReadStatus(row models.SupplyKeyChannel, now int64) string {
	if row.RemoteDeleted {
		return models.StateReadDead
	}
	unchangedSince := row.StateSnapshotChangedAt
	if unchangedSince <= 0 {
		unchangedSince = row.CreatedAt.Unix()
	}
	if unchangedSince <= 0 {
		unchangedSince = now
	}
	confirmedEnabled := row.WantStatus == models.SupplyKeyStatusOn && row.CachedStatus == models.SiteChannelStatusEnabled
	confirmedDisabled := row.WantStatus == models.SupplyKeyStatusOff && row.CachedStatus == models.SiteChannelStatusDisabled
	if row.StateReadErrorSince > 0 || (!confirmedEnabled && !confirmedDisabled) {
		base := row.StateReadErrorSince
		if base == 0 {
			base = unchangedSince
		}
		if now-base < int64(stateReadProblemAfter/time.Second) {
			return models.StateReadHealthy
		}
		if row.StateReadStatus == models.StateReadMoribund {
			return models.StateReadMoribund
		}
		if row.StateReadStatus == models.StateReadProblem && now-row.StateReadChangedAt >= int64(stateReadMoribundAfter/time.Second) {
			return models.StateReadMoribund
		}
		return models.StateReadProblem
	}
	unchanged := now - unchangedSince
	if confirmedEnabled {
		switch {
		case unchanged >= int64(stateReadDeepIdleAfter/time.Second):
			return models.StateReadDeepIdle
		case unchanged >= int64(stateReadIdleAfter/time.Second):
			return models.StateReadIdle
		default:
			return models.StateReadHealthy
		}
	}
	if unchanged >= int64(stateReadDeadAfter/time.Second) {
		return models.StateReadDead
	}
	if unchanged < int64(stateReadProblemAfter/time.Second) {
		return models.StateReadHealthy
	}
	if row.StateReadStatus == models.StateReadMoribund {
		return models.StateReadMoribund
	}
	if row.StateReadStatus == models.StateReadProblem && now-row.StateReadChangedAt >= int64(stateReadMoribundAfter/time.Second) {
		return models.StateReadMoribund
	}
	return models.StateReadProblem
}

func nextStateReadAt(rows []models.SupplyKeyChannel, now int64) int64 {
	next := int64(0)
	for i := range rows {
		row := rows[i]
		state := deriveStateReadStatus(row, now)
		base := row.StateSnapshotChangedAt
		if base <= 0 {
			base = row.CreatedAt.Unix()
		}
		if base <= 0 {
			base = now
		}
		var due int64
		switch state {
		case models.StateReadDead:
			continue
		case models.StateReadHealthy:
			if row.WantStatus == models.SupplyKeyStatusOff || row.CachedStatus != models.SiteChannelStatusEnabled || row.StateReadErrorSince > 0 {
				due = minTime(now+int64(stateReadProblemEvery/time.Second), base+int64(stateReadProblemAfter/time.Second))
			} else {
				due = minTime(now+int64(StateReadBackEvery/time.Second), base+int64(stateReadIdleAfter/time.Second))
			}
		case models.StateReadIdle:
			due = minTime(now+int64(stateReadIdleEvery/time.Second), base+int64(stateReadDeepIdleAfter/time.Second))
		case models.StateReadProblem:
			due = minTime(now+int64(stateReadProblemEvery/time.Second), row.StateReadChangedAt+int64(stateReadMoribundAfter/time.Second))
			if row.WantStatus == models.SupplyKeyStatusOff && row.StateReadErrorSince == 0 {
				due = minTime(due, base+int64(stateReadDeadAfter/time.Second))
			}
		case models.StateReadDeepIdle, models.StateReadMoribund:
			due = now + int64(stateReadSlowEvery/time.Second)
			if state == models.StateReadMoribund && row.WantStatus == models.SupplyKeyStatusOff && row.StateReadErrorSince == 0 {
				due = minTime(due, base+int64(stateReadDeadAfter/time.Second))
			}
		}
		if due <= now {
			due = now + int64(stateReadProblemEvery/time.Second)
		}
		if next == 0 || due < next {
			next = due
		}
	}
	return next
}

func minTime(a, b int64) int64 {
	if b > 0 && b < a {
		return b
	}
	return a
}

func stateReadRetryAt(err error, now int64) int64 {
	delay := int64(stateReadProblemEvery / time.Second)
	var limited *newapi.RateLimitedError
	if errors.As(err, &limited) && int64(limited.RetryAfter/time.Second) > delay {
		delay = int64(limited.RetryAfter / time.Second)
	}
	return now + delay
}

func (e *KeyPush) fenceWorker(query *gorm.DB) *gorm.DB {
	if e.lease != nil {
		return query.Where("EXISTS (SELECT 1 FROM nasub_worker_lease WHERE id = ? AND holder = ? AND held_until > ?)", e.lease.Slot(), e.lease.Holder(), e.now())
	}
	return query
}
