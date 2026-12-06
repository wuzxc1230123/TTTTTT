package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"math/big"
	"net"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// ProxyPool 代理池 CRUD（「供货管理 · 代理池」页，后台专用）：协议收
// http/https/socks5/socks5h（与出口代理机制 newapi.WithProxy 同规则——池子
// 的消费方就是那套拨号，传输层原生支持这四种）。批量入库按 host:port 去重
// （批内 + 库内，协议不同同端点也算重复——去重键是端点不是协议），重复与
// 非法行逐条跳过并回原因，不整单拒绝。状态字段由 worker 的心跳维护
// （worker/proxy_pool.go），这里只写代理本身的配置，不动状态。
type ProxyPool struct {
	service.Service
}

// List 代理池清单（服务端分页，id 倒序——新入库的排前面等首轮探测）。
// label 模糊匹配备注或 host；status 过滤心跳状态（alive/dead/unknown）。
func (e *ProxyPool) List(ctx context.Context, c dto.ProxyPoolGetPageReq, list *[]dto.ProxyPoolView, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&models.ProxyPoolItem{})
	if kw := strings.TrimSpace(c.Label); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("label LIKE ? OR host LIKE ?", like, like)
	}
	switch c.Status {
	case "alive":
		q = q.Where("status = ?", 1)
	case "dead":
		q = q.Where("status = ?", 2)
	case "unknown":
		q = q.Where("status = ?", 0)
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub proxy pool count: %s", err)
		return err
	}
	var rows []models.ProxyPoolItem
	if err := q.Order("id DESC").
		Limit(c.GetPageSize()).Offset((c.GetPageIndex() - 1) * c.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub proxy pool page: %s", err)
		return err
	}
	out := make([]dto.ProxyPoolView, 0, len(rows))
	for _, r := range rows {
		out = append(out, dto.ProxyPoolView{
			Id: r.Id, Label: r.Label, Scheme: r.Scheme, Host: r.Host,
			HasAuth: r.Username != "" || r.Password != "",
			Status:  r.Status, LatencyMs: r.LatencyMs, FailCount: r.FailCount,
			LastCheckAt: r.LastCheckAt, LastError: r.LastError,
			CreateBy: r.CreateBy, CreatedAt: r.CreatedAt.Unix(),
		})
	}
	*list = out
	return nil
}

// Create 批量入库：逐条校验（http/https/socks5/socks5h、host 非空、备注
// ≤ 40 字、非 内网/回环 地址），批内与库内按 host:port 去重；跳过的行带着
// 原因回给前端，落库的整批一次事务插入。入库成功后由 apis 层 kick 心跳，
// 新代理几秒内就有首轮状态。
func (e *ProxyPool) Create(ctx context.Context, req dto.ProxyPoolAddReq, by int, byName string) (*dto.ProxyPoolAddResult, error) {
	if len(req.Items) == 0 {
		return nil, ValidationError{errors.New("至少提交一条代理")}
	}
	res := &dto.ProxyPoolAddResult{Skipped: []dto.ProxyPoolSkip{}}
	var adds []models.ProxyPoolItem
	seen := map[string]bool{} // 批内去重（host:port）
	for _, item := range req.Items {
		it, err := parseProxyItem(item)
		if err != nil {
			res.Skipped = append(res.Skipped, dto.ProxyPoolSkip{Url: item.Url, Reason: err.Error()})
			continue
		}
		// SSRF 硬化：心跳/出口拨号都是服务器主动连该地址——内网/回环代理
		// 会变成对内网主机端口的探针（alive/dead 即端口开放/关闭）。默认
		// 拒绝；确有内网中转的部署用 extend.nasub.proxyallowprivate 放行。
		if !runtime.Tune().ProxyAllowPrivate {
			if why, bad := forbiddenProxyHost(it.Host); bad {
				res.Skipped = append(res.Skipped, dto.ProxyPoolSkip{Url: item.Url, Reason: "不允许内网/回环地址（" + why + "）"})
				continue
			}
		}
		if seen[it.Host] {
			res.Skipped = append(res.Skipped, dto.ProxyPoolSkip{Url: item.Url, Reason: "本批重复"})
			continue
		}
		seen[it.Host] = true
		it.CreateBy = by
		adds = append(adds, *it)
	}
	if len(adds) == 0 {
		return nil, ValidationError{errors.New("没有可入库的代理（全部非法或重复）")}
	}
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 库内去重：一次查出已存在的 host，命中的逐条跳过（不整单拒绝——
		// 批量粘贴的清单里混几条旧代理是常态）。
		hosts := make([]string, 0, len(adds))
		for _, a := range adds {
			hosts = append(hosts, a.Host)
		}
		var exist []string
		if err := tx.Model(&models.ProxyPoolItem{}).Where("host IN ?", hosts).Pluck("host", &exist).Error; err != nil {
			return err
		}
		if len(exist) > 0 {
			dup := map[string]bool{}
			for _, h := range exist {
				dup[h] = true
			}
			kept := adds[:0]
			for _, a := range adds {
				if dup[a.Host] {
					res.Skipped = append(res.Skipped, dto.ProxyPoolSkip{Url: a.URL(), Reason: "已在池中"})
					continue
				}
				kept = append(kept, a)
			}
			adds = kept
			if len(adds) == 0 {
				return nil
			}
		}
		if err := tx.Create(&adds).Error; err != nil {
			return err
		}
		res.Added = len(adds)
		_ = audit.Write(ctx, tx, audit.Record{ActorID: by, ActorName: byName, Action: "proxy_pool.save",
			Target: "proxy", Success: true,
			Detail: audit.Detail{"added": res.Added, "skipped": len(res.Skipped), "hosts": hosts}})
		return nil
	}); err != nil {
		return nil, err
	}
	return res, nil
}

// Remove 删除一条代理：硬删（代理是纯配置行，无外键牵连；操作轨迹由审计
// 留档），心跳下一轮自然不再探测。删除即更换：引用该代理的池内渠道当场
// 迁到可用替补（与心跳判死同一迁移机制，见 ReplaceProxyRefs），不等下一
// 轮心跳；返回迁移条数。没有可用替补时把引用渠道的代理重置为空（改为
// 直连，见 ClearProxyRefs）——代理行已删，引用留着只会一直拨错。删除本身
// 不受影响。
func (e *ProxyPool) Remove(ctx context.Context, req dto.ProxyPoolIdReq, by int, byName string) (*dto.ProxyPoolRemoveResult, error) {
	var row models.ProxyPoolItem
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&row, req.Id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ValidationError{errors.New("代理不存在或已删除")}
			}
			return err
		}
		if err := tx.Delete(&models.ProxyPoolItem{}, req.Id).Error; err != nil {
			return err
		}
		_ = audit.Write(ctx, tx, audit.Record{ActorID: by, ActorName: byName, Action: "proxy_pool.delete",
			Target: "proxy", TargetID: itoa(row.Id), Success: true,
			Detail: audit.Detail{"host": row.Host, "label": row.Label}})
		return nil
	}); err != nil {
		return nil, err
	}
	res := &dto.ProxyPoolRemoveResult{}
	if alive := AliveProxyURLs(ctx, e.Orm); len(alive) > 0 {
		n, err := ReplaceProxyRefs(ctx, e.Orm, []models.ProxyPoolItem{row}, alive)
		if err != nil {
			e.Log.Errorf("nasub proxy pool remove retarget: %s", err)
		} else {
			res.Migrated = n
		}
	} else {
		n, err := ClearProxyRefs(ctx, e.Orm, []models.ProxyPoolItem{row})
		if err != nil {
			e.Log.Errorf("nasub proxy pool remove clear: %s", err)
		} else {
			res.Cleared = n
		}
	}
	return res, nil
}

// AliveProxyURLs 池内可用代理（心跳判活的行）的完整 URL 列表，给引用迁移
// 挑替补。查询失败按空处理（无处可迁 = 不动）。
func AliveProxyURLs(ctx context.Context, orm *gorm.DB) []string {
	var rows []models.ProxyPoolItem
	if err := orm.WithContext(ctx).Where("status = 1").Find(&rows).Error; err != nil {
		return nil
	}
	urls := make([]string, 0, len(rows))
	for _, r := range rows {
		urls = append(urls, r.URL())
	}
	return urls
}

// ReplaceProxyRefs 把引用 deadProxies（池子来源：spec 的 setting 里有该行
// 完整 URL）的渠道迁到 alive 里随机一条——本地改 spec 并标 config_dirty，
// 推送 worker 的 reconcile 会把新 setting 补推到站点（SetKey patch，不带
// key）。返回迁移条数。心跳判死（worker/proxy_pool.go）与删除代理两条路
// 径共用这一个实现，行为完全一致：
//   - 只动池子来源的引用：host 粗筛后逐条核对完整 URL，用户自填的同 host
//     行（格式不同）不碰；
//   - 单次扫描：所有死代理的 host 用 OR 并进一个 WHERE，一轮查询拿全命中
//     行——代价与死代理个数无关（死得多也不再 N 次全表扫）；
//   - 幂等：迁移过的渠道 spec 不再含死代理 URL，第二轮不再命中；
//   - 负载计数跟着渠道走（countMoved）：迁走的引用从死代理减、接手的
//     引用给替补加。
func ReplaceProxyRefs(ctx context.Context, orm *gorm.DB, dead []models.ProxyPoolItem, alive []string) (int, error) {
	if len(dead) == 0 || len(alive) == 0 {
		return 0, nil
	}
	refs, err := scanProxyRefs(ctx, orm, dead)
	if err != nil {
		return 0, err
	}
	moved := 0
	left := map[int]int{}     // 死代理 id → 被迁走的引用数
	given := map[string]int{} // 替补 host → 接手的引用数
	for _, r := range refs {
		var spec channels.Spec
		if json.Unmarshal(r.Spec, &spec) != nil {
			continue // spec 非法：跳过，别把渠道改坏
		}
		changed := false
		swap := map[string]string{} // 死代理 URL → 替补 URL（审计留档）
		for _, d := range dead {
			old := d.URL()
			if !strings.Contains(spec.Extra.Setting, old) {
				continue // 引用的是用户自己填的同 host 行（格式不同），不碰
			}
			newURL := alive[randInt(len(alive))]
			spec.Extra.Setting = strings.ReplaceAll(spec.Extra.Setting, old, newURL)
			swap[old] = newURL
			changed = true
		}
		if !changed {
			continue
		}
		if !commitProxyChange(ctx, orm, r.Id, spec, "proxy.replace", audit.Detail{"replace": swap}) {
			continue
		}
		moved++
		for old, newURL := range swap {
			for _, d := range dead {
				if d.URL() == old {
					left[d.Id]++
					break
				}
			}
			given[proxyHost(newURL)]++
		}
	}
	countMoved(ctx, orm, left, given)
	return moved, nil
}

// countMoved keeps assigned_count saying what it says — how many channels
// each proxy was handed. A channel moved off a dead proxy is no longer that
// proxy's load and is now its stand-in's. Left as they were, the
// least-assigned-first picker (channels.assignPoolProxy) keeps favouring
// the stand-ins, which already carry the moved channels, and shies away
// from the dead proxy for good once it is back. A dead proxy never has
// fewer than 0: channels older than the counter can leave it more refs
// than it was ever counted. The dead row may already be gone (Remove
// deletes first): then only the stand-ins are counted.
func countMoved(ctx context.Context, orm *gorm.DB, left map[int]int, given map[string]int) {
	for id, n := range left {
		if err := orm.WithContext(ctx).Model(&models.ProxyPoolItem{}).Where("id = ?", id).
			UpdateColumn("assigned_count", gorm.Expr(
				"CASE WHEN assigned_count >= ? THEN assigned_count - ? ELSE 0 END", n, n)).Error; err != nil {
			log.Printf("proxy replace: recount dead proxy %d: %v", id, err)
		}
	}
	for host, n := range given {
		if host == "" {
			continue
		}
		if err := orm.WithContext(ctx).Model(&models.ProxyPoolItem{}).Where("host = ?", host).
			UpdateColumn("assigned_count", gorm.Expr("assigned_count + ?", n)).Error; err != nil {
			log.Printf("proxy replace: recount stand-in %s: %v", host, err)
		}
	}
}

// proxyHost is the pool's dedupe key of a proxy URL ("" when it does not
// parse — nothing is counted then).
func proxyHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// ClearProxyRefs 把引用 dead（spec 的 setting 里 proxy 恰为该行完整 URL）
// 的渠道的出口代理清空——渠道改为直连。删除代理且池内没有可用替补时走
// 这条：代理行已硬删，引用留着只会一直拨错，直连好过守着死引用。发现规
// 则与收尾（改 spec、标 config_dirty、reconcile 补推、审计留档）与迁移
// 同一套；心跳判死不走这条（死代理可能恢复，渠道留在原地等自愈）。
func ClearProxyRefs(ctx context.Context, orm *gorm.DB, dead []models.ProxyPoolItem) (int, error) {
	if len(dead) == 0 {
		return 0, nil
	}
	refs, err := scanProxyRefs(ctx, orm, dead)
	if err != nil {
		return 0, err
	}
	cleared := 0
	for _, r := range refs {
		var spec channels.Spec
		if json.Unmarshal(r.Spec, &spec) != nil {
			continue // spec 非法：跳过，别把渠道改坏
		}
		removed := map[string]bool{} // 被清空的死代理 URL（审计留档）
		changed := false
		for _, d := range dead {
			old := d.URL()
			next, hit := channels.SettingWithoutProxy(spec.Extra.Setting, old)
			if !hit {
				continue // 引用的是用户自己填的其他行，不碰
			}
			spec.Extra.Setting = next
			removed[old] = true
			changed = true
		}
		if !changed {
			continue
		}
		if !commitProxyChange(ctx, orm, r.Id, spec, "proxy.clear", audit.Detail{"cleared": removed}) {
			continue
		}
		cleared++
	}
	return cleared, nil
}

// proxyRef 一条命中行：渠道 id + 当前 spec（原样 JSON，改动由调用方做）。
type proxyRef struct {
	Id   int
	Spec json.RawMessage
}

// scanProxyRefs 单轮扫描 spec 里疑似引用了 dead 任一代理的渠道：host 用
// OR 并进一个 WHERE（代价与死代理个数无关），deleted_at = 0。host 只是
// 粗筛，完整 URL 的核对在调用方逐条做。
func scanProxyRefs(ctx context.Context, orm *gorm.DB, dead []models.ProxyPoolItem) ([]proxyRef, error) {
	likes := make([]string, 0, len(dead))
	args := make([]any, 0, len(dead))
	for _, d := range dead {
		likes = append(likes, "CAST(spec AS CHAR) LIKE ?")
		args = append(args, "%"+d.Host+"%")
	}
	var refs []proxyRef
	if err := orm.WithContext(ctx).Table("nasub_channel").
		Select("id, spec").
		Where("deleted_at = 0 AND ("+strings.Join(likes, " OR ")+")", args...).
		Scan(&refs).Error; err != nil {
		return nil, err
	}
	return refs, nil
}

// commitProxyChange 落一条渠道的代理改动：改 spec、标 config_dirty（意图
// 先行——worker reconcile 用 SetKey patch 把新 setting 补推到站点，不带
// key）、审计留档。返回是否成功（失败只记日志，单条失败不挡其余）。
func commitProxyChange(ctx context.Context, orm *gorm.DB, channelID int, spec channels.Spec, action string, detail audit.Detail) bool {
	raw, err := json.Marshal(spec)
	if err != nil {
		return false
	}
	if err := channels.UpdateChannelEdit(ctx, orm, channelID, raw, 0); err != nil {
		log.Printf("proxy change: update channel %d: %v", channelID, err)
		return false
	}
	if err := channels.MarkDirty(ctx, orm, channelID, nil, false, true, false); err != nil {
		log.Printf("proxy change: mark dirty %d: %v", channelID, err)
	}
	_ = audit.Write(ctx, orm, audit.Record{ActorID: 0, ActorName: "system", Action: action,
		Target: "channel", TargetID: itoa(channelID), Success: true,
		Detail: detail})
	return true
}

// randInt 返回 [0, n) 的随机数（crypto/rand；n ≤ 1 恒 0）。
func randInt(n int) int {
	if n <= 1 {
		return 0
	}
	v, _ := rand.Int(rand.Reader, big.NewInt(int64(n)))
	return int(v.Int64())
}

// parseProxyItem 校验并拆解一条代理 URL（http/https/socks5/socks5h；host
// 必填；凭据可选），返回待落库的行。规则与 newapi.WithProxy 一致——池子的
// 消费方就是那套拨号，这里先拦下将来拨不了的行。
func parseProxyItem(item dto.ProxyPoolAddItem) (*models.ProxyPoolItem, error) {
	raw := strings.TrimSpace(item.Url)
	if raw == "" {
		return nil, ValidationError{errors.New("地址为空")}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, u.Scheme) {
		return nil, ValidationError{errors.New("地址须为 http(s):// 或 socks5(h)://host:port（可含账号密码）")}
	}
	label := strings.TrimSpace(item.Label)
	if utf8.RuneCountInString(label) > 40 {
		return nil, ValidationError{errors.New("备注不能超过 40 个字符")}
	}
	return &models.ProxyPoolItem{
		Label: label, Scheme: u.Scheme, Host: u.Host,
		Username: u.User.Username(), Password: proxyPassword(u),
	}, nil
}

// forbiddenProxyHost SSRF 硬化：host 是字面 IP 时直接判私网/回环/链路本地/
// 未指定；是「localhost」直接拒。域名形态不做 DNS 解析校验（解析型内网
// 地址由心跳判活兜底——内网域名拨不出公网目标，自然标 dead），保持校验
// 纯函数、可单测、无网络往返。
func forbiddenProxyHost(host string) (string, bool) {
	h := host
	if nh, _, err := net.SplitHostPort(host); err == nil {
		h = nh
	}
	if strings.EqualFold(h, "localhost") {
		return "loopback", true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return "", false
	}
	switch {
	case ip.IsLoopback():
		return "loopback（" + ip.String() + "）", true
	case ip.IsPrivate():
		return "private（" + ip.String() + "）", true
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast():
		return "link-local（" + ip.String() + "）", true
	case ip.IsUnspecified():
		return "unspecified（" + ip.String() + "）", true
	}
	return "", false
}

// proxyPassword 取 URL 里的密码（Set 与无密码都归空串）。
func proxyPassword(u *url.URL) string {
	if u.User == nil {
		return ""
	}
	p, _ := u.User.Password()
	return p
}
