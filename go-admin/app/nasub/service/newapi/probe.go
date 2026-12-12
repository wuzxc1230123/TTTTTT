// probe.go is the all-interface probe face of the client（「测试连接」按钮
// 的数据源）。按**降级组**探测：每个能力组的接口按「主 → 备胎」逐个打，
// 组内主挂但备胎通 = 降级（warn），**全组不通 = fail（报错）**——组划分
// 与运行时调用侧的降级链一一对应（key_logs export→分页、site_rules 分组
// API→缓存、SiteModels API→本地目录、CreateChannel 无 id→按名找回、
// SetStatus 无变化→按 id 读回），探针逐链路验证备胎真的能接上。
// 写链路（建/改/删渠道）以「探测专用渠道」建删回环真测一遍，删不掉给
// 清理警告；其余写接口（换钥/重推）有真实数据风险，不在随手探测范围。
package newapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

// probeCallTimeout 单接口预算：复用各调用自带超时之外的统一上界，最重的
// 聚合接口（/api/data/）在探测里也 30s 封顶。
const probeCallTimeout = 30 * time.Second

// probeTotalTimeout 整轮预算：站点全面失联（每接口都拖满）时不再无限排队。
const probeTotalTimeout = 120 * time.Second

// 探测渠道的固定标记段：名称/模型/标签都带它，站点侧一眼可辨、误留也能
// 按名搜到清理。
const probeChannelMark = "nasub-probe"

// ProbeResult/ProbeGroup/ProbeReport/ProbeRowSpec 的类型定义已迁入
// service/platform（见 aliases.go 的别名）；能力组稳定键同步迁入
// platform.ProbeGroup* 常量。

// 探针行的稳定键（前端按它取 i18n 文案；新增接口在此追加）。
const (
	ProbeStatus        = "status"
	ProbeAuth          = "auth"
	ProbeLogExport     = "logExport"
	ProbeLogs          = "logs"
	ProbeChannels      = "channels"
	ProbeChannelDetail = "channelDetail"
	ProbeChannelSearch = "channelSearch"
	ProbeGroups        = "groups"
	ProbeModels        = "models"
	ProbeLogStat       = "logStat"
	ProbeQuotaData     = "quotaData"
	ProbePushCreate    = "pushCreate"
	ProbePushFind      = "pushFind"
	ProbePushUpdate    = "pushUpdate"
	ProbePushCleanup   = "pushCleanup"
)

// 降级组的稳定键（前端映射组名文案）。
const (
	ProbeGroupStatus    = "status"
	ProbeGroupAuth      = "auth"
	ProbeGroupLogRead   = "logRead"
	ProbeGroupCatalog   = "catalog"
	ProbeGroupStateRead = "stateRead"
	ProbeGroupBoard     = "board"
	ProbeGroupPushWrite = "pushWrite"
)

// probePlan 是探测的执行顺序（即骨架顺序）：异步探测启动时先按它发全
// pending 骨架，随执行逐行替换成真结果。
var probePlan = []struct{ Group, Key string }{
	{ProbeGroupStatus, ProbeStatus},
	{ProbeGroupAuth, ProbeAuth},
	{ProbeGroupLogRead, ProbeLogExport},
	{ProbeGroupLogRead, ProbeLogs},
	{ProbeGroupStateRead, ProbeChannels},
	{ProbeGroupStateRead, ProbeChannelDetail},
	{ProbeGroupStateRead, ProbeChannelSearch},
	{ProbeGroupCatalog, ProbeGroups},
	{ProbeGroupCatalog, ProbeModels},
	{ProbeGroupBoard, ProbeLogStat},
	{ProbeGroupBoard, ProbeQuotaData},
	{ProbeGroupPushWrite, ProbePushCreate},
	{ProbeGroupPushWrite, ProbePushFind},
	{ProbeGroupPushWrite, ProbePushUpdate},
	{ProbeGroupPushWrite, ProbePushCleanup},
}

// probeGroupsOptional 是「可选模块」对应的能力组（与 models.SiteModule*
// 同字面）：站点可勾选启停，探针只测启用组、运行时只调启用模块。其余组
// （status/auth/pushWrite）必要，不在勾选范围、始终探测。
var probeGroupsOptional = map[string]bool{
	ProbeGroupLogRead:   true,
	ProbeGroupStateRead: true,
	ProbeGroupBoard:     true,
	ProbeGroupCatalog:   true,
}

// probeGroupEnabled 判一组是否在本轮探测范围：必要组恒在；可选组按站点
// 模块勾选——勾了就一定调用，没勾就不进计划不调接口。modules=nil = 全开
// （存量路径与测试的缺省口径）。
func probeGroupEnabled(modules []string, group string) bool {
	if !probeGroupsOptional[group] {
		return true
	}
	return modules == nil || slices.Contains(modules, group)
}

// probePlanFor 按 modules 过滤探测计划（骨架与执行共用一份顺序）。
func probePlanFor(modules []string) []struct{ Group, Key string } {
	plan := make([]struct{ Group, Key string }, 0, len(probePlan))
	for _, p := range probePlan {
		if probeGroupEnabled(modules, p.Group) {
			plan = append(plan, p)
		}
	}
	return plan
}

// ProbeSkeleton 是异步探测的初始报告：全部行 pending，UI 立即有完整列表
// 可渲染，随轮询渐进替换成真结果。modules 过滤同 StreamProbe——未勾选组
// 不进骨架，前端列表即站点启用面。（SiteAPI 接口方法——每平台提供自己
// 的骨架行定义。）
func (c *Client) ProbeSkeleton(modules []string) *ProbeReport {
	plan := probePlanFor(modules)
	rows := make([]ProbeResult, 0, len(plan))
	for _, p := range plan {
		rows = append(rows, ProbeResult{Key: p.Key, Group: p.Group, Pending: true})
	}
	return &ProbeReport{Rows: rows}
}

// ProbeAll runs every interface the integration uses and answers the whole
// report in one go（同步入口，测试与内部用）。
func (c *Client) ProbeAll(ctx context.Context) *ProbeReport {
	return c.StreamProbe(ctx, nil, func(ProbeResult) {})
}

// StreamProbe 同步执行整轮探测，但每完成一行就经 emit 交出（异步任务的
// 数据源：服务层把 emit 接到任务快照上，轮询端看到的是渐进填充的报告）。
// modules 是站点勾选的可选模块键集：勾了的组逐行必测（勾了就一定调用），
// 未勾的组不进计划、不产生行、不调接口；nil = 全开。必要组恒测。
// 认证先行：认证没过就不打后续接口——每个失败的认证调用都是一次完整登录
// 尝试，逐个撞会把站点的登录限流（20 次/20 分钟）烧穿，一行 skipped 比十
// 行同样的错更诚实。探测窗口取「最近」小窗（日志 10 分钟、统计/聚合 24
// 小时）：探测只验证接口可用与形状，不做全量搬运。
func (c *Client) StreamProbe(ctx context.Context, modules []string, emit func(ProbeResult)) *ProbeReport {
	total, cancel := context.WithTimeout(ctx, probeTotalTimeout)
	defer cancel()

	plan := probePlanFor(modules)
	rows := make([]ProbeResult, 0, len(plan))
	// keep 落行 + 通知订阅者（异步任务用它推进轮询快照）。
	keep := func(row ProbeResult) ProbeResult {
		rows = append(rows, row)
		emit(row)
		return row
	}
	// step 包一次计时与固定文案收敛，组内成员行用它落（落行统一由调用方
	// keep：追加 + 通知订阅者）。
	step := func(group, key string, fn func(ctx context.Context) (string, bool, error)) ProbeResult {
		pctx, pcancel := context.WithTimeout(total, probeCallTimeout)
		defer pcancel()
		start := time.Now()
		detail, warn, err := fn(pctx)
		ms := time.Since(start).Milliseconds()
		if err != nil {
			return ProbeResult{Key: key, Group: group, Detail: errText(err) + rejectedSuffix(err), Ms: ms}
		}
		return ProbeResult{Key: key, Group: group, OK: true, Warn: warn, Detail: detail, Ms: ms}
	}

	// 1) 站点可达（公开接口，免凭据）：先行判定「站点本身可达」，不受凭据
	// 状态干扰；顺带取看板的换算单位与版本。
	quotaPerUnit := 0.0
	keep(step(ProbeGroupStatus, ProbeStatus, func(ctx context.Context) (string, bool, error) {
		pu, v, err := c.statusPublic(ctx)
		if err != nil {
			return "", false, err
		}
		quotaPerUnit = pu
		detail := fmt.Sprintf("版本 %s", v)
		if pu > 0 {
			detail += fmt.Sprintf("，%.0f 配额/美元", pu)
		}
		return detail, false, nil
	}))

	// 2) 认证链（复用 → 刷新 → 完整登录；token 站点直接组好 Bearer）。
	authOK := true
	authRow := keep(step(ProbeGroupAuth, ProbeAuth, func(ctx context.Context) (string, bool, error) {
		if _, err := c.authHeader(ctx); err != nil {
			return "", false, err
		}
		if c.loginMode {
			return "登录会话可用（复用/续期成功）", false, nil
		}
		return "Bearer 令牌可用", false, nil
	}))
	if !authRow.OK {
		authOK = false
	}

	// 认证未过：后续组全部标 skipped（带同一原因），不再逐个撞登录——
	// 只对启用组落行，未勾选组不进报告。
	if !authOK {
		reason := authRow.Detail
		emitted := make(map[string]bool, len(plan))
		for _, p := range plan {
			if p.Group == ProbeGroupStatus || p.Group == ProbeGroupAuth || emitted[p.Group] {
				continue
			}
			emitted[p.Group] = true
			for _, sk := range skippedRows(p.Group, reason) {
				keep(sk)
			}
		}
		return &ProbeReport{Rows: rows, Groups: verdictsFor(modules, rows)}
	}

	// 3) 日志读取组：导出流（主）→ 分页清单（备）。运行时同步就是这条
	// 链（key_logs StreamLogs → ErrExportUnsupported → syncByPages），
	// 备胎缺席在运行时是常态，探针先把备胎真测通。
	now := time.Now().Unix()
	if probeGroupEnabled(modules, ProbeGroupLogRead) {
		keep(step(ProbeGroupLogRead, ProbeLogExport, func(ctx context.Context) (string, bool, error) {
			stat, err := c.StreamLogs(ctx, now-600, now, func(LogRow) error { return nil })
			if errors.Is(err, ErrExportUnsupported) {
				return "站点未提供导出接口，由日志清单接棒", true, nil
			}
			if err != nil {
				return "", false, err
			}
			return fmt.Sprintf("导出通道可用，窗口内 %d 行", stat.Lines), false, nil
		}))
		keep(step(ProbeGroupLogRead, ProbeLogs, func(ctx context.Context) (string, bool, error) {
			rws, n, err := c.LogPage(ctx, LogQuery{Start: now - 600, End: now, Page: 1, PageSize: 10})
			if err != nil {
				return "", false, err
			}
			if n < 0 {
				return fmt.Sprintf("清单可读，窗口内 %d 行（站点未报总数）", len(rws)), false, nil
			}
			return fmt.Sprintf("窗口内 %d 行（共 %d）", len(rws), n), false, nil
		}))
	}

	// 4) 渠道管理面组：清单（主，同步回读翻站）→ 明细（备，状态对账按 id
	// 读回）→ 搜索（备，推送无 id 响应的按名找回）。清单顺手给出首条渠道
	// id 供明细探。
	channelID := 0
	if probeGroupEnabled(modules, ProbeGroupStateRead) {
		keep(step(ProbeGroupStateRead, ProbeChannels, func(ctx context.Context) (string, bool, error) {
			rws, n, err := c.ChannelPage(ctx, 1, 10)
			if err != nil {
				return "", false, err
			}
			if len(rws) > 0 {
				channelID = rws[0].ID
			}
			if n < 0 {
				return fmt.Sprintf("清单可读（站点未报总数，本页 %d 行）", len(rws)), false, nil
			}
			return fmt.Sprintf("共 %d 条渠道", n), false, nil
		}))
		if channelID == 0 {
			keep(ProbeResult{Key: ProbeChannelDetail, Group: ProbeGroupStateRead,
				Skipped: true, Detail: "站点暂无渠道，无 id 可探（回读时按需使用）"})
		} else {
			keep(step(ProbeGroupStateRead, ProbeChannelDetail,
				func(ctx context.Context) (string, bool, error) {
					ch, err := c.Channel(ctx, channelID)
					if err != nil {
						return "", false, err
					}
					return fmt.Sprintf("渠道 %d（%s）可读，status=%d", ch.ID, ch.Name, ch.Status), false, nil
				}))
		}
		keep(step(ProbeGroupStateRead, ProbeChannelSearch, func(ctx context.Context) (string, bool, error) {
			_, hit, err := c.FindChannelByName(ctx, fmt.Sprintf("%s-%d", probeChannelMark, time.Now().UnixNano()))
			if err != nil {
				return "", false, err
			}
			if hit {
				return "接口可达（意外命中同名词，请检查）", true, nil
			}
			return "接口可达（0 命中）", false, nil
		}))
	}

	// 5) 推送目录组：分组（主，API；运行时备胎是站点行缓存 groups_json）
	// 与可用模型（主，API；运行时备胎是本地模型目录）。
	groups := []string(nil)
	if probeGroupEnabled(modules, ProbeGroupCatalog) {
		keep(step(ProbeGroupCatalog, ProbeGroups, func(ctx context.Context) (string, bool, error) {
			gs, err := c.groupsUsable(ctx)
			if err != nil {
				return "", false, err
			}
			groups = gs
			return fmt.Sprintf("%d 个分组（账号可用）", len(gs)), false, nil
		}))
		keep(step(ProbeGroupCatalog, ProbeModels, func(ctx context.Context) (string, bool, error) {
			ms, err := c.UserModels(ctx)
			if err != nil {
				return "", false, err
			}
			return fmt.Sprintf("%d 个模型", len(ms)), false, nil
		}))
	}

	// 6) 看板统计组（互补成员，不是备胎关系）：log/stat 的每站 quota/rpm/tpm
	// 与 /api/data/ 的 29 天序列；任一缺席看板缺一块，全挂看板没数据。
	if probeGroupEnabled(modules, ProbeGroupBoard) {
		keep(step(ProbeGroupBoard, ProbeLogStat, func(ctx context.Context) (string, bool, error) {
			s, err := c.SiteStat(ctx, LogQuery{Start: now - 86400, End: now})
			if err != nil {
				return "", false, err
			}
			if quotaPerUnit > 0 {
				return fmt.Sprintf("24h 消耗 $%.4f，rpm %d，tpm %d",
					float64(s.Quota)/quotaPerUnit, s.Rpm, s.Tpm), false, nil
			}
			return fmt.Sprintf("rpm %d，tpm %d，quota %d", s.Rpm, s.Tpm, s.Quota), false, nil
		}))
		keep(step(ProbeGroupBoard, ProbeQuotaData, func(ctx context.Context) (string, bool, error) {
			rws, err := c.QuotaData(ctx, now-86400, now)
			if err != nil {
				return "", false, err
			}
			return fmt.Sprintf("%d 行聚合", len(rws)), false, nil
		}))
	}

	// 7) 推送写链路组：删除权限预检 → 建探测专用渠道 → 按名找回 → 停用 →
	// 删除并复核，全程用 probeChannelMark 标记段，删不掉带清理指引。这是
	// 推送 worker 的真实闭环，全组不通 = 该站点收不了推送（报错）。
	for _, row := range c.probePushWrite(total, groups) {
		keep(row)
	}

	return &ProbeReport{Rows: rows, Groups: verdictsFor(modules, rows)}
}

// probePushWrite 跑一遍推送写闭环。createdID 在任何后续步骤失败时都尽力
// 删除（探针不该往站点留垃圾）。
func (c *Client) probePushWrite(ctx context.Context, groups []string) []ProbeResult {
	name := fmt.Sprintf("%s-%d", probeChannelMark, time.Now().UnixNano())
	// 建渠道用 default（最普适）：降级来源的可用分组里有组合组（如
	// Combo_vt_gemini），对渠道可见性校验可能不可见，排序第一个不可靠。
	group := "default"
	for _, g := range groups {
		if g == "default" {
			break
		}
	}
	if len(groups) > 0 && !slices.Contains(groups, "default") {
		group = groups[0]
	}
	createdID := 0
	create := func(ctx context.Context) (string, bool, error) {
		ids, err := c.CreateChannel(ctx, CreateRequest{
			Mode: "single",
			Channel: ChannelInput{
				ChannelType: "openai", Key: "sk-" + probeChannelMark, Name: name,
				Models: probeChannelMark + "-model", Group: group, Status: 1,
				Remark: "平台全接口探针的一次性探测渠道",
				Extra:  Extra{Tag: probeChannelMark},
			},
		})
		if err != nil {
			return "", false, err
		}
		if len(ids) == 0 {
			// 站点没回 id：按名找回兜底（与推送 worker 同一条降级链）
			id, found, ferr := c.FindChannelByName(ctx, name)
			if ferr != nil {
				return "", false, fmt.Errorf("create ok but id-less and find-back failed: %w", ferr)
			}
			if !found {
				return "", false, fmt.Errorf("create ok but id-less and not found by name")
			}
			createdID = id
			return "已创建（站点未回 id，按名找回接棒）", false, nil
		}
		createdID = ids[0]
		return fmt.Sprintf("已创建渠道 %d（type=1，标记 %s）", createdID, probeChannelMark), false, nil
	}
	find := func(ctx context.Context) (string, bool, error) {
		id, hit, err := c.FindChannelByName(ctx, name)
		if err != nil {
			return "", false, err
		}
		if !hit {
			return "", false, fmt.Errorf("created channel not found by name")
		}
		if createdID != 0 && id != createdID {
			return "", false, fmt.Errorf("find-back hit id %d, want %d", id, createdID)
		}
		createdID = id
		return fmt.Sprintf("按名找回命中渠道 %d", id), false, nil
	}
	// cleanup 是探测自身的收尾（不是业务接口的测试项）：把刚建的探测渠道
	// 删掉、不留垃圾。删不掉（如站点禁止供应商删渠道）不算接口故障——标
	// warn 给手动清理指引。项目业务当前不使用渠道停用/删除（2026-12-11
	// 确认），SetStatus/DeleteChannel 不在探测范围。
	cleanup := func(ctx context.Context) (string, bool, error) {
		if createdID == 0 {
			return "建渠道未成功，无渠道可清理", true, nil
		}
		if err := c.DeleteChannel(ctx, createdID); err != nil {
			var rej *Rejected
			if errors.As(err, &rej) && rej.Message != "" {
				return fmt.Sprintf("渠道 %d 残留（%s），请站点 UI 手动清理：按名称 %q 搜 %s",
					createdID, MaskKeys(rej.Message), name, probeChannelMark), true, nil
			}
			return fmt.Sprintf("清理失败：渠道 %d 残留，请站点 UI 手动清理：按名称 %q 搜 %s",
				createdID, name, probeChannelMark), true, nil
		}
		return "探测渠道已清理（0 残留）", false, nil
	}
	// update 覆盖 worker「配置重推 + 换钥」两条真实调用形态：UpdateChannel
	// 同值写（models/priority）与 SetKey 的 key 轮换写（假 key 互转，不承载
	// 真实密钥）。部分站点 fork 对该路由有独立校验（如「名称不可修改」），
	// 通道可用与否在这里如实验证——换钥/重推能不能走，探测即答案。
	update := func(ctx context.Context) (string, bool, error) {
		if err := c.UpdateChannel(ctx, createdID, name, probeChannelMark+"-model", nil); err != nil {
			return "", false, err
		}
		if err := c.SetKey(ctx, createdID, "sk-"+probeChannelMark+"-rotated", name,
			probeChannelMark+"-model", probeChannelMark); err != nil {
			return "配置重推可用，换钥（key 更新）被站点拒绝", false, fmt.Errorf("setkey: %w", err)
		}
		return "改渠道可用（重推 + 换钥通道）", false, nil
	}

	stepOf := func(key string, fn func(ctx context.Context) (string, bool, error)) ProbeResult {
		return probeStep(ctx, ProbeGroupPushWrite, key, fn)
	}
	// 推送链路只测项目在用的能力：建渠道 + 按名找回 + 改渠道（重推/换钥
	// 通道）；清理是探测自身的收尾（删不掉给指引，不算接口故障）。建渠道
	// 失败时后续步骤无从谈起，标 skipped（组裁决据此给 fail）。
	createRow := stepOf(ProbePushCreate, create)
	rows := []ProbeResult{createRow}
	if createRow.OK {
		rows = append(rows,
			stepOf(ProbePushFind, find),
			stepOf(ProbePushUpdate, update),
			stepOf(ProbePushCleanup, cleanup),
		)
	} else {
		rows = append(rows,
			ProbeResult{Key: ProbePushFind, Group: ProbeGroupPushWrite,
				Skipped: true, Detail: "建渠道未成功，后续步骤跳过"},
			ProbeResult{Key: ProbePushUpdate, Group: ProbeGroupPushWrite,
				Skipped: true, Detail: "建渠道未成功，后续步骤跳过"},
			ProbeResult{Key: ProbePushCleanup, Group: ProbeGroupPushWrite,
				Skipped: true, Detail: "建渠道未成功，无渠道可清理"},
		)
	}
	return rows
}

// probeStep 是 step 的独立版（写链路组单独构造行时用）：计时 + 固定文案，
// 失败文案可带清理指引后缀。
func probeStep(ctx context.Context, group, key string, fn func(ctx context.Context) (string, bool, error)) ProbeResult {
	pctx, cancel := context.WithTimeout(ctx, probeCallTimeout)
	defer cancel()
	start := time.Now()
	detail, warn, err := fn(pctx)
	ms := time.Since(start).Milliseconds()
	if err != nil {
		return ProbeResult{Key: key, Group: group, Detail: errText(err) + rejectedSuffix(err), Ms: ms}
	}
	return ProbeResult{Key: key, Group: group, OK: true, Warn: warn, Detail: detail, Ms: ms}
}

// rejectedSuffix 把站点自己的业务拒绝理由（打码后）并进失败详情——探针
// 是管理员面，站点给的具体理由（如「供应商账号不能删/停渠道，请联系站点
// 平台管理员」）正是处置指引的关键；密钥等敏感内容经 MaskKeys 打码。
func rejectedSuffix(err error) string {
	var rej *Rejected
	if errors.As(err, &rej) && rej.Message != "" {
		return "（站点答复：" + MaskKeys(rej.Message) + "）"
	}
	return ""
}

// skippedRows 认证未过时，一组的行整体标 skipped。
func skippedRows(group, reason string) []ProbeResult {
	keys := map[string][]string{
		ProbeGroupLogRead:   {ProbeLogExport, ProbeLogs},
		ProbeGroupCatalog:   {ProbeGroups, ProbeModels},
		ProbeGroupStateRead: {ProbeChannels, ProbeChannelDetail, ProbeChannelSearch},
		ProbeGroupBoard:     {ProbeLogStat, ProbeQuotaData},
		ProbeGroupPushWrite: {ProbePushCreate, ProbePushFind, ProbePushUpdate, ProbePushCleanup},
	}[group]
	rows := make([]ProbeResult, 0, len(keys))
	for _, k := range keys {
		rows = append(rows, ProbeResult{Key: k, Group: group, Skipped: true, Detail: reason})
	}
	return rows
}

// verdictsFor 逐组裁决（只裁启用组——未勾选组不进计划也不进裁决，前端
// 组徽章即站点启用面）：平台无关框架在 platform.Verdicts，这里传入 newapi
// 平台声明的能力组顺序经 modules 过滤后的子集。
func verdictsFor(modules []string, rows []ProbeResult) []ProbeGroup {
	keys := make([]string, 0, len(probeGroupKeys))
	for _, g := range probeGroupKeys {
		if probeGroupEnabled(modules, g) {
			keys = append(keys, g)
		}
	}
	return Verdicts(keys, rows)
}

// joinKeys 已随裁决框架迁入 service/platform（platform 内部使用）。

// statusPublic 拉公开的 /api/status（免凭据）：客户端的 SiteStatus 走认证
// 通道，而 /api/status 是公开端点——探测先行判定「站点本身可达」时不应被
// 凭据状态干扰。信封形状与 SiteStatus 同源。
func (c *Client) statusPublic(ctx context.Context) (quotaPerUnit float64, version string, err error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/status", nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("new-api GET /api/status: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return 0, "", &StatusError{Method: http.MethodGet, Path: "/api/status", Status: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, "", fmt.Errorf("new-api GET /api/status: read body: %w", err)
	}
	var env struct {
		Success bool `json:"success"`
		Data    struct {
			QuotaPerUnit float64 `json:"quota_per_unit"`
			Version      string  `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, "", fmt.Errorf("new-api GET /api/status: unexpected data: %w", err)
	}
	if !env.Success {
		return 0, "", &Rejected{Method: http.MethodGet, Path: "/api/status", Message: "status endpoint refused"}
	}
	return env.Data.QuotaPerUnit, env.Data.Version, nil
}

// errText 把探测失败收敛成固定文案（不引用站点响应/URL）：与 service 层
// probeFail 同一口径的包内版——service 不能反向被本包引用。
func errText(err error) string {
	switch {
	case errors.Is(err, ErrTwoFactor):
		return "该账号开启了两步验证，账号密码无法对接"
	case errors.Is(err, context.DeadlineExceeded):
		return "站点响应超时"
	}
	var backoff *LoginBackoffError
	if errors.As(err, &backoff) {
		return "站点登录会话数达上限"
	}
	var rl *RateLimitedError
	if errors.As(err, &rl) {
		return "站点限流"
	}
	var lre *LoginRejectedError
	if errors.As(err, &lre) {
		return "凭据未通过站点验证（令牌无效或账号密码错误）"
	}
	var rej *Rejected
	if errors.As(err, &rej) {
		return "凭据未通过站点验证（权限不足或接口被站点拒绝）"
	}
	var se *StatusError
	if errors.As(err, &se) && se.Status == http.StatusNotFound {
		return "站点未提供该接口（版本过旧）"
	}
	if errors.As(err, &se) {
		return "站点返回错误状态"
	}
	return "站点不可达或地址有误"
}
