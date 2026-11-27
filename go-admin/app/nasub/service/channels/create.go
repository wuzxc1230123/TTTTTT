package channels

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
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
	"go-admin/app/nasub/service/secret"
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
	Type         int             `json:"type"`
	Label        string          `json:"label"`
	Key          string          `json:"key"`
	Mode         string          `json:"mode"`
	MultiKeyMode string          `json:"multi_key_mode"`
	UserID       int64           `json:"user_id"`
	Models       string          `json:"models"`
	TemplateID   int64           `json:"template_id"`
	BaseURL      string          `json:"base_url"`
	Extra        json.RawMessage `json:"extra"`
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
func settings(ctx context.Context, orm *gorm.DB, req CreateRequest) (newapi.ChannelInput, Template, error) {
	var ch newapi.ChannelInput
	var enabled []Template
	var err error
	if req.TemplateID != 0 {
		enabled, err = ListTemplates(ctx, orm, true)
	} else {
		enabled, err = EnabledTemplates(ctx, orm, req.Type)
	}
	if err != nil {
		return ch, Template{}, err
	}
	tpl, err := pickTemplate(enabled, req.TemplateID)
	if err != nil {
		return ch, tpl, err
	}
	extra, err := newapi.ParseExtra(req.Extra)
	if err != nil {
		return ch, tpl, errf(http.StatusBadRequest, "%s", err) // 客户端的 extra 问题，按 400 报
	}
	// 模板基线先垫底再过类型规则：Vertex 的区域由请求或模板任一提供即可，
	// 其余透传字段同理（请求覆盖、模板补缺）。
	extra = applyTemplateExtra(extra, tpl)
	base, err2 := extraRules(tpl.ChannelType, extra, tpl.BaseURL)
	if err2 != nil {
		return ch, tpl, err2
	}
	extra = base.extra
	baseURL := base.baseURL
	if tpl.ChannelType == typeVertex && extra.Public().VertexKeyType == "api_key" && req.Mode != "" && req.Mode != "single" {
		return ch, tpl, errf(http.StatusBadRequest, "Vertex AI API 密钥模式只支持单个上号")
	}
	// Vertex 的部署区域 new-api 只收 JSON 对象：裸区域（us-central1）包成
	// {"default":...}，模型映射 JSON 原样通过。
	if tpl.ChannelType == typeVertex {
		extra.Other = newapi.NormalizeVertexRegion(extra.Other)
	}
	models := strings.Join(ModelList(tpl.Models), ",")
	if strings.TrimSpace(req.Models) != "" {
		if models, err = pickModels(tpl.Models, req.Models); err != nil {
			return ch, tpl, err
		}
	}
	selected := ModelList(models)
	if len(selected) == 0 {
		return ch, tpl, errf(http.StatusBadRequest, "该类型未配置可用模型")
	}
	testModel := tpl.TestModel
	if !slices.Contains(selected, testModel) { // 空/被裁剪掉：退回所选第一个
		testModel = selected[0]
	}
	// 分组随模板（模板建时从站点分组列表选定）；地址：Azure 用 extra 里
	// 随密钥填的 endpoint，其余类型随模板（请求里的 BaseURL 一律忽略，
	// 含管理员），extra 是类型附加配置，原样透传 new-api。
	ch = newapi.ChannelInput{Type: tpl.ChannelType, BaseURL: baseURL, Models: models, Group: tpl.Group,
		Priority: tpl.Priority, Weight: tpl.Weight, Status: 1, TestModel: testModel, Extra: extra}
	return ch, tpl, nil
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
	extra    newapi.Extra
	baseURL  string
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
// auto-…), and how many duplicate lines a batch dropped.
type CreateResult struct {
	Channels []Created
	Label    string
	Deduped  int
}

// maxBatchKeys caps a batch submission. The push is asynchronous: the request
// only validates and records, the worker paces the remote calls per pool, so
// the cap guards the queue and the list, not the request duration.
const maxBatchKeys = 50

// Create validates a submission and records it: a channel per key line (a
// batch keeps the first of duplicate lines), each under its own generated
// name, whose placement lands pending in the push queue (nothing touches
// new-api here). The worker pushes each channel at the pool's pace and fills
// in the remote id; a channel whose push fails keeps its row with push_state
// failed, retryable without resubmitting the key. A blank 标识 becomes an
// auto- label shared by the whole submission.
func Create(ctx context.Context, orm *gorm.DB, box *secret.Box, caller int64, allData bool, req CreateRequest) (CreateResult, error) {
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
	ch, tpl, err := settings(ctx, orm, req)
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
	raw, err := json.Marshal(sp)
	if err != nil {
		return CreateResult{}, err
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

	// 上号是异步的（设计变更）：请求只做校验和落库，渠道行带 pending 的
	// placement 进推送队列，worker 按站点限速推到 new-api 后回填远程 id。
	// 落库必须完成，不受客户端断开影响。
	ctx = context.WithoutCancel(ctx)
	chs := make([]NewChannel, len(keys))
	for i, k := range keys {
		chs[i] = NewChannel{OwnerUserID: owner.UserID, AdminID: owner.AdminID, TemplateID: tpl.ID,
			Label: label, Name: PushName(label), Spec: raw, Key: k, PoolID: tpl.PoolID,
			Remark: newRemark(owner.UserID, owner.AdminID)}
	}
	ids, err := CreateChannels(ctx, orm, box, chs)
	if err != nil {
		return CreateResult{}, err // nothing recorded, nothing was pushed: nothing to compensate
	}
	out := make([]Created, len(ids))
	for i, id := range ids {
		out[i] = Created{ID: id}
	}
	return CreateResult{Channels: out, Label: label, Deduped: deduped}, nil
}

var _ = gorm.ErrRecordNotFound
var _ = models.Channel{}
