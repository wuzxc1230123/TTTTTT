package channels

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

const (
	maxKeyBytes = 64 << 10
	typeCodex   = 57
	typeAzure   = 3
	typeVertex  = 41
)

// CreateRequest is the body of a channel submission; anything else in it is
// ignored. UserID counts for admins only (a key on behalf of one of their
// suppliers). TemplateID 0 means none was chosen. The channel always uses its
// template's base URL — BaseURL in a submission is ignored for every caller
// (an address the operator did not choose is an attack surface). Label is the
// supplier-chosen 标识 the pushed name is generated from; the name itself is
// no longer the caller's. Extra holds the new-api fields the type needs —
// Azure's default API version (other) and Vertex AI's key format / project id
// (settings) and deployment region (other) — validated by ParseExtra.
type CreateRequest struct {
	Type  int    `json:"type"`
	Label string `json:"label"`
	// Proxy is the supplier's relay egress (socks5/socks5h/http/https), one
	// line per channel: a single line is shared by the whole submission, one
	// line per key maps line to channel. It rides the channel's new-api
	// setting — never the base_url (SSRF 红线不变).
	Proxy          string          `json:"proxy"`
	RpmLimit       int             `json:"rpm_limit"`
	RpmRampMinutes int             `json:"rpm_ramp_minutes"`
	Key            string          `json:"key"`
	Mode           string          `json:"mode"`
	MultiKeyMode   string          `json:"multi_key_mode"`
	UserID         int64           `json:"user_id"`
	Models         string          `json:"models"`
	TemplateID     int64           `json:"template_id"`
	BaseURL        string          `json:"base_url"`
	Extra          json.RawMessage `json:"extra"`
}

func errf(status int, format string, args ...any) error {
	return &connection.Error{Status: status, Msg: fmt.Sprintf(format, args...)}
}

// validLabel trims and checks a channel 标识: 1-40 characters, no control
// characters. Empty is allowed — Create fills it with an auto- label, so a
// supplier never has to invent one (the batch shares it, which makes it the
// batch key in the grouped view). The pushed name appends 21 more (17-digit
// timestamp + 4 random), well inside new-api's 128.
func validLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", nil
	}
	n := utf8.RuneCountInString(label)
	if n > 40 || !utf8.ValidString(label) || strings.ContainsFunc(label, unicode.IsControl) {
		return "", errf(http.StatusBadRequest, "渠道标识须为 1–40 个字符且不含控制字符")
	}
	return label, nil
}

// autoLabel replaces a blank 标识: auto-YYYYMMDD-HHMMSS-xxxx. The four random
// chars (PushName's alphabet) keep two submissions in the same second apart;
// the pushed name stays unique regardless, so no uniqueness is claimed here.
func autoLabel() string {
	now := time.Now()
	suffix := make([]byte, 4)
	for i := range suffix {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(nameAlphabet))))
		suffix[i] = nameAlphabet[n.Int64()]
	}
	return fmt.Sprintf("auto-%s-%s", now.Format("20060102-150405"), string(suffix))
}

// dedupKeys drops later duplicates, keeping order and the first occurrence,
// and reports how many lines went. Only the current batch: across batches a
// repeat is its own channel (the label rule).
func dedupKeys(keys []string) ([]string, int) {
	before := len(keys)
	seen := make(map[string]struct{}, before)
	out := slices.DeleteFunc(keys, func(k string) bool {
		if _, ok := seen[k]; ok {
			return true
		}
		seen[k] = struct{}{}
		return false
	})
	return out, before - len(out)
}

// CleanKey trims every line and drops the empty ones, in every mode: a pasted
// trailing newline would otherwise make a key that always fails upstream.
func CleanKey(raw string) string {
	var lines []string
	for line := range strings.Lines(raw) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// ValidURL is the format check for a base URL set in a template, which may
// point at http and internal hosts. Credentials are refused: the URL ends up
// in the audit log.
func ValidURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

// checkMode also refuses what new-api would accept but cannot work: several
// plain keys stored as one key, or a Codex JSON key split into lines.
func checkMode(req CreateRequest, key string) error {
	switch req.Mode {
	case "single":
		if strings.Contains(key, "\n") && !strings.HasPrefix(key, "{") && !strings.HasPrefix(key, "[") {
			return errf(http.StatusBadRequest, "单个添加只能填一个密钥，多个密钥请选择批量添加或多密钥聚合")
		}
		return nil
	case "batch", "multi_to_single":
		if req.Type == typeCodex {
			return errf(http.StatusBadRequest, "Codex 渠道只支持单个添加")
		}
		if req.Mode == "multi_to_single" && req.MultiKeyMode != "" && req.MultiKeyMode != "random" && req.MultiKeyMode != "polling" {
			return errf(http.StatusBadRequest, "multi_key_mode 只能为 random 或 polling")
		}
		return nil
	}
	return errf(http.StatusBadRequest, "mode 只能为 single、batch 或 multi_to_single")
}

// ModelList splits a comma-separated model list, trimmed and without repeats.
func ModelList(models string) []string {
	var out []string
	for m := range strings.SplitSeq(models, ",") {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// pickModels checks that requested names at least one model of the template and
// no other, and returns them in the template's order.
func pickModels(template, requested string) (string, error) {
	allowed, want := ModelList(template), ModelList(requested)
	if len(want) == 0 {
		return "", errf(http.StatusBadRequest, "至少选择一个模型")
	}
	for _, m := range want {
		if !slices.Contains(allowed, m) {
			return "", errf(http.StatusBadRequest, "模型 %s 不在可选范围内", m)
		}
	}
	allowed = slices.DeleteFunc(allowed, func(m string) bool { return !slices.Contains(want, m) })
	return strings.Join(allowed, ","), nil
}

// pickTemplate applies the caller's choice among the enabled templates of a
// type. A type with only one needs no choice.
func pickTemplate(enabled []Template, id int64) (Template, error) {
	switch {
	case len(enabled) == 0:
		return Template{}, errf(http.StatusBadRequest, "该类型未开放")
	case id != 0:
		i := slices.IndexFunc(enabled, func(t Template) bool { return t.ID == id })
		if i < 0 {
			return Template{}, errf(http.StatusBadRequest, "所选模板已停用或不属于该类型，请重新选择")
		}
		return enabled[i], nil
	case len(enabled) > 1:
		return Template{}, errf(http.StatusBadRequest, "该类型有多个模板，请选择一个")
	}
	return enabled[0], nil
}

// intersectModels keeps the requested names that are also in the template's
// own list, in the template's order — pickModels' ordering rule, but names
// the template lacks simply don't match this template instead of failing it.
// Empty answer = this template is not a match.
func intersectModels(templateModels string, want []string) string {
	allowed := ModelList(templateModels)
	kept := slices.DeleteFunc(slices.Clone(allowed), func(m string) bool { return !slices.Contains(want, m) })
	return strings.Join(kept, ",")
}

// applyTemplateExtra merges the template's new-api passthrough baseline under
// the caller's own extra: the caller's value wins, the template fills what
// the caller left out. The baseline carries no setting/settings/base_url, so
// nothing here can touch the key-format or the address rules.
func applyTemplateExtra(extra newapi.Extra, tpl Template) newapi.Extra {
	if tpl.Extra == nil {
		return extra
	}
	t := tpl.Extra
	if strings.TrimSpace(extra.Other) == "" {
		extra.Other = t.Other
	}
	if extra.ModelMapping == "" {
		extra.ModelMapping = t.ModelMapping
	}
	if extra.StatusCodeMapping == "" {
		extra.StatusCodeMapping = t.StatusCodeMapping
	}
	if extra.HeaderOverride == "" {
		extra.HeaderOverride = t.HeaderOverride
	}
	if extra.ParamOverride == "" {
		extra.ParamOverride = t.ParamOverride
	}
	if extra.AutoBan == nil {
		extra.AutoBan = t.AutoBan
	}
	if extra.Tag == "" {
		extra.Tag = t.Tag
	}
	if extra.OpenAIOrganization == "" {
		extra.OpenAIOrganization = t.OpenAIOrganization
	}
	return extra
}

// settings decides the channel's fields and template. A chosen template
// (TemplateID) decides its own type; without one the type must have exactly
// one enabled template. Only the models, as a subset of the template's own,
// are the caller's; so is Extra (Azure's API version, Vertex AI's key format
// and region) — the template's extra baseline is merged under it, so the
// operator can own model mappings and request overrides once per template
// while a submission can still override any of them. The channel's upstream
// address is the template's, for every caller — a submission cannot name
// one, whatever the role: an address the operator did not choose is an
// attack surface (SSRF toward hosts new-api would then call). No models
// means all. The test model is the template's own when it survives the
// selection, else the first of it — new-api's scheduled test would otherwise
// go on testing a model the channel gave up.
func settings(ctx context.Context, orm *gorm.DB, req CreateRequest) (newapi.ChannelInput, Template, relayPolicy, error) {
	var ch newapi.ChannelInput
	var enabled []Template
	var err error
	if req.TemplateID != 0 {
		enabled, err = ListTemplates(ctx, orm, true)
	} else {
		enabled, err = EnabledTemplates(ctx, orm, req.Type)
	}
	if err != nil {
		return ch, Template{}, relayPolicy{}, err
	}
	tpl, err := pickTemplate(enabled, req.TemplateID)
	if err != nil {
		return ch, tpl, relayPolicy{}, err
	}
	extra, err := newapi.ParseExtra(req.Extra)
	if err != nil {
		return ch, tpl, relayPolicy{}, errf(http.StatusBadRequest, "%s", err) // 客户端的 extra 问题，按 400 报
	}
	// 代理与 RPM 走请求的专用字段，由服务端组合进 new-api 的 setting——
	// 与 base_url 同一治理口径：客户端不直接写 relay 出口配置。
	if extra.Setting != "" {
		return ch, tpl, relayPolicy{}, errf(http.StatusBadRequest, "出口代理与 RPM 保护请用上号表单的专用字段（proxy / rpm），不接受 extra.setting")
	}
	policy, err := relayPolicyOf(req, tpl)
	if err != nil {
		return ch, tpl, relayPolicy{}, err
	}
	// 模板基线先垫底再过类型规则：Vertex 的区域由请求或模板任一提供即可，
	// 其余透传字段同理（请求覆盖、模板补缺）。
	extra = applyTemplateExtra(extra, tpl)
	base, err2 := extraRules(tpl.ChannelType, extra, tpl.BaseURL)
	if err2 != nil {
		return ch, tpl, relayPolicy{}, err2
	}
	extra = base.extra
	baseURL := base.baseURL
	if tpl.ChannelType == typeVertex && extra.Public().VertexKeyType == "api_key" && req.Mode != "" && req.Mode != "single" {
		return ch, tpl, relayPolicy{}, errf(http.StatusBadRequest, "Vertex AI API 密钥模式只支持单个上号")
	}
	// Vertex 的部署区域 new-api 只收 JSON 对象：裸区域（us-central1）包成
	// {"default":...}，模型映射 JSON 原样通过。
	if tpl.ChannelType == typeVertex {
		extra.Other = newapi.NormalizeVertexRegion(extra.Other)
	}
	models := strings.Join(ModelList(tpl.Models), ",")
	if strings.TrimSpace(req.Models) != "" {
		if models, err = pickModels(tpl.Models, req.Models); err != nil {
			return ch, tpl, relayPolicy{}, err
		}
	}
	selected := ModelList(models)
	if len(selected) == 0 {
		return ch, tpl, relayPolicy{}, errf(http.StatusBadRequest, "该类型未配置可用模型")
	}
	// 分组随模板（模板建时从站点分组列表选定）；地址：Azure 用 extra 里
	// 随密钥填的 endpoint，其余类型随模板（请求里的 BaseURL 一律忽略，
	// 含管理员），extra 是类型附加配置，原样透传 new-api。
	ch = newapi.ChannelInput{Type: tpl.ChannelType, BaseURL: baseURL, Models: models, Group: tpl.Group,
		Priority: tpl.Priority, Weight: tpl.Weight, Status: 1, Extra: extra}
	return ch, tpl, policy, nil
}

// Owner resolves whose the new channel is: a supplier owns theirs; an admin
// owns it themselves or gives it to a supplier in their scope. Either way the
// channel lands in the "own chain" of the supplier's admin (A6: AdminId is
// the owner's create_by, or the owner themself).
type Owner struct {
	UserID  int64 // the owner sys_user id
	AdminID int64
}

// extraOutcome is extraRules' answer: the (possibly normalized) extra and the
// effective upstream address that goes with it.
type extraOutcome struct {
	extra   newapi.Extra
	baseURL string
}

// relayPolicy is the caller's per-channel relay configuration: the egress
// proxy lines (one shared, or exactly one per key) and the RPM protection
// values (模板基线已垫底). It becomes the channel's new-api setting at push
// time — relay traffic only, never the management egress (ProxySealed).
type relayPolicy struct {
	proxyLines     []string
	rpmLimit       int
	rpmRampMinutes int
}

// relayPolicyOf validates the submission's proxy/RPM fields and lays the
// template's RPM baseline under them (the caller wins, the template fills).
func relayPolicyOf(req CreateRequest, tpl Template) (relayPolicy, error) {
	p := relayPolicy{
		proxyLines:     splitProxyLines(req.Proxy),
		rpmLimit:       req.RpmLimit,
		rpmRampMinutes: req.RpmRampMinutes,
	}
	for _, line := range p.proxyLines {
		if err := validRelayProxy(line); err != nil {
			return p, err
		}
	}
	if p.rpmLimit <= 0 && tpl.Extra != nil && tpl.Extra.RpmLimit > 0 {
		p.rpmLimit = tpl.Extra.RpmLimit
		if p.rpmRampMinutes <= 0 && tpl.Extra.RpmRampMinutes > 0 {
			p.rpmRampMinutes = tpl.Extra.RpmRampMinutes
		}
	}
	if p.rpmLimit < 0 {
		return p, errf(http.StatusBadRequest, "RPM 上限不能为负数")
	}
	if p.rpmRampMinutes < 0 || p.rpmRampMinutes > 60 {
		return p, errf(http.StatusBadRequest, "RPM 爬坡时间须在 0–60 分钟")
	}
	return p, nil
}

// proxyFor answers key i's proxy: a single line is shared by the whole
// submission, one line per key maps line to key. Caller must have checked the
// line count against the keys.
func (p relayPolicy) proxyFor(i int) string {
	if len(p.proxyLines) == 1 {
		return p.proxyLines[0]
	}
	if i < len(p.proxyLines) {
		return p.proxyLines[i]
	}
	return ""
}

// splitProxyLines trims the proxy textarea into its non-empty lines.
func splitProxyLines(raw string) []string {
	var out []string
	for line := range strings.Lines(raw) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// validRelayProxy checks one supplier proxy line against the schemes new-api's
// relay dials. Credentials are allowed: the proxy is the supplier's own
// infrastructure, and it is echoed back only to that supplier.
func validRelayProxy(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, u.Scheme) {
		return errf(http.StatusBadRequest, "代理只支持 http/https/socks5/socks5h 地址，如 socks5://user:pass@host:1080")
	}
	return nil
}

// composeSetting builds the channel's new-api `setting` JSON — the relay
// egress proxy and RPM protection, keys matching new-api's ChannelSettings
// dto. Empty when nothing is configured, so Extra.Setting stays omitted.
func composeSetting(proxy string, rpmLimit, rpmRampMinutes int) string {
	if proxy == "" && rpmLimit <= 0 && rpmRampMinutes <= 0 {
		return ""
	}
	obj := map[string]any{}
	if proxy != "" {
		obj["proxy"] = proxy
	}
	if rpmLimit > 0 {
		obj["rpm_limit"] = rpmLimit
	}
	if rpmRampMinutes > 0 {
		obj["rpm_ramp_minutes"] = rpmRampMinutes
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return "" // unreachable: scalars only
	}
	return string(raw)
}

// extraRules validates and normalizes the channel-type rules on extra — the
// one place 上号 and 修改 both run, so the two entries cannot drift:
//   - types that cannot work without other must have it (at submission the
//     template's baseline is already merged in, so other may come from the
//     template when the caller left it out);
//   - Azure's endpoint is channel-level (extra.base_url, required); every
//     other type's address stays template-governed, so a base_url there is
//     refused (SSRF: no pointing channels at hosts the operator did not
//     choose) — changing it goes through template editing;
//   - Vertex's region is wrapped into the JSON object new-api demands.
func extraRules(channelType int, extra newapi.Extra, tplBase string) (extraOutcome, error) {
	if extra.MissingOther(channelType) {
		return extraOutcome{}, errf(http.StatusBadRequest, "该渠道类型需要填写版本/区域等配置（extra.other）")
	}
	base := tplBase
	if channelType == typeAzure {
		base = strings.TrimSpace(extra.BaseURL)
		if base == "" {
			return extraOutcome{}, errf(http.StatusBadRequest, "Azure 渠道需要填写资源地址（extra.base_url）")
		}
	} else if strings.TrimSpace(extra.BaseURL) != "" {
		return extraOutcome{}, errf(http.StatusBadRequest, "该类型地址随模板下发，不接受上号时填写")
	}
	if channelType == typeVertex {
		extra.Other = newapi.NormalizeVertexRegion(extra.Other)
	}
	return extraOutcome{extra: extra, baseURL: base}, nil
}

// resolveOwner checks the caller (a sys_user id) and, for an admin submitting
// on behalf of a supplier, that the supplier is in the caller's chain: their
// own create_by, or anything for a caller that may see all data. AdminID is
// the owner's create_by, or the owner themself when nobody created them.
// 供应商（含总代）一律只能为自己上号：渠道归属自己，总代的家族经营体现在
// 视野/折扣/结算口径上，不在代上号。
func resolveOwner(ctx context.Context, orm *gorm.DB, caller int64, allData bool, requested int64) (Owner, error) {
	var n int64
	if err := orm.WithContext(ctx).Table("sys_user").Where("user_id = ?", caller).Count(&n).Error; err != nil {
		return Owner{}, err
	}
	if n == 0 {
		return Owner{}, errf(http.StatusNotFound, "用户不存在")
	}
	const profileOf = `SELECT u.create_by AS create_by,
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = u.user_id) AS profile
		FROM sys_user u WHERE u.user_id = ?`
	var me struct {
		CreateBy int
		Profile  int64
	}
	if err := orm.WithContext(ctx).Raw(profileOf, caller).Scan(&me).Error; err != nil {
		return Owner{}, err
	}
	if me.Profile > 0 { // a supplier submits only for themselves
		if requested != 0 && requested != caller {
			return Owner{}, errf(http.StatusForbidden, "供应商只能为自己上号")
		}
		admin := int64(me.CreateBy)
		if admin == 0 {
			admin = caller
		}
		return Owner{UserID: caller, AdminID: admin}, nil
	}
	if requested == 0 { // an admin's own key
		return Owner{UserID: caller, AdminID: caller}, nil
	}
	var target struct {
		CreateBy int
		Profile  int64
	}
	if err := orm.WithContext(ctx).Raw(profileOf, requested).Scan(&target).Error; err != nil {
		return Owner{}, err
	}
	if target.Profile == 0 {
		return Owner{}, errf(http.StatusBadRequest, "所选用户不是供应商")
	}
	if !allData && int64(target.CreateBy) != caller {
		return Owner{}, errf(http.StatusNotFound, "用户不存在")
	}
	admin := int64(target.CreateBy)
	if admin == 0 {
		admin = requested
	}
	return Owner{UserID: requested, AdminID: admin}, nil
}

// Created is one channel a submission made: its local id and the new-api id
// it was pushed to the pool as.
type Created struct {
	ID       int
	NewAPIID int
}

// CreateResult is what a submission produced: the channels recorded (one per
// key line), the 标识 they share (the submitted one or the generated
// auto-…), and how many duplicate lines a batch dropped. A matching
// submission (TemplateID 0) also reports its 上传主表 row and the per-template
// outcomes (Matches): one channel per hit, the intersection as its models.
type CreateResult struct {
	Channels []Created
	Label    string
	Deduped  int
	SupplyID int // 上传主表 (nasub_supply) 行；0 = 老的单模板路径
	Matches  []MatchOutcome
}

// MatchOutcome is one template a matching submission hit: the intersection
// pushed as the channel's models and where the channel landed — or why this
// template failed while its siblings went through.
type MatchOutcome struct {
	TemplateID   int64  `json:"template_id"`
	TemplateName string `json:"template_name"`
	PoolID       int64  `json:"pool_id"`
	Models       string `json:"models"`
	OK           bool   `json:"ok"`
	ChannelID    int    `json:"channel_id,omitempty"`
	NewAPIID     int    `json:"newapi_channel_id,omitempty"`
	Msg          string `json:"msg,omitempty"`
}

// maxBatchKeys caps a batch submission. The push is asynchronous: the request
// only validates and records, the worker paces the remote calls per pool, so
// the cap guards the queue and the list, not the request duration.
const maxBatchKeys = 50

// checkMatchMode narrows the modes a matching submission may use: one key, or
// an aggregated multi-key channel, per hit template — a plain batch (a
// channel per key) is the old template path's shape and is refused here.
func checkMatchMode(req CreateRequest) error {
	switch req.Mode {
	case "", "single", "multi_to_single":
		return nil
	}
	return errf(http.StatusBadRequest, "匹配上号只支持单个上传或批量上传（聚合）")
}

// shapeMatched freezes one hit template's channel shape: the request's extra
// and relay fields laid over that template's baseline, the intersection as
// the channel's models — settings() mirrored for one template of a matching
// submission. A shape error fails this template only; its siblings go on.
func shapeMatched(req CreateRequest, tpl Template, reqExtra newapi.Extra, want []string) (newapi.ChannelInput, relayPolicy, error) {
	if tpl.ChannelType == typeVertex && reqExtra.Public().VertexKeyType == "api_key" && req.Mode != "" && req.Mode != "single" {
		return newapi.ChannelInput{}, relayPolicy{}, errf(http.StatusBadRequest, "Vertex AI API 密钥模式只支持单个上号")
	}
	policy, err := relayPolicyOf(req, tpl)
	if err != nil {
		return newapi.ChannelInput{}, policy, err
	}
	// 模板基线先垫底再过类型规则：请求覆盖、模板补缺。reqExtra 按值拷贝，
	// 各命中互不串写。
	extra := applyTemplateExtra(reqExtra, tpl)
	base, err := extraRules(tpl.ChannelType, extra, tpl.BaseURL)
	if err != nil {
		return newapi.ChannelInput{}, policy, err
	}
	models := intersectModels(tpl.Models, want)
	if models == "" { // unreachable: callers only shape intersection hits
		return newapi.ChannelInput{}, policy, errf(http.StatusBadRequest, "该模板没有与所选模型相交的模型")
	}
	ch := newapi.ChannelInput{Type: tpl.ChannelType, BaseURL: base.baseURL, Models: models, Group: tpl.Group,
		Priority: tpl.Priority, Weight: tpl.Weight, Status: 1, Extra: base.extra}
	return ch, policy, nil
}

// createMatched is the matching path of a submission (TemplateID 0): 渠道分类
// and the model list are the caller's choice; every enabled template of the
// type whose model list intersects the submission's models gets one channel —
// its models are the intersection (template order), its site the template's.
// The submission's configuration is recorded once in the 上传主表
// (nasub_supply, keys never stored — 方案 B), the distributed channels hang
// under it (子表, nasub_channel.supply_id). One hit failing to shape, reach
// its pool or push never touches its siblings; the request fails outright
// only when nothing matched or everything pushed failed.
func createMatched(ctx context.Context, orm *gorm.DB, req CreateRequest, label, key string, owner Owner) (CreateResult, error) {
	if err := checkMatchMode(req); err != nil {
		return CreateResult{}, err
	}
	want := ModelList(req.Models)
	if len(want) == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "至少选择一个模型")
	}
	enabled, err := EnabledTemplates(ctx, orm, req.Type)
	if err != nil {
		return CreateResult{}, err
	}
	if len(enabled) == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "该分类未开放")
	}
	reqExtra, err := newapi.ParseExtra(req.Extra)
	if err != nil {
		return CreateResult{}, errf(http.StatusBadRequest, "%s", err) // 客户端的 extra 问题，按 400 报
	}
	if reqExtra.Setting != "" {
		return CreateResult{}, errf(http.StatusBadRequest, "出口代理与 RPM 保护请用上号表单的专用字段（proxy / rpm），不接受 extra.setting")
	}
	// 代理在匹配口径下只有共用一行：填一行 = 全部命中共用；留空 = 直连
	// （不走代理）。逐行对应的用法留在老的单模板路径。
	proxyLines := splitProxyLines(req.Proxy)
	if len(proxyLines) > 1 {
		return CreateResult{}, errf(http.StatusBadRequest, "匹配上号的代理只支持填一行（全部命中共用），留空则直连")
	}
	mode := req.Mode
	if mode == "" {
		mode = "single"
	}
	keyCount := 1
	if mode == "multi_to_single" {
		keyCount = len(strings.Split(key, "\n")) // 聚合：多行并成一把多密钥
	}

	// 第一遍逐命中定型（含站点可达性），全部完成后才开始推送：定型阶段
	// 不碰站点，推出去的渠道才需要补偿。
	pools := runtime.Pools()
	type hit struct {
		tpl    Template
		ch     newapi.ChannelInput
		policy relayPolicy
		pool   *connection.Pool
	}
	hits := make([]hit, 0, len(enabled))
	pos := make([]int, 0, len(enabled)) // hits[i] 的结果写在 matches[pos[i]]
	matches := make([]MatchOutcome, 0, len(enabled))
	for _, tpl := range enabled {
		inter := intersectModels(tpl.Models, want)
		if inter == "" { // 无交集：既非命中也非失败
			continue
		}
		pos = append(pos, len(matches))
		matches = append(matches, MatchOutcome{TemplateID: tpl.ID, TemplateName: tpl.Name,
			PoolID: tpl.PoolID, Models: inter})
		ch, policy, err := shapeMatched(req, tpl, reqExtra, want)
		if err != nil {
			matches[len(matches)-1].Msg = err.Error()
			continue
		}
		pool := pools.Get(tpl.PoolID)
		if pool == nil || pool.Reason != "" {
			matches[len(matches)-1].Msg = "站点暂时不可用，请稍后再试"
			continue
		}
		var takesNew int64
		if err := orm.WithContext(ctx).Model(&models.Pool{}).Where("id = ? AND accept_new = ?", tpl.PoolID, true).Count(&takesNew).Error; err != nil {
			return CreateResult{}, err
		}
		if takesNew == 0 {
			matches[len(matches)-1].Msg = "该模板的站点已停止接收新渠道，请联系管理员"
			continue
		}
		hits = append(hits, hit{tpl: tpl, ch: ch, policy: policy, pool: pool})
	}
	if len(matches) == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "所选模型与该分类的启用模板无交集")
	}
	// 代理：填一行 = 全部命中共用；留空 = 直连（不走代理）。
	proxyForHit := func(int) string {
		if len(proxyLines) == 1 {
			return proxyLines[0]
		}
		return ""
	}

	// 上号（方案 B）：密钥只随请求飞行，逐命中同步推送、逐命中补偿——一个
	// 命中失败只回滚它自己，兄弟命中照常落库。每个命中恰好一条渠道
	// （聚合模式整把多密钥并成一条），站点上按 remark 幂等。
	ctx = context.WithoutCancel(ctx)
	type pushedOne struct {
		pool     *connection.Pool
		newapiID int
		pos      int
	}
	done := make([]pushedOne, 0, len(hits))
	chs := make([]NewChannel, 0, len(hits))
	for i, h := range hits {
		m := &matches[pos[i]]
		sp := Spec{ChannelInput: h.ch, Mode: mode, ProxySealed: h.tpl.ProxySealed}
		if mode == "multi_to_single" {
			sp.MultiKeyMode = req.MultiKeyMode
		}
		// 出口代理：共用行或池子分配，RPM 随 setting 冻进渠道。
		sp.Extra.Setting = composeSetting(proxyForHit(i), h.policy.rpmLimit, h.policy.rpmRampMinutes)
		raw, err := json.Marshal(sp)
		if err != nil {
			return CreateResult{}, err
		}
		name, remark := PushName(label), newRemark(owner.UserID, owner.AdminID)
		// 模板出口代理（提交时快照进 spec）：创建请求经它发出；解密失败按
		// 未配置处理，直连的创建请求会自己说话。
		pctx := ctx
		if len(sp.ProxySealed) > 0 && runtime.Box() != nil {
			if plain, perr := runtime.Box().ChannelKey.Open(ProxyField, sp.ProxySealed); perr == nil {
				if wctx, werr := newapi.WithProxy(ctx, string(plain)); werr == nil {
					pctx = wctx
				}
			}
		}
		chIn := h.ch
		chIn.Name, chIn.Key, chIn.Remark, chIn.Status = name, key, remark, 1
		newIDs, err := h.pool.API.CreateChannel(pctx, newapi.CreateRequest{Mode: sp.Mode, MultiKeyMode: sp.MultiKeyMode, Channel: chIn})
		if err != nil || len(newIDs) != 1 {
			if err != nil {
				m.Msg = UpstreamErr(err).Error()
			} else {
				m.Msg = "new-api 响应缺少渠道 id，请稍后重试"
			}
			continue
		}
		m.OK, m.NewAPIID = true, newIDs[0]
		done = append(done, pushedOne{pool: h.pool, newapiID: newIDs[0], pos: pos[i]})
		chs = append(chs, NewChannel{OwnerUserID: owner.UserID, AdminID: owner.AdminID,
			TemplateID: h.tpl.ID, Label: label, Name: name, Spec: raw,
			PoolID: h.tpl.PoolID, NewAPIID: newIDs[0], Remark: remark})
	}
	if len(done) == 0 {
		msgs := make([]string, 0, len(matches))
		for _, m := range matches {
			msgs = append(msgs, m.TemplateName+"："+m.Msg)
		}
		return CreateResult{}, errf(http.StatusBadGateway, "全部命中推送失败：%s", strings.Join(msgs, "；"))
	}

	// 落库：主表一行（提交的配置：分类/模型/模式/RPM/代理/模型映射），命中
	// 的渠道挂 supply_id 作子表行。
	var proxyLine string
	if len(proxyLines) == 1 {
		proxyLine = proxyLines[0]
	}
	var mmOf struct {
		ModelMapping string `json:"model_mapping"`
	}
	_ = json.Unmarshal(req.Extra, &mmOf) // 非 JSON 已被 ParseExtra 拒过；映射显式落主表列
	supply := models.Supply{OwnerUserId: int(owner.UserID), AdminId: int(owner.AdminID),
		Label: label, Type: req.Type, Models: strings.Join(want, ","),
		Mode: mode, MultiKeyMode: req.MultiKeyMode, Proxy: proxyLine,
		RpmLimit: req.RpmLimit, RpmRampMinutes: req.RpmRampMinutes,
		ModelMapping: mmOf.ModelMapping,
		Extra:        req.Extra, KeyCount: keyCount}
	ids, err := createChannels(ctx, orm, chs, &supply)
	if err != nil {
		// 落库失败：站点上的渠道成了无主孤儿，逐一补偿删除。
		for _, d := range done {
			if derr := d.pool.API.DeleteChannel(ctx, d.newapiID); derr != nil {
				log.Printf("compensate: delete new-api channel %d after failed record: %v", d.newapiID, derr)
			}
		}
		return CreateResult{}, err
	}
	for k := range ids {
		matches[done[k].pos].ChannelID = ids[k]
	}
	// 立刻回填缓存：worker 的定时快照几分钟才跑一趟，没有这份 state_json，
	// 紧跟着的第一次修改/启停会把渠道当成「站点不可读」（t.down）而不推
	// 送。新渠道必在站点列表的最新一页——按远端 id 认领，逐站点处理。
	byPool := map[int64][]int{}
	for k, d := range done {
		byPool[d.pool.ID] = append(byPool[d.pool.ID], k)
	}
	for poolID, ks := range byPool {
		pool := pools.Get(poolID)
		if cs, _, lerr := pool.API.RecentChannels(ctx, 1); lerr == nil {
			byID := map[int]*newapi.Channel{}
			for i := range cs {
				row := cs[i].Channel
				byID[cs[i].ID] = &row
			}
			cache := map[int]*newapi.Channel{}
			for _, k := range ks {
				if row := byID[done[k].newapiID]; row != nil {
					cache[done[k].newapiID] = row
					WriteSnapshot(ctx, orm, ids[k], Snapshot{Status: 1})
				}
			}
			if len(cache) > 0 {
				if cerr := CacheStates(ctx, orm, poolID, cache); cerr != nil {
					log.Printf("cache freshly pushed channels of pool %d: %v", poolID, cerr)
				}
			}
		} else {
			log.Printf("read back freshly pushed channels of pool %d: %v", poolID, lerr)
		}
	}
	out := make([]Created, len(ids))
	for i, id := range ids {
		out[i] = Created{ID: id}
	}
	return CreateResult{Channels: out, Label: label, SupplyID: int(supply.Id), Matches: matches}, nil
}

// Create validates a submission and records it: a channel per key line (a
// batch keeps the first of duplicate lines), each under its own generated
// name. The push happens inside the request (方案 B): the key exists only in
// flight — it is never stored — so the pool is pushed right here and the row
// is recorded created with the remote id it got. Any push failure aborts the
// whole submission, compensating away the channels already created on the
// pool; the user retries later. A blank 标识 becomes an auto- label shared by
// the whole submission. A submission without a template (TemplateID 0) is a
// matching submission: see createMatched.
func Create(ctx context.Context, orm *gorm.DB, caller int64, allData bool, req CreateRequest) (CreateResult, error) {
	label, err := validLabel(req.Label)
	if err != nil {
		return CreateResult{}, err
	}
	if label == "" {
		label = autoLabel()
	}
	key := CleanKey(req.Key)
	if key == "" || len(key) > maxKeyBytes {
		return CreateResult{}, errf(http.StatusBadRequest, "密钥不能为空且不超过 64KB")
	}
	if err := checkMode(req, key); err != nil {
		return CreateResult{}, err
	}
	owner, err := resolveOwner(ctx, orm, caller, allData, req.UserID)
	if err != nil {
		return CreateResult{}, err
	}
	if req.TemplateID == 0 { // 无模板：按模型交集匹配启用模板，逐命中一条渠道
		return createMatched(ctx, orm, req, label, key, owner)
	}
	ch, tpl, policy, err := settings(ctx, orm, req)
	if err != nil {
		return CreateResult{}, err
	}

	sp := Spec{ChannelInput: ch, Mode: req.Mode, ProxySealed: tpl.ProxySealed}
	keys := []string{key}
	deduped := 0
	switch req.Mode {
	case "batch":
		sp.Mode, keys = "single", strings.Split(key, "\n")
		// 本批重复只留一条（保序，首个出现者胜）：重复行原样落库只会
		// 推成同密钥的并行渠道，对结账没有任何增益。跨批次不去重——
		// 同标识每次上号仍是独立渠道（领域规则不变）。
		keys, deduped = dedupKeys(keys)
	case "multi_to_single":
		sp.MultiKeyMode = req.MultiKeyMode
	}
	if len(keys) > maxBatchKeys {
		return CreateResult{}, errf(http.StatusBadRequest, "批量上号一次最多 %d 个密钥，请分批提交", maxBatchKeys)
	}
	// 代理行数与密钥对齐：1 行 = 全批共用，否则必须正好一行一密钥。
	if len(policy.proxyLines) > 1 && len(policy.proxyLines) != len(keys) {
		return CreateResult{}, errf(http.StatusBadRequest,
			"代理 %d 行与密钥 %d 个不一致：填 1 行（全部共用）或正好 %d 行（逐行对应）",
			len(policy.proxyLines), len(keys), len(keys))
	}
	pools := runtime.Pools()
	pool := pools.Get(tpl.PoolID)
	if pool == nil || pool.Reason != "" {
		return CreateResult{}, errf(http.StatusServiceUnavailable, "站点暂时不可用，请稍后再试")
	}
	var takesNew int64
	if err := orm.WithContext(ctx).Model(&models.Pool{}).Where("id = ? AND accept_new = ?", tpl.PoolID, true).Count(&takesNew).Error; err != nil {
		return CreateResult{}, err
	}
	if takesNew == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "该模板的站点已停止接收新渠道，请联系管理员")
	}

	// 上号（方案 B）：密钥只随请求飞行，不落任何存储——在请求内同步推到
	// 站点，全部成功才落库（记录 created 与远端 id）。任一推送失败：补偿
	// 删除本轮已在站点建好的渠道并整体报错，什么都不记录，用户稍后重试。
	// 落库必须完成，不受客户端断开影响。
	ctx = context.WithoutCancel(ctx)
	chs := make([]NewChannel, len(keys))
	pushed := make([]int, 0, len(keys))
	for i, k := range keys {
		// 每 key 一份 spec：出口代理逐行对应（共用时 proxyFor 恒取第一行），
		// RPM 对全批一致，随 setting 一起冻进渠道。
		sp.Extra.Setting = composeSetting(policy.proxyFor(i), policy.rpmLimit, policy.rpmRampMinutes)
		raw, err := json.Marshal(sp)
		if err != nil {
			return CreateResult{}, err
		}
		chs[i] = NewChannel{OwnerUserID: owner.UserID, AdminID: owner.AdminID, TemplateID: tpl.ID,
			Label: label, Name: PushName(label), Spec: raw, PoolID: tpl.PoolID,
			Remark: newRemark(owner.UserID, owner.AdminID)}
		// 模板出口代理（提交时快照进 spec）：创建请求经它发出；解密失败按
		// 未配置处理，直连的创建请求会自己说话。
		pctx := ctx
		if len(sp.ProxySealed) > 0 && runtime.Box() != nil {
			if plain, perr := runtime.Box().ChannelKey.Open(ProxyField, sp.ProxySealed); perr == nil {
				if wctx, werr := newapi.WithProxy(ctx, string(plain)); werr == nil {
					pctx = wctx
				}
			}
		}
		chIn := sp.ChannelInput
		chIn.Name, chIn.Key, chIn.Remark, chIn.Status = chs[i].Name, k, chs[i].Remark, 1
		newIDs, err := pool.API.CreateChannel(pctx, newapi.CreateRequest{Mode: sp.Mode, MultiKeyMode: sp.MultiKeyMode, Channel: chIn})
		if err != nil || len(newIDs) != 1 {
			for _, id := range pushed { // 补偿：不留半批渠道在站点上
				if derr := pool.API.DeleteChannel(ctx, id); derr != nil {
					log.Printf("compensate: delete new-api channel %d after failed submission: %v", id, derr)
				}
			}
			if err != nil {
				return CreateResult{}, UpstreamErr(err)
			}
			return CreateResult{}, errf(http.StatusBadGateway, "new-api 响应缺少渠道 id，请稍后重试")
		}
		chs[i].NewAPIID = newIDs[0]
		pushed = append(pushed, newIDs[0])
	}
	ids, err := CreateChannels(ctx, orm, chs)
	if err != nil {
		// 落库失败：站点上的渠道成了无主孤儿，逐一补偿删除。
		for _, id := range pushed {
			if derr := pool.API.DeleteChannel(ctx, id); derr != nil {
				log.Printf("compensate: delete new-api channel %d after failed record: %v", id, derr)
			}
		}
		return CreateResult{}, err
	}
	// 立刻回填缓存：worker 的定时快照几分钟才跑一趟，没有这份 state_json，
	// 紧跟着的第一次修改/启停会把渠道当成「站点不可读」（t.down）而不推
	// 送。新渠道必在站点列表的最新一页——按远端 id 认领。
	if cs, _, lerr := pool.API.RecentChannels(ctx, 1); lerr == nil {
		byID := map[int]*newapi.Channel{}
		for i := range cs {
			row := cs[i].Channel
			byID[cs[i].ID] = &row
		}
		cache := map[int]*newapi.Channel{}
		for i, id := range ids {
			if row := byID[pushed[i]]; row != nil {
				cache[pushed[i]] = row
				WriteSnapshot(ctx, orm, id, Snapshot{Status: 1})
			}
		}
		if len(cache) > 0 {
			if cerr := CacheStates(ctx, orm, tpl.PoolID, cache); cerr != nil {
				log.Printf("cache freshly pushed channels of pool %d: %v", tpl.PoolID, cerr)
			}
		}
	} else {
		log.Printf("read back freshly pushed channels of pool %d: %v", tpl.PoolID, lerr)
	}
	out := make([]Created, len(ids))
	for i, id := range ids {
		out[i] = Created{ID: id}
	}
	return CreateResult{Channels: out, Label: label, Deduped: deduped}, nil
}

var _ = gorm.ErrRecordNotFound
var _ = models.Channel{}
