package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/secret"
)

const (
	siteNameMax = 64
	// 地址与凭据的收纳上限：地址 255 是列宽；账号/密码/令牌给足余量又不
	// 放纵无界输入（它们密封后落 blob，上限只防误贴整段日志这类事故）。
	siteUsernameMax = 64
	sitePasswordMax = 256
	siteTokenMax    = 1024
)

// Sites 站点 CRUD（「配置与运维 · 站点管理」页，后台专用）+ 连通性探测。
// 站点是后续推送动作的目标清单：Enabled=false 的站点不再被推送。
type Sites struct {
	service.Service
}

// siteCredential 是密封落库的凭据明文格式：自描述 JSON，密码可含冒号等
// 任意字符（旧的 user:password 拼接形态做不到）。Kind 与站点的 platform
// 同值，密文自身不依赖行上的平台列也能解读。
type siteCredential struct {
	Kind     string `json:"kind"`
	Token    string `json:"token,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// List 站点清单（服务端分页，id 正序——站点是长期存在的登记簿，不是
// 生命周期短的公告流）。name 对站点名称模糊匹配；status 过滤启用状态
// （enabled/disabled），空 = 全部。
func (e *Sites) List(ctx context.Context, c dto.SiteGetPageReq, list *[]dto.SiteView, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&models.Site{})
	if kw := strings.TrimSpace(c.Name); kw != "" {
		like := "%" + dbx.EscapeLike(kw) + "%"
		q = q.Where("name LIKE ? ESCAPE '\\'", like)
	}
	q = dbx.ToggleScope(q, "enabled", c.Status)
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub site count: %s", err)
		return err
	}
	var rows []models.Site
	if err := dbx.PageScope(q.Order("id ASC"), c.GetPageIndex(), c.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub site page: %s", err)
		return err
	}
	*list = siteViews(rows)
	return nil
}

// Create 建站点：校验 → 唯一性 → **现场探测**（凭据错误拒绝保存）→ 密封
// 落库。探测建立的登录会话随保存持久化——Token 复用从第一次保存生效，
// 后续连接接着这条会话续期，不重复登录。
func (e *Sites) Create(ctx context.Context, c dto.SiteControl, by int, byName string) (*dto.SiteView, error) {
	box, err := requireMasterBox()
	if err != nil {
		return nil, err
	}
	row, cred, err := e.buildRow(c, by, byName)
	if err != nil {
		return nil, err
	}
	if err := e.checkUnique(ctx, row.Name, row.BaseUrl, 0); err != nil {
		return nil, err
	}
	// 探测用未落库的明文凭据组 client：新站点还没有 id，会话暂存进程内，
	// 插入拿到 id 后再密封入库。
	client, err := clientForCredential(row.BaseUrl, cred)
	if err != nil {
		return nil, err
	}
	if err := client.SetProxy(row.Proxy); err != nil {
		return nil, err
	}
	if err := client.Ping(ctx); err != nil {
		return nil, probeFail(err)
	}
	// 插入与凭据密封同一事务：AAD 绑定行号位 site:<id>:credential，凭据
	// 密封需要先拿到 id——先插行（凭据空），再按真实 id 重封回写。推送
	// 规则行不在这里建：规则面以启用目录为准展示，保存/启停才按需物化。
	err = e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row.Credential = nil
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		sealed, err := sealCredential(box, row.Id, "credential", cred)
		if err != nil {
			return err
		}
		row.Credential = sealed
		return tx.Model(&models.Site{}).Where("id = ?", row.Id).Update("credential", sealed).Error
	})
	if err != nil {
		e.Log.Errorf("nasub site create: %s", err)
		return nil, err
	}
	e.adoptSession(box, row, client)
	view := siteView(*row)
	return &view, nil
}

// Update 修改站点。凭据留空 = 保持原值（此时地址也不得变——凭据是绑定
// 站点的，改了地址旧凭据没有意义）；凭据或地址变更现场探测，名称单改不
// 探测（站点临时失联不该锁死改名）。平台类型落库即定：前端编辑弹窗锁定，
// 这里兜底拒绝——凭据形态绑定站点，换类型等于换站点，应删掉重建。
func (e *Sites) Update(ctx context.Context, id int, c dto.SiteControl, by int, byName string) error {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub site get: %s", err)
		return err
	}
	if c.Platform != "" && !models.ValidPlatform(c.Platform) {
		return verrf("平台类型不在支持范围")
	}
	if c.Platform != "" && c.Platform != row.Platform {
		return verrf("平台类型创建后不可修改")
	}
	baseUrl := NormalizeBaseUrl(c.BaseUrl)
	if err := ValidateBaseUrl(baseUrl); err != nil {
		return err
	}
	if name := strings.TrimSpace(c.Name); name == "" || len([]rune(name)) > siteNameMax {
		return verrf("请填写站点名称（最多 64 个字符）")
	}
	name := strings.TrimSpace(c.Name)
	// 地址是否动了：动了就必须同时给新凭据。
	hasCred := siteHasCredential(c)
	if baseUrl != row.BaseUrl && !hasCred {
		return verrf("地址变更需同时填写新凭据")
	}
	if name != row.Name || baseUrl != row.BaseUrl {
		if err := e.checkUnique(ctx, name, baseUrl, id); err != nil {
			return err
		}
	}
	if hasCred {
		box, err := requireMasterBox()
		if err != nil {
			return err
		}
		cred, err := buildCredential(row.Platform, c)
		if err != nil {
			return err
		}
		client, err := clientForCredential(baseUrl, cred)
		if err != nil {
			return err
		}
		if err := client.Ping(ctx); err != nil {
			return probeFail(err)
		}
		sealed, err := sealCredential(box, id, "credential", cred)
		if err != nil {
			return err
		}
		// 换凭据 = 旧登录会话作废：清列 + 版本栅栏 +1，让在飞的旧 client
		// 的会话回存落不进来。
		updates := map[string]interface{}{
			"name": name, "base_url": baseUrl,
			"credential":    sealed,
			"login_session": nil, "version": row.Version + 1,
			"update_by": by, "updated_name": byName,
		}
		if baseUrl != row.BaseUrl {
			// 分组属于旧地址：地址变了缓存作废，下次拉取重新现场取
			updates["groups_json"] = ""
			updates["groups_fetched_at"] = 0
		}
		return e.applyUpdate(ctx, id, updates)
	}
	updates := map[string]interface{}{
		"name": name, "base_url": baseUrl,
		"update_by": by, "updated_name": byName,
	}
	if baseUrl != row.BaseUrl {
		updates["groups_json"] = ""
		updates["groups_fetched_at"] = 0
	}
	return e.applyUpdate(ctx, id, updates)
}

// applyUpdate 落一笔修改；0 行受影响即站点已被并发删除。
func (e *Sites) applyUpdate(ctx context.Context, id int, updates map[string]interface{}) error {
	res := e.Orm.WithContext(ctx).Model(&models.Site{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		e.Log.Errorf("nasub site update: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		return verrf("站点不存在或已删除")
	}
	return nil
}

// SetStatus 启停：停用立即退出推送目标清单（推送方按 enabled = 1 取目标）。
// 只动开关，不探测、不动凭据与会话。
func (e *Sites) SetStatus(ctx context.Context, id int, enabled bool, by int, byName string) error {
	res := e.Orm.WithContext(ctx).Model(&models.Site{}).Where("id = ?", id).
		Updates(map[string]interface{}{"enabled": enabled, "update_by": by, "updated_name": byName})
	if res.Error != nil {
		e.Log.Errorf("nasub site status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		return verrf("站点不存在或已删除")
	}
	return nil
}

// BackfillLogs 站点日志回补：把同步欠账水位手工压回 from。游标是「新数据
// 抄到哪」的上界，窗口（[游标−重叠, now]）之外的迟到行——站点时钟回拨、
// 备份恢复、补录的历史用量——同步舰队永远看不见；设欠账水位借现成的追账
// 机制把旧段捞回来：[from−回看窗, from] 逐轮向下追、幂等主键去重、追完水
// 位自清。只在无欠账时受理（追账进行中再压水位会打架），from 必须严格早
// 于当前游标——晚于游标的行本来就在窗口内。返回压好的水位。
func (e *Sites) BackfillLogs(ctx context.Context, id int, from int64) (int64, error) {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub site backfill get: %s", err)
		return 0, verrf("读站点失败: %s", err.Error())
	}
	var cursor models.KeyLogCursor
	if err := e.Orm.WithContext(ctx).First(&cursor, "site_id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, verrf("站点还没有同步游标（尚未同步过），无需回补")
		}
		e.Log.Errorf("nasub site backfill cursor get: %s", err)
		return 0, verrf("读日志游标失败: %s", err.Error())
	}
	if cursor.BacklogFrom > 0 || cursor.NextPage > 0 {
		return 0, verrf("已有欠账段在追（水位 %d），追完再回补", cursor.BacklogFrom)
	}
	if from <= 0 {
		return 0, verrf("回补起点不合法（应为 unix 秒）")
	}
	if from >= cursor.CursorAt {
		return 0, verrf("回补起点不早于当前游标（%d）——晚于游标的行本来就在同步窗口内", cursor.CursorAt)
	}
	res := e.Orm.WithContext(ctx).Model(&models.KeyLogCursor{}).
		Where("site_id = ? AND backlog_from = 0 AND next_page = 0", id).
		Updates(map[string]interface{}{
			"backlog_from": from,
			"last_error":   fmt.Sprintf("手工回补：欠账水位压至 %d", from),
		})
	if res.Error != nil {
		e.Log.Errorf("nasub site backfill cursor write: %s", res.Error)
		return 0, verrf("写日志游标失败: %s", res.Error.Error())
	}
	if res.RowsAffected == 0 {
		return 0, verrf("已有欠账段在追，追完再回补")
	}
	return from, nil
}

// Test 现场测一个已保存的站点：开凭据 → 认证链（复用缓存/刷新/登录）→
// Ping。账号密码站点由此建立的会话经 SessionStore 密封落库——测试即预热，
// 后续连接直接复用，不重复登录。
func (e *Sites) Test(ctx context.Context, id int) error {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub site get: %s", err)
		return err
	}
	client, err := e.clientFor(row)
	if err != nil {
		return err
	}
	if err := client.Ping(ctx); err != nil {
		return probeFail(err)
	}
	return nil
}

// ---- 组装与校验 ----

// buildRow 校验表单并组装新站点行（Create 专用）。
func (e *Sites) buildRow(c dto.SiteControl, by int, byName string) (*models.Site, *siteCredential, error) {
	name := strings.TrimSpace(c.Name)
	if name == "" || len([]rune(name)) > siteNameMax {
		return nil, nil, verrf("请填写站点名称（最多 64 个字符）")
	}
	if !models.ValidPlatform(c.Platform) {
		return nil, nil, verrf("平台类型不在支持范围")
	}
	baseUrl := NormalizeBaseUrl(c.BaseUrl)
	if err := ValidateBaseUrl(baseUrl); err != nil {
		return nil, nil, err
	}
	cred, err := buildCredential(c.Platform, c)
	if err != nil {
		return nil, nil, err
	}
	row := &models.Site{
		Name: name, BaseUrl: baseUrl, Platform: c.Platform, Enabled: true,
		CreateBy: by, UpdateBy: by, UpdatedName: byName, Version: 1,
	}
	return row, cred, nil
}

// buildCredential 按平台类型收敛凭据形态：token 必填；login 账号密码均必填。
func buildCredential(platform string, c dto.SiteControl) (*siteCredential, error) {
	switch platform {
	case models.PlatformNewAPIToken:
		token := strings.TrimSpace(c.Token)
		if token == "" {
			return nil, verrf("请填写访问令牌")
		}
		if len(token) > siteTokenMax {
			return nil, verrf("访问令牌过长")
		}
		return &siteCredential{Kind: platform, Token: token}, nil
	case models.PlatformNewAPILogin:
		username := strings.TrimSpace(c.Username)
		if username == "" || len([]rune(username)) > siteUsernameMax {
			return nil, verrf("请填写登录账号（最多 64 个字符）")
		}
		if c.Password == "" || len(c.Password) > sitePasswordMax {
			return nil, verrf("请填写登录密码（最多 256 个字符）")
		}
		return &siteCredential{Kind: platform, Username: username, Password: c.Password}, nil
	}
	return nil, verrf("平台类型不在支持范围")
}

// siteHasCredential 报表单是否提交了任一凭据字段（Update 的「留空保持」判定）。
func siteHasCredential(c dto.SiteControl) bool {
	return strings.TrimSpace(c.Token) != "" || strings.TrimSpace(c.Username) != "" || c.Password != ""
}

// checkUnique 名称与地址的唯一性预检（excludeId 供 Update 排除自身；索引
// 兜底并发窗口）。名称冲突先报——它是表单第一项。
func (e *Sites) checkUnique(ctx context.Context, name, baseUrl string, excludeId int) error {
	q := func(col string, val string) *gorm.DB {
		q := e.Orm.WithContext(ctx).Model(&models.Site{}).Where(col+" = ?", val)
		if excludeId > 0 {
			q = q.Where("id <> ?", excludeId)
		}
		return q
	}
	var nameCount, urlCount int64
	if err := q("name", name).Count(&nameCount).Error; err != nil {
		e.Log.Errorf("nasub site unique check: %s", err)
		return err
	}
	if nameCount > 0 {
		return verrf("站点名称已存在")
	}
	if err := q("base_url", baseUrl).Count(&urlCount).Error; err != nil {
		e.Log.Errorf("nasub site unique check: %s", err)
		return err
	}
	if urlCount > 0 {
		return verrf("站点地址已存在")
	}
	return nil
}

// NormalizeBaseUrl is the form addresses are stored and compared in.
func NormalizeBaseUrl(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }

// ValidateBaseUrl 只校验地址形态，不引用任何输入片段（文案直达页面与日志）。
func ValidateBaseUrl(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return verrf("地址须为 http(s) 完整地址，且不含用户信息")
	}
	return nil
}

// ---- 凭据的密封与解封 ----

// sealCredential 把明文凭据密封成 AAD 绑定 site:<id>:<field> 的密文。
func sealCredential(box *secret.Key, id int, field string, plain *siteCredential) ([]byte, error) {
	raw, err := json.Marshal(plain)
	if err != nil {
		return nil, err
	}
	return box.Seal(fmt.Sprintf("site:%d:%s", id, field), raw), nil
}

// openCredential 解封一行站点的凭据；主密钥换过/密文损坏给重填指引。
func openCredential(box *secret.Key, id int, sealed []byte) (*siteCredential, error) {
	raw, err := box.Open(fmt.Sprintf("site:%d:credential", id), sealed)
	if err != nil {
		return nil, verrf("配置无法解密，主密钥可能已更换，请重新填写全部连接信息")
	}
	var cred siteCredential
	if err := json.Unmarshal(raw, &cred); err != nil {
		return nil, verrf("配置无法解密，主密钥可能已更换，请重新填写全部连接信息")
	}
	return &cred, nil
}

// clientFor 用行上已保存的凭据组 client（Test 用）：委托包级 SiteClient。
func (e *Sites) clientFor(row models.Site) (*newapi.Client, error) {
	box, err := requireMasterBox()
	if err != nil {
		return nil, err
	}
	return SiteClient(e.Orm, box, row)
}

// SiteClient 用行上已保存的凭据组 client——站点模块内共享的组连接入口
// （Test 与看板 runner 同源）：账号密码站点接上 SessionStore，持久化的
// 会话先被领养，认证链从复用开始。主密钥缺失/凭据解不开按调用方的错误
// 口径上抛（service 的 ValidationError 固定文案 / board 视为该站点本轮
// 不可用）。
func SiteClient(orm *gorm.DB, box *secret.Key, row models.Site) (*newapi.Client, error) {
	cred, err := openCredential(box, row.Id, row.Credential)
	if err != nil {
		return nil, err
	}
	client, err := clientForCredential(row.BaseUrl, cred)
	if err != nil {
		return nil, err
	}
	if cred.Kind == models.PlatformNewAPILogin {
		client.SetSessionStore(siteSessionStore(orm, box, row.Id, row.Version))
	}
	return client, nil
}

// clientForCredential 用未落库的明文凭据组 client（Create/Update 探测用）。
func clientForCredential(baseUrl string, cred *siteCredential) (*newapi.Client, error) {
	switch cred.Kind {
	case models.PlatformNewAPIToken:
		return newapi.NewTokenClient(baseUrl, cred.Token), nil
	case models.PlatformNewAPILogin:
		return newapi.NewLoginClient(baseUrl, cred.Username, cred.Password), nil
	}
	return nil, verrf("平台类型不在支持范围")
}

// requireMasterBox 取主密钥盒；未配置给固定业务文案（含配置指引）。
func requireMasterBox() (*secret.Key, error) {
	box, err := runtime.MasterBox()
	if err != nil {
		return nil, verrf("主密钥未配置，无法保存凭据（配置 NASUB_MASTER_KEY）")
	}
	return box, nil
}

// siteSessionStore 把登录会话的 Load/Save 接到站点行：Load 解封
// login_session 列；Save 密封回写并带 `WHERE id AND version` 版本栅栏——
// 换凭据（version+1）后，在飞的旧 client 回存会话落不进来。
func siteSessionStore(orm *gorm.DB, box *secret.Key, id, version int) newapi.SessionStore {
	field := fmt.Sprintf("site:%d:login_session", id)
	return newapi.SessionStore{
		Load: func() (string, bool) {
			var row struct{ LoginSession []byte }
			if err := orm.Model(&models.Site{}).Select("login_session").
				Where("id = ?", id).Take(&row).Error; err != nil || len(row.LoginSession) == 0 {
				return "", false
			}
			plain, err := box.Open(field, row.LoginSession)
			if err != nil {
				return "", false
			}
			return string(plain), true
		},
		Save: func(s string) error {
			sealed := box.Seal(field, []byte(s))
			return orm.Model(&models.Site{}).
				Where("id = ? AND version = ?", id, version).
				Update("login_session", sealed).Error
		},
	}
}

// adoptSession 把探测期间建立的登录会话密封进刚落库的站点行——Token 复用
// 从第一次保存生效（会话已在，重启也接续）。
func (e *Sites) adoptSession(box *secret.Key, row *models.Site, client *newapi.Client) {
	s, ok := client.SessionJSON()
	if !ok {
		return
	}
	field := fmt.Sprintf("site:%d:login_session", row.Id)
	if err := e.Orm.Model(&models.Site{}).Where("id = ?", row.Id).
		Update("login_session", box.Seal(field, []byte(s))).Error; err != nil {
		e.Log.Errorf("nasub site adopt session: %s", err)
	}
}

// probeFail 把探测错误收敛为固定文案（不引用站点响应/URL）：文案是
// errcode 注册表反查稳定码的键，errcode_test 盯着两侧一致。
func probeFail(err error) error {
	if errors.Is(err, newapi.ErrTwoFactor) {
		return verrf("该账号开启了两步验证，账号密码无法对接，请改用「Bearer Token」类型")
	}
	var backoff *newapi.LoginBackoffError
	if errors.As(err, &backoff) {
		return verrf("站点登录会话数达上限，请稍后再试")
	}
	var rl *newapi.RateLimitedError
	if errors.As(err, &rl) {
		return verrf("站点限流，请稍后再试")
	}
	var lre *newapi.LoginRejectedError
	if errors.As(err, &lre) {
		return verrf("凭据未通过站点验证（令牌无效或账号密码错误）")
	}
	var rej *newapi.Rejected
	if errors.As(err, &rej) {
		return verrf("凭据未通过站点验证（令牌无效或账号密码错误）")
	}
	var se *newapi.StatusError
	if errors.As(err, &se) {
		return verrf("站点暂时不可用，请稍后再试")
	}
	return verrf("站点不可达或地址有误")
}

// ---- 视图 ----

func siteViews(rows []models.Site) []dto.SiteView {
	out := make([]dto.SiteView, 0, len(rows))
	for _, r := range rows {
		out = append(out, siteView(r))
	}
	return out
}

func siteView(r models.Site) dto.SiteView {
	return dto.SiteView{
		Id: r.Id, Name: r.Name, BaseUrl: r.BaseUrl, Platform: r.Platform,
		Enabled: r.Enabled, CredentialSet: len(r.Credential) > 0,
		UpdatedAt: r.UpdatedAt.Unix(), UpdatedName: r.UpdatedName,
	}
}
