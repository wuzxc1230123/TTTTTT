package service

import (
	"context"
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

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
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
	// StateEveryTicks 是状态回读的节拍（× SweepEvery = 2 分钟）。
	StateEveryTicks = 4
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
	host, _ := os.Hostname()
	e.lease = syncinfra.NewLease(e.Orm, fmt.Sprintf("%s:%d", host, os.Getpid()), syncinfra.LeaseSlotPush)
	ticker := time.NewTicker(SweepEvery)
	defer ticker.Stop()
	tick := 0
	e.round(tick)
	for range ticker.C {
		tick++
		e.round(tick)
	}
}

// round 是一轮：租约在手的实例才动手（TTL 30s，崩溃后 30s 内易主）。
func (e *KeyPush) round(tick int) {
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
	ctx := context.Background()
	e.Sweep(ctx)
	e.ReconcileUpdates(ctx)
	if tick%StateEveryTicks == 0 {
		e.ReconcileStates(ctx)
	}
}

// errorf 日志兜底：worker 裸构造的实例可能没接 Log（不走 MakeService）——
// 兜回包级 logger，别让「记日志」自己成为新的崩溃点。
func (e *KeyPush) errorf(template string, args ...interface{}) {
	if e.Log != nil {
		e.errorf(template, args...)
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
		Group("site_id, rule_id").Order("site_id, rule_id").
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
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelPending, "next_attempt_at": now}).Error; err != nil {
		e.errorf("nasub key push reclaim site=%d rule=%d: %s", siteId, ruleId, err)
		return
	}
	// 认领：候选行查出来，CAS 置 pushing 并盖上租约——WHERE 复查 state，
	// sweep 与 kick 同组赛跑时第二次到达者落空，不会双推。真正归我们的
	// 行以复查（state=pushing 且租约是我们这一拍）为准。
	var candidates []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("site_id = ? AND rule_id = ? AND state = ? AND abandoned = false AND next_attempt_at <= ?",
			siteId, ruleId, models.SupplyKeyChannelPending, now).
		Order("id ASC").Limit(claimLimit).Find(&candidates).Error; err != nil {
		e.errorf("nasub key push claim site=%d rule=%d: %s", siteId, ruleId, err)
		return
	}
	if len(candidates) == 0 {
		return
	}
	ids := make([]int, 0, len(candidates))
	for i := range candidates {
		ids = append(ids, candidates[i].Id)
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("id IN ? AND state = ? AND abandoned = false", ids, models.SupplyKeyChannelPending).
		Updates(map[string]interface{}{
			"state": models.SupplyKeyChannelPushing, "next_attempt_at": now + models.SupplyKeyChannelLeaseSec,
		}).Error; err != nil {
		e.errorf("nasub key push claim site=%d rule=%d: %s", siteId, ruleId, err)
		return
	}
	var owned []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("id IN ? AND state = ? AND next_attempt_at = ?", ids, models.SupplyKeyChannelPushing, now+models.SupplyKeyChannelLeaseSec).
		Order("id ASC").Find(&owned).Error; err != nil {
		e.errorf("nasub key push recheck site=%d rule=%d: %s", siteId, ruleId, err)
		return
	}
	if len(owned) == 0 {
		return
	}
	// 撤下先行：认领与撤下赛跑，认领之后才挂上 want_delete 的行不再建渠道
	// ——就地收口（行保留供日志归属）；建成行的撤下走对账轮的 DeleteChannel
	var live []models.SupplyKeyChannel
	for i := range owned {
		if owned[i].WantDelete {
			e.withdrawn(owned[i:i+1], "密钥已撤下")
			continue
		}
		live = append(live, owned[i])
	}
	owned = live
	if len(owned) == 0 {
		return
	}

	// 站点：不存在或停用 = 配置变了，不是行的错——只顺延不罚次数，站点
	// 重新启用后 sweep 自动续上。
	var site models.Site
	if err := e.Orm.WithContext(ctx).First(&site, "id = ?", siteId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			e.pause(owned, "站点不存在或已删除")
			return
		}
		e.errorf("nasub key push site=%d: %s", siteId, err)
		return
	}
	if !site.Enabled {
		e.pause(owned, "站点已停用")
		return
	}
	box, err := requireMasterBox()
	if err != nil {
		e.pause(owned, "主密钥未配置")
		return
	}
	// 守门：限流最小间隔内不敲站点（本轮让路下轮再来），熔断跳闸同样让路
	if !AllowSite(siteId, time.Unix(now, 0)) {
		e.pause(owned, "站点限流窗口内，稍后重试")
		return
	}
	client, err := SiteClient(e.Orm, box, site)
	if err != nil {
		ReportSite(siteId, false, time.Unix(now, 0))
		e.failAll(owned, MaskClientErr(err))
		return
	}
	_ = client.SetProxy(site.Proxy)

	// 分类类型码：目录行被清了码（不该发生——上传时校验过）按确认失败办。
	var ct models.ChannelType
	if err := e.Orm.WithContext(ctx).Where("value = ?", owned[0].ChannelType).
		First(&ct).Error; err != nil || ct.TypeCode <= 0 {
		e.failAll(owned, "渠道分类未配置类型码")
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
	start := 0
	for start < len(owned) {
		size := max(1, owned[start].Split)
		if start+size > len(owned) {
			break // 尾块不足阈值：攒着等
		}
		e.pushChunk(ctx, client, site.Id, ct.TypeCode, owned[start:start+size], keyById, box)
		start += size
	}
	if start < len(owned) {
		e.holdBack(owned[start:])
	}
}

// pushChunk 推一个块：一把（single）或 N 把（multi_to_single + random），
// 结果推进块内全部行。解密失败的行单独记终态、退出本块——建渠道与后续
// 收口都只带解密成功的行（valid），坏行不许被整块的 created 掩盖。
func (e *KeyPush) pushChunk(ctx context.Context, client *newapi.Client, siteId int, typeCode int,
	chunk []models.SupplyKeyChannel, keyById map[int]models.SupplyKey, box *secret.Key) {
	keys := make([]string, 0, len(chunk))
	valid := make([]models.SupplyKeyChannel, 0, len(chunk))
	label := ""
	status := models.SiteChannelStatusEnabled
	for i := range chunk {
		kr, ok := keyById[chunk[i].SupplyKeyId]
		if !ok {
			e.failChunk(chunk[i:i+1], "密钥主表行缺失")
			continue
		}
		plain, err := box.Open("supply_key", kr.KeySealed)
		if err != nil {
			e.failChunk(chunk[i:i+1], "密钥解密失败，主密钥可能已更换")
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
		e.failChunk(valid, "冻结的模型名单损坏")
		return
	}
	creq := newapi.CreateRequest{
		Mode: "single",
		Channel: newapi.ChannelInput{
			Type: typeCode, Key: keys[0],
			Setting: fmt.Sprintf(`{"tpm":%d,"rpm":%d}`, chunk[0].Tpm, chunk[0].Rpm),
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
	ids, err := client.CreateChannel(ctx, creq)
	ReportSite(siteId, err == nil, time.Unix(e.now(), 0))
	switch {
	case err != nil:
		if newapi.IsConfirmedRejection(err) {
			e.failChunk(valid, MaskClientErr(err))
			return
		}
		// 歧义：按名找回——找到即成功，否则退回重试。
		if id, found, lerr := client.FindChannelByName(ctx, chunk[0].ChannelName); lerr == nil && found {
			e.created(valid, id)
			return
		}
		e.retryChunk(valid, MaskClientErr(err))
	case len(ids) > 0:
		e.created(valid, ids[0])
	default:
		// 受理了但没回 id、按名找回也没找到：当作歧义退回重试（真没建成
		// 的，重试会再建一次——按名兜底在多数部署上已把这条压住）。
		e.retryChunk(valid, "站点未回渠道 id")
	}
}

// created 块成功：落站点渠道 id，并把块内各行的推送名统一成块首行的那个
// ——站点上真实存在的名字只有一个（聚批的 N 行共享一个渠道），建渠道前
// 的预分配名只是占位，不归一的话名字列会谎报站点事实。updates 不含
// want_delete：撤下先于推送落库的行建成即带着待撤标记，由对账轮删除。
func (e *KeyPush) created(chunk []models.SupplyKeyChannel, id int) {
	e.applyChunk(chunk, map[string]interface{}{
		"state": models.SupplyKeyChannelCreated, "newapi_channel_id": id,
		"channel_name": chunk[0].ChannelName, "last_error": "",
	}, "created")
}

// failChunk 块终态失败：确认被拒或不可恢复——不重试。块内已挂待撤标记的
// 行（撤下与推送赛跑）就地转 removed，不留挂着 want_delete 的死行。
func (e *KeyPush) failChunk(chunk []models.SupplyKeyChannel, reason string) {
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
			"state": models.SupplyKeyChannelFailed, "last_error": clipErr(reason),
		}, "failed")
	}
	if len(gone) > 0 {
		e.withdrawn(gone, reason)
	}
}

// withdrawn 撤下先行收口：want_delete 已落库而渠道终归没建成（认领与撤下
// 赛跑输了、或在途推送失败/被拒）——就地转 removed 不再建渠道；站点无须
// 动作（没有建成物），行与日志保留。
func (e *KeyPush) withdrawn(rows []models.SupplyKeyChannel, reason string) {
	e.applyChunk(rows, map[string]interface{}{
		"state": models.SupplyKeyChannelRemoved, "abandoned": true,
		"want_delete": false, "last_error": clipErr(reason),
	}, "withdrawn")
}

// failAll 整组终态失败（配置类原因：类型码缺失、凭据解不开）。
func (e *KeyPush) failAll(rows []models.SupplyKeyChannel, reason string) {
	e.failChunk(rows, reason)
}

// retryChunk 退回重试：指数退避（1 分钟起步封顶 1 小时），次数到顶转终态。
func (e *KeyPush) retryChunk(rows []models.SupplyKeyChannel, reason string) {
	for i := range rows {
		row := rows[i]
		attempts := row.Attempts + 1
		if attempts >= models.SupplyKeyChannelAttemptMax {
			e.failChunk(rows[i:i+1], reason+"（重试已耗尽）")
			continue
		}
		backoff := models.SupplyKeyChannelBackoffMin << (attempts - 1)
		if backoff > models.SupplyKeyChannelBackoffMax {
			backoff = models.SupplyKeyChannelBackoffMax
		}
		e.applyChunk(rows[i:i+1], map[string]interface{}{
			"state": models.SupplyKeyChannelPending, "attempts": attempts,
			"next_attempt_at": e.now() + int64(backoff), "last_error": clipErr(reason),
		}, "retry")
	}
}

// pause 配置类顺延：站点停用/主密钥缺失不是行的错——租约时长后原样回
// pending，不计失败次数。
func (e *KeyPush) pause(rows []models.SupplyKeyChannel, reason string) {
	for i := range rows {
		e.applyChunk(rows[i:i+1], map[string]interface{}{
			"state":           models.SupplyKeyChannelPending,
			"next_attempt_at": e.now() + models.SupplyKeyChannelLeaseSec,
			"last_error":      clipErr(reason),
		}, "paused")
	}
}

// holdBack 让凑不满阈值的尾块回 pending 攒批等待：不推不罚——攒批是设计
// 不是错误，不动 last_error（那列只装失败原因）。next_attempt_at 归 now，
// 下一次 kick/sweep 立刻重判；等待行每轮被重认领再让路的代价是两次小
// UPDATE，换冲刷零延迟。
func (e *KeyPush) holdBack(rows []models.SupplyKeyChannel) {
	e.applyChunk(rows, map[string]interface{}{
		"state":           models.SupplyKeyChannelPending,
		"next_attempt_at": e.now(),
	}, "holdback")
}

// applyChunk 把一份 updates 落到块内各行，失败记日志（best effort：行已经
// 在 pushing 租约里，落空的那部分等租约回收重排，不会丢）。
func (e *KeyPush) applyChunk(rows []models.SupplyKeyChannel, updates map[string]interface{}, what string) {
	ids := make([]int, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].Id)
	}
	if err := e.Orm.Model(&models.SupplyKeyChannel{}).
		Where("id IN ?", ids).Updates(updates).Error; err != nil {
		e.errorf("nasub key push %s rows=%d: %s", what, len(ids), err)
	}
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
		Updates(map[string]interface{}{"update_next_at": now}).Error; err != nil {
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
	ids := make([]int, 0, len(rows))
	bySite := make(map[int][]models.SupplyKeyChannel)
	for i := range rows {
		ids = append(ids, rows[i].Id)
		bySite[rows[i].SiteId] = append(bySite[rows[i].SiteId], rows[i])
	}
	lease := now + updateLeaseSec
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("id IN ? AND update_next_at <= ?", ids, now).
		Update("update_next_at", lease).Error; err != nil {
		e.errorf("nasub key update lease: %s", err)
		return
	}
	var owned []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("id IN ? AND update_next_at = ?", ids, lease).
		Find(&owned).Error; err != nil {
		e.errorf("nasub key update recheck: %s", err)
		return
	}
	if len(owned) == 0 {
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
			e.reconcileSite(ctx, siteId, siteRows, keyById, now)
		}(siteId, siteRows)
	}
	wg.Wait()
}

// reconcileSite 把一个站点的对账行逐行下发。
func (e *KeyPush) reconcileSite(ctx context.Context, siteId int, rows []models.SupplyKeyChannel,
	keyById map[int]models.SupplyKey, now int64) {
	box, err := requireMasterBox()
	if err != nil {
		return
	}
	var site models.Site
	if err := e.Orm.WithContext(ctx).First(&site, "id = ?", siteId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 站点没了：行放弃（历史保留），脏标记清掉
			e.clearDirty(rows, map[string]interface{}{
				"abandoned": true, "status_dirty": false, "keys_dirty": false,
				"config_dirty": false, "want_delete": false,
			})
			return
		}
		e.errorf("nasub key update site=%d: %s", siteId, err)
		return
	}
	if !site.Enabled {
		return // 停用站点：让路，重新启用后继续
	}
	if !AllowSite(siteId, time.Unix(now, 0)) {
		return
	}
	client, err := SiteClient(e.Orm, box, site)
	if err != nil {
		ReportSite(siteId, false, time.Unix(now, 0))
		return
	}
	_ = client.SetProxy(site.Proxy)
	// 聚批去重：共享同一站点渠道 id 的多行只下发一次（同行余下的脏标记
	// 由处理成功的组级清理带走）
	handled := map[int]bool{}
	for i := range rows {
		if rows[i].NewapiChannelId != nil && handled[*rows[i].NewapiChannelId] {
			continue
		}
		if rows[i].NewapiChannelId != nil {
			handled[*rows[i].NewapiChannelId] = true
		}
		e.reconcileRow(ctx, client, siteId, rows[i], keyById, box, now)
	}
}

// reconcileRow 下发一行：按脏标记逐项执行（撤下优先——都脏了也要先删）。
// 失败分类只有两档：站点明说渠道不存在（HTTP 404）→ 意图就地了结并落
// remote_deleted；其余（业务拒绝、瞬态错误、5xx、超时）一律保脏标记退避
// ——本地意图永不丢，权限/校验类问题修复后自动续推。渠道是否真被删由
// 状态回读轮（ReconcileStates）翻完整清单说了算，不靠失败应答猜。
func (e *KeyPush) reconcileRow(ctx context.Context, client *newapi.Client, siteId int,
	row models.SupplyKeyChannel, keyById map[int]models.SupplyKey, box *secret.Key, now int64) {
	// ---- 撤下 ----
	if row.WantDelete {
		// 聚批语义：渠道里还有别的密钥 = 部分撤下——整串重写（不含本钥），
		// 本行转 removed，站点渠道与同伴密钥保留；没有同伴 = 整渠道删除
		var sibCount int64
		e.Orm.Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false AND excluded = ? AND supply_key_id <> ?",
				siteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated, false, row.SupplyKeyId).
			Count(&sibCount)
		if sibCount > 0 {
			key, _, err := e.rebuildChannelKeys(ctx, row, keyById, box, row.SupplyKeyId, 0)
			if err != nil {
				e.deferUpdate(row, err.Error(), now)
				return
			}
			kr := keyById[row.SupplyKeyId]
			serr := client.SetKey(ctx, *row.NewapiChannelId, key, row.ChannelName, frozenModelsCSV(row.Models), kr.Label)
			ReportSite(siteId, serr == nil, time.Unix(now, 0))
			if serr != nil {
				// 渠道若已被站点删掉，状态回读轮会确认并就地收口本行
				e.deferUpdate(row, MaskClientErr(serr), now)
				return
			}
			// 站点渠道钥串已不含本钥：本行收口
			e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
				Updates(map[string]interface{}{
					"state": models.SupplyKeyChannelRemoved, "abandoned": true, "want_delete": false,
					"status_dirty": false, "keys_dirty": false, "config_dirty": false,
				})
			return
		}
		err := client.DeleteChannel(ctx, *row.NewapiChannelId)
		ReportSite(siteId, err == nil, time.Unix(now, 0))
		if err == nil {
			// 删成功（站点对缺失渠道幂等应答成功）：整渠道收口
			e.Orm.Model(&models.SupplyKeyChannel{}).
				Where("site_id = ? AND newapi_channel_id = ? AND state = ?",
					siteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated).
				Updates(map[string]interface{}{
					"state": models.SupplyKeyChannelRemoved, "abandoned": true, "want_delete": false,
					"status_dirty": false, "keys_dirty": false, "config_dirty": false,
				})
			return
		}
		e.deferUpdate(row, MaskClientErr(err), now)
		return
	}
	// ---- 状态：逐钥摘/接（Excluded）或渠道级启停（本钥还在串里）----
	if row.StatusDirty {
		if row.Excluded {
			e.reconcileExcluded(ctx, client, siteId, row, keyById, box, now)
		} else {
			_, err := client.SetStatus(ctx, *row.NewapiChannelId, row.WantStatus)
			ReportSite(siteId, err == nil, time.Unix(now, 0))
			switch {
			case err == nil:
				// 状态快照按行落（同伴行由状态回读轮刷新）；意图列归各行。
				// 清脏带 want_status CAS：下发在途时意图被改过（管理端开关/
				// 行级开关抢先落新值）就不清——新意图保脏下一轮续推，本地
				// 意图永不丢
				e.Orm.Model(&models.SupplyKeyChannel{}).
					Where("id = ? AND want_status = ?", row.Id, row.WantStatus).
					Updates(map[string]interface{}{"status_dirty": false,
						"cached_status": row.WantStatus, "cached_updated_at": now})
			case newapi.StatusOf(err) == http.StatusNotFound:
				e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
					Updates(map[string]interface{}{"status_dirty": false, "remote_deleted": true, "cached_status": 0})
			default:
				e.deferUpdate(row, MaskClientErr(err), now)
			}
		}
	}
	// ---- 换钥 ----
	if row.KeysDirty {
		key, observed, err := e.rebuildChannelKeys(ctx, row, keyById, box, 0, 0)
		if err != nil {
			e.deferUpdate(row, err.Error(), now)
			return
		}
		kr := keyById[row.SupplyKeyId]
		serr := client.SetKey(ctx, *row.NewapiChannelId, key, row.ChannelName, frozenModelsCSV(row.Models), kr.Label)
		ReportSite(siteId, serr == nil, time.Unix(now, 0))
		switch {
		case serr == nil:
			// 清脏带主表版本 CAS：rebuild 读钥之后 SetKey 往返期间，换钥可
			// 能已落库——只清「读到的还是当前版本」的行，被换过的留脏下一
			// 轮按新钥重推，换钥意图不丢
			e.clearKeysDirty(ctx, row.NewapiChannelId, observed)
		case newapi.StatusOf(serr) == http.StatusNotFound:
			e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
				Updates(map[string]interface{}{"keys_dirty": false, "remote_deleted": true})
		default:
			e.deferUpdate(row, MaskClientErr(serr), now)
		}
	}
	// ---- 配置 ----
	if row.ConfigDirty {
		err := client.UpdateChannel(ctx, *row.NewapiChannelId, row.ChannelName, frozenModelsCSV(row.Models), row.Priority)
		ReportSite(siteId, err == nil, time.Unix(now, 0))
		switch {
		case err == nil:
			e.Orm.Model(&models.SupplyKeyChannel{}).
				Where("site_id = ? AND newapi_channel_id = ? AND state = ?",
					siteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated).
				Update("config_dirty", false)
		case newapi.StatusOf(err) == http.StatusNotFound:
			e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
				Updates(map[string]interface{}{"config_dirty": false, "remote_deleted": true})
		default:
			e.deferUpdate(row, MaskClientErr(err), now)
		}
	}
}

// reconcileExcluded 落一把已摘/待摘密钥的启停意图：停用 = 摘出（整串重
// 写不含本钥），启用 = 接回（重写带上本钥）。渠道状态不动——同伴密钥不
// 受牵连；摘出后串里再无可写钥（整批都摘了）= 退化为渠道级停用。
func (e *KeyPush) reconcileExcluded(ctx context.Context, client *newapi.Client, siteId int,
	row models.SupplyKeyChannel, keyById map[int]models.SupplyKey, box *secret.Key, now int64) {
	rejoin := row.WantStatus == models.SupplyKeyStatusOn
	if !rejoin {
		// 摘出后串里是否还有同伴钥：没有 = 整批都摘了，退化为渠道级停用
		// （与站点语义一致，渠道留着，同伴接回时再启用）
		var active int64
		e.Orm.Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false AND excluded = ? AND supply_key_id <> ?",
				row.SiteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated, false, row.SupplyKeyId).
			Count(&active)
		if active == 0 {
			_, err := client.SetStatus(ctx, *row.NewapiChannelId, models.SiteChannelStatusDisabled)
			ReportSite(siteId, err == nil, time.Unix(now, 0))
			switch {
			case err == nil:
				e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
					Updates(map[string]interface{}{"status_dirty": false,
						"cached_status": models.SiteChannelStatusDisabled, "cached_updated_at": now})
			case newapi.StatusOf(err) == http.StatusNotFound:
				e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
					Updates(map[string]interface{}{"status_dirty": false, "remote_deleted": true, "cached_status": 0})
			default:
				e.deferUpdate(row, MaskClientErr(err), now)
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
		e.deferUpdate(row, err.Error(), now)
		return
	}
	kr := keyById[row.SupplyKeyId]
	serr := client.SetKey(ctx, *row.NewapiChannelId, key, row.ChannelName, frozenModelsCSV(row.Models), kr.Label)
	ReportSite(siteId, serr == nil, time.Unix(now, 0))
	switch {
	case serr == nil:
		// 摘除标与状态脏标一起收口（重建用的就是这次落的目标态）。清脏带
		// want_status CAS：在途意图被改过就不收口，新意图下一轮续推
		e.Orm.Model(&models.SupplyKeyChannel{}).
			Where("id = ? AND want_status = ?", row.Id, row.WantStatus).
			Updates(map[string]interface{}{"status_dirty": false, "excluded": !rejoin, "last_error": ""})
		if rejoin {
			// 渠道可能因整批摘除退化为停用：接回后拨回启用
			if _, serr2 := client.SetStatus(ctx, *row.NewapiChannelId, models.SiteChannelStatusEnabled); serr2 == nil {
				e.Orm.Model(&models.SupplyKeyChannel{}).
					Where("id = ? AND want_status = ?", row.Id, row.WantStatus).
					Updates(map[string]interface{}{"cached_status": models.SiteChannelStatusEnabled, "cached_updated_at": now})
			}
		}
	case newapi.StatusOf(serr) == http.StatusNotFound:
		e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
			Updates(map[string]interface{}{"status_dirty": false, "remote_deleted": true})
	default:
		e.deferUpdate(row, MaskClientErr(serr), now)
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
func (e *KeyPush) clearKeysDirty(ctx context.Context, channelId *int, observed map[int]int64) {
	if channelId == nil {
		return
	}
	for keyId, seenAt := range observed {
		e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND newapi_channel_id = ? AND state = ? AND keys_dirty = ?",
				keyId, *channelId, models.SupplyKeyChannelCreated, true).
			Where("? = (SELECT key_updated_at FROM nasub_supply_key WHERE id = ?)", seenAt, keyId).
			Update("keys_dirty", false)
	}
}

// deferUpdate 对账下发失败：退避重试（脏标记保留——本地意图永不丢）。固定
// 60s 一拍：脏标记操作是定点单行下发，坏与好都是配置态；节奏由站点守门
// （限流+熔断）在外层统一兜着，不在此处再做指数。
func (e *KeyPush) deferUpdate(row models.SupplyKeyChannel, reason string, now int64) {
	backoff := models.SupplyKeyChannelBackoffMin
	if backoff > models.SupplyKeyChannelBackoffMax {
		backoff = models.SupplyKeyChannelBackoffMax
	}
	e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
		Updates(map[string]interface{}{
			"update_next_at": now + int64(backoff), "last_error": clipErr(reason),
		})
}

// clearDirty 批量清脏标记（站点消失时的收口）。
func (e *KeyPush) clearDirty(rows []models.SupplyKeyChannel, updates map[string]interface{}) {
	ids := make([]int, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].Id)
	}
	e.Orm.Model(&models.SupplyKeyChannel{}).Where("id IN ?", ids).Updates(updates)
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
	statePagesMax      = 10
	StateReadBackEvery = 120 * time.Second
)

// ReconcileStates 每站翻渠道清单对账本系统的建成行：状态/用量落快照列；
// 清单完整翻完仍不见的渠道标记「站点侧已删除」。自动禁用（状态 3）即异
// 常检测——页面上点名。
func (e *KeyPush) ReconcileStates(ctx context.Context) {
	now := e.now()
	box, err := requireMasterBox()
	if err != nil {
		return
	}
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("enabled = ? AND id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE state = ? AND abandoned = false)",
			true, models.SupplyKeyChannelCreated).
		Order("id ASC").Find(&sites).Error; err != nil {
		e.errorf("nasub key state sites: %s", err)
		return
	}
	sem := make(chan struct{}, pushParallel)
	var wg sync.WaitGroup
	for i := range sites {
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
		Where("site_id = ? AND state = ? AND abandoned = false", site.Id, models.SupplyKeyChannelCreated).
		Find(&rows).Error; err != nil || len(rows) == 0 {
		return
	}
	if !AllowSite(site.Id, time.Unix(now, 0)) {
		return
	}
	client, err := SiteClient(e.Orm, box, *site)
	if err != nil {
		ReportSite(site.Id, false, time.Unix(now, 0))
		return
	}
	_ = client.SetProxy(site.Proxy)
	remote := make(map[int]newapi.ListedChannelRow)
	complete := false
	var total int64
	for page := 1; page <= statePagesMax; page++ {
		items, t, err := client.ChannelPage(ctx, page, 100)
		ReportSite(site.Id, err == nil, time.Unix(now, 0))
		if err != nil {
			if page == 1 {
				return // 站点连不上：本轮放弃，下轮再来
			}
			break
		}
		total = t
		for i := range items {
			remote[items[i].ID] = items[i]
		}
		if int64(page*100) >= total || len(items) == 0 {
			complete = true
			break
		}
	}
	for i := range rows {
		r := rows[i]
		if r.NewapiChannelId == nil {
			continue
		}
		seen, ok := remote[*r.NewapiChannelId]
		updates := map[string]interface{}{"cached_updated_at": now}
		switch {
		case ok:
			updates["cached_status"] = seen.Status
			updates["cached_used_quota"] = seen.UsedQuota
			updates["remote_deleted"] = false
		case complete:
			// 清单完整翻完仍不见 = 站点侧已删除；挂着待撤意图的行就地了结
			// （渠道已不存在，撤下无对象可下发——行转 removed 保留日志归属）
			updates["remote_deleted"] = true
			updates["cached_status"] = 0
			if r.WantDelete {
				updates["state"] = models.SupplyKeyChannelRemoved
				updates["abandoned"] = true
				updates["want_delete"] = false
			}
		default:
			continue // 清单没翻全：不知道，不动快照
		}
		e.Orm.Model(&models.SupplyKeyChannel{}).Where("id = ?", r.Id).Updates(updates)
	}
}
