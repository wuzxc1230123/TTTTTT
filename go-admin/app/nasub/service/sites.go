package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/platform"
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
		q = q.Where("name LIKE ?"+dbx.LikeEscape(e.Orm), like)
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
	if err := siteSaveProbe(ctx, client, models.ParseSiteModules(row.Modules)); err != nil {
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
// 探测（站点临时失联不该锁死改名）。平台类型与结算方式同为建站选定
// （2026-12-12）：凭据形态与探测分流跟类型走，半路切型会让存量渠道与会
// 话链失去对应的连接形态——修改带不同值显式拒绝，选错请停用本站点后重
// 新创建；地址不变则站点侧一切事实（分组缓存/换算单位/日志游标/渠道归
// 属）全保留，只换凭据与会话（hasCred 路径本就清 login_session）。
// Update 改站点；返回删不掉的旧站渠道数（0 = 清场干净）——换址回执据此
// 提示「旧站残留渠道，用量可能漏账，已落预警台账」。
func (e *Sites) Update(ctx context.Context, id int, c dto.SiteControl, by int, byName string) (int, error) {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub site get: %s", err)
		return 0, err
	}
	if c.Platform != "" && !models.ValidPlatform(c.Platform) {
		return 0, verrf("平台类型不在支持范围")
	}
	baseUrl := NormalizeBaseUrl(c.BaseUrl)
	if err := ValidateBaseUrl(baseUrl); err != nil {
		return 0, err
	}
	if name := strings.TrimSpace(c.Name); name == "" || len([]rune(name)) > siteNameMax {
		return 0, verrf("请填写站点名称（最多 64 个字符）")
	}
	name := strings.TrimSpace(c.Name)
	// 平台类型建站选定（2026-12-12）：修改带不同值显式拒绝——凭据形态与
	// 探测分流跟类型走，半路切型会让存量渠道与会话链失去对应的连接形态；
	// 选错请停用本站点后重新创建。留空 = 不改。
	if c.Platform != "" && c.Platform != row.Platform {
		return 0, verrf("平台类型建站后不可变更，请停用本站点后重新创建")
	}
	// 结算方式建站选定（2026-12-12）：修改带不同值显式拒绝——差值结算的
	// 基线（首日收盘）与日志结算的游标是两套时间轴，半路切换口径不清；
	// 换方式须停用本站点后重新创建。留空 = 不改。
	if c.SettleMode != "" && c.SettleMode != row.SettleMode {
		return 0, verrf("结算方式建站后不可变更，请停用本站点后重新创建")
	}
	// 模块勾选：未提交（nil）保持原值；提交则按白名单校验并复核结算方式
	// 的硬约束（log 必含日志读取、quota_daily 必含渠道读取）——约束按生效
	// 方式复核（表单带新值用新值，方式本就不可改所以两者一致）。
	var modules []string
	if c.Modules != nil {
		effectiveMode := row.SettleMode
		if c.SettleMode != "" {
			effectiveMode = c.SettleMode
		}
		var nerr error
		if modules, nerr = normalizeSiteModulesFor(effectiveMode, c.Modules); nerr != nil {
			return 0, nerr
		}
	}
	// 地址是否动了：动了就必须同时给新凭据。
	hasCred := siteHasCredential(c)
	if baseUrl != row.BaseUrl && !hasCred {
		return 0, verrf("地址变更需同时填写新凭据")
	}
	if name != row.Name || baseUrl != row.BaseUrl {
		if err := e.checkUnique(ctx, name, baseUrl, id); err != nil {
			return 0, err
		}
	}
	if hasCred {
		box, err := requireMasterBox()
		if err != nil {
			return 0, err
		}
		// 凭据按行上既有类型构建（类型建站选定，表单送回的恒为原值）。
		cred, err := buildCredential(row.Platform, c)
		if err != nil {
			return 0, err
		}
		client, err := clientForCredential(baseUrl, cred)
		if err != nil {
			return 0, err
		}
		// 探测分流按生效后的模块面（本次提交的勾选优先，未提交沿用原值）。
		mods := models.ParseSiteModules(row.Modules)
		if modules != nil {
			mods = make(map[string]bool, len(modules))
			for _, m := range modules {
				mods[m] = true
			}
		}
		if err := siteSaveProbe(ctx, client, mods); err != nil {
			return 0, probeFail(err)
		}
		sealed, err := sealCredential(box, id, "credential", cred)
		if err != nil {
			return 0, err
		}
		// 换凭据 = 旧登录会话作废：清列 + 版本栅栏 +1，让在飞的旧 client
		// 的会话回存落不进来。探测期间（登录型站点 Ping 时）新建立的会话
		// 直接领养密封进同一次落库——旧口径把它丢弃，站点侧白烧一个会话
		// 槽（AUTH_SESSION_LIMIT 30 天才释放），下一轮 worker 还要再全量
		// 登录一个，频繁换凭据会把会话槽烧穿、该站同步/推送停摆。
		sessionCol := interface{}(nil)
		if s, ok := client.SessionJSON(); ok {
			field := fmt.Sprintf("site:%d:login_session", id)
			sessionCol = box.Seal(field, []byte(s))
		}
		updates := map[string]interface{}{
			"name": name, "base_url": baseUrl,
			"credential":    sealed,
			"login_session": sessionCol, "version": row.Version + 1,
			"update_by": by, "updated_name": byName,
		}
		if modules != nil {
			raw, merr := json.Marshal(modules)
			if merr != nil {
				return 0, merr
			}
			updates["modules"] = string(raw)
		}
		if baseUrl != row.BaseUrl {
			// 地址变更 = 旧站的一切事实对新站无效（全量审计 2026-12-11
			// P1）：新地址上没有旧渠道 id，日志行匹配不上归属映射会被静默
			// 丢弃（不落痕、游标照常推进、出账照常但金额缩水）；游标/欠
			// 账水位/状态回读检查点/对账读数也全是旧站时间轴的事实。旧站
			// 渠道先尽力撤下（旧凭据此刻仍可用——改写发生在其后），同实
			// 例换别名时旧渠道会带着密钥继续跑而新地址的同步再也抄不到它
			// 的用量（静默漏账）；站点行上的分组缓存/换算单位一并作废。
			residual := e.retireSiteChannels(ctx, &row)
			updates["groups_json"] = ""
			updates["groups_fetched_at"] = 0
			updates["state_scan_token"] = ""
			updates["state_scan_page"] = 0
			updates["state_scan_started_at"] = 0
			updates["quota_per_unit"] = 0
			if err := e.applyUpdateWithOwnershipReset(ctx, id, updates); err != nil {
				return 0, err
			}
			return len(residual), nil
		}
		if err := e.applyUpdate(ctx, id, updates); err != nil {
			return 0, err
		}
		return 0, nil
	}
	updates := map[string]interface{}{
		"name": name, "base_url": baseUrl,
		"update_by": by, "updated_name": byName,
	}
	if modules != nil {
		raw, merr := json.Marshal(modules)
		if merr != nil {
			return 0, merr
		}
		updates["modules"] = string(raw)
	}
	if baseUrl != row.BaseUrl {
		updates["groups_json"] = ""
		updates["groups_fetched_at"] = 0
	}
	if err := e.applyUpdate(ctx, id, updates); err != nil {
		return 0, err
	}
	return 0, nil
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

// applyUpdateWithOwnershipReset 落地址变更：站点行重置之外，渠道归属联动
// 重收（单事务）：建成/在途行拨回 pending 换新推送名——旧名与旧批次名指
// 向旧站上可能仍存在的渠道（retire 尽力删过，删不掉的同实例残留仍在），
// 按名找回会把行直接标回 created 而新站上没有任何渠道装着本钥（假复活，
// 与撤下再启用同款）；站点渠道 id/批次名/租约/状态快照一并清掉。撤下
// （want_delete）与摘出（excluded/want_status）的意图列保留——重建后由
// 推送侧的撤下先行与生命周期侧的摘出收口续收。游标删除（bootstrap 的
// OnConflict 下一轮重建，从 24h 回看窗起）；对账读数硬删（旧站的
// local/remote 对比值对新站是误导）。
func (e *Sites) applyUpdateWithOwnershipReset(ctx context.Context, id int, updates map[string]interface{}) error {
	now := time.Now().Unix()
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.Site{}).Where("id = ?", id).Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return verrf("站点不存在或已删除")
		}
		var rows []models.SupplyKeyChannel
		if err := tx.Where("site_id = ? AND state IN ? AND abandoned = false", id,
			[]string{models.SupplyKeyChannelCreated, models.SupplyKeyChannelPushing}).
			Find(&rows).Error; err != nil {
			return err
		}
		keyLabel := make(map[int]string, len(rows))
		for i := range rows {
			label, ok := keyLabel[rows[i].SupplyKeyId]
			if !ok {
				var k models.SupplyKey
				if err := tx.First(&k, "id = ?", rows[i].SupplyKeyId).Error; err != nil {
					return err
				}
				label = k.Label
				keyLabel[rows[i].SupplyKeyId] = label
			}
			rowUpdates := map[string]interface{}{
				"state": models.SupplyKeyChannelPending, "abandoned": false,
				"newapi_channel_id": nil, "push_batch_name": "",
				// 换新推送名：fresh 路径独立重建，按名找回只可能命中自己
				"channel_name": PushName(label),
				"split":        1, "attempts": 0, "next_attempt_at": now,
				"push_lease_token": "", "update_lease_token": "", "update_next_at": 0,
				"cached_status": 0, "last_error": "",
				"keys_dirty": false, "config_dirty": false,
			}
			// 摘出/停用意图在重建后由生命周期侧重新落实（status_dirty 置位
			// 让对账轮接手：摘出重写钥串、停用走渠道级）
			if rows[i].Excluded || rows[i].WantStatus == models.SupplyKeyStatusOff {
				rowUpdates["status_dirty"] = true
			} else {
				rowUpdates["status_dirty"] = false
			}
			if err := tx.Model(&models.SupplyKeyChannel{}).Where("id = ?", rows[i].Id).
				Updates(rowUpdates).Error; err != nil {
				return err
			}
		}
		// 日志游标：旧站的时间轴/日志 id 序列对新站无效，整行删掉由同步
		// 舰队重建（OnConflict bootstrap）
		if err := tx.Where("site_id = ?", id).Delete(&models.KeyLogCursor{}).Error; err != nil {
			return err
		}
		// 方式2收盘读数：旧站的累计值时间轴对新站无效（基线随换址作废，
		// 重建后从新地址的首轮快照起算），硬删
		if err := tx.Where("site_id = ?", id).Delete(&models.SiteQuotaDay{}).Error; err != nil {
			return err
		}
		// 对账读数：旧站的对比值对新站是误导（diff 永远假红），硬删
		return tx.Unscoped().Where("site_id = ?", id).Delete(&models.SettlementReconcile{}).Error
	})
	if err != nil {
		e.Log.Errorf("nasub site update reset: %s", err)
	}
	return err
}

// retireSiteChannels 换址前的旧站渠道清场（尽力而为）：用旧地址 + 旧凭据
// 逐个删除本系统在该站建成的渠道。改址本身常因旧站失联——删除失败只记
// 日志不拦改址；但同实例换别名（域名/协议变而后端同一台）时旧渠道会带
// 着全部密钥继续服务，新地址的同步却再也抄不回它的用量（静默漏账），所
// 以能删尽删。调用点必须在新凭据落库之前（此刻行上还是旧的地址与凭据）。
// 返回删失败的站点渠道 id 清单：每条落 site_retire_residual 台账（远端事
// 实换址后无法复核，不进自动销警，人工核对旧站后显式处理），并把数量带回
// 调用方进换址回执。
func (e *Sites) retireSiteChannels(ctx context.Context, row *models.Site) []int {
	var ids []int
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("site_id = ? AND state = ? AND abandoned = false AND newapi_channel_id IS NOT NULL",
			row.Id, models.SupplyKeyChannelCreated).
		Distinct().Pluck("newapi_channel_id", &ids).Error; err != nil || len(ids) == 0 {
		return nil
	}
	box, err := requireMasterBox()
	if err != nil {
		e.Log.Errorf("nasub site retire %d: master box: %s", row.Id, err)
		return nil
	}
	client, err := SiteClient(e.Orm, box, *row)
	if err != nil {
		e.Log.Errorf("nasub site retire %d: client: %s", row.Id, err)
		return nil
	}
	if err := client.SetProxy(row.Proxy); err != nil {
		e.Log.Errorf("nasub site retire %d: proxy: %s", row.Id, err)
		return nil
	}
	residual := make([]int, 0)
	for _, channelId := range ids {
		if err := client.DeleteChannel(ctx, channelId); err != nil {
			// 旧渠道删不掉：记日志继续——旧站失联是改址的常见原因，改址
			// 本身就是逃生动作。落台账：与全库「丢行看得见」的纪律对齐，
			// 别让唯一真实的漏账路径只活在进程日志里。
			e.Log.Errorf("nasub site retire %d channel %d: %s", row.Id, channelId, MaskClientErr(err))
			e.fileRetireResidual(ctx, row, channelId, MaskClientErr(err))
			residual = append(residual, channelId)
		}
	}
	return residual
}

// fileRetireResidual 换址残留台账：一个建成渠道行一条（row 级指纹，多次
// 失败并一行涨次数）。行上此刻仍是旧地址事实，快照列照常取得到。
func (e *Sites) fileRetireResidual(ctx context.Context, row *models.Site, channelId int, reason string) {
	var rows []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("site_id = ? AND state = ? AND abandoned = false AND newapi_channel_id = ?",
			row.Id, models.SupplyKeyChannelCreated, channelId).
		Order("id ASC").Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub site retire %d residual rows channel %d: %s", row.Id, channelId, err)
		return
	}
	for i := range rows {
		if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalySiteRetireResidual,
			anomalySnapshot{Row: rows[i]},
			map[string]interface{}{
				"remote_channel_id": channelId, "old_base_url": row.BaseUrl, "reason": reason,
			}); err != nil {
			e.Log.Errorf("nasub site retire %d residual file row=%d: %s", row.Id, rows[i].Id, err)
		}
	}
}

// SetStatus 启停：停用立即退出推送目标清单（推送方按 enabled = 1 取目标）；
// **启用前做冲突检查**（2026-12-12 唯一性口径放宽到启用态之后的守门）：
// 同名/同地址的另一个启用站点在场即拒绝启用并点名——两个启用站点指向
// 同一地址会让推送与日志同步互相踩踏。只动开关，不探测、不动凭据与会话。
func (e *Sites) SetStatus(ctx context.Context, id int, enabled bool, by int, byName string) error {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub site get: %s", err)
		return err
	}
	if enabled {
		var conflicts []models.Site
		if err := e.Orm.WithContext(ctx).Model(&models.Site{}).
			Where("enabled = ? AND id <> ?", true, id).
			Where("name = ? OR base_url = ?", row.Name, row.BaseUrl).
			Find(&conflicts).Error; err != nil {
			e.Log.Errorf("nasub site enable conflict check: %s", err)
			return err
		}
		if len(conflicts) > 0 {
			return verrf("启用冲突：站点「%s」已启用且占用相同名称或地址，请先停用它再启用本站点", conflicts[0].Name)
		}
	}
	res := e.Orm.WithContext(ctx).Model(&models.Site{}).Where("id = ?", id).
		Updates(map[string]interface{}{"enabled": enabled, "update_by": by, "updated_name": byName})
	if res.Error != nil {
		e.Log.Errorf("nasub site status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		// 同值启停：MySQL 按变更行数计 0，行其实在（上方 First 已确认存在）
		return nil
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
	if err := siteSaveProbe(ctx, client, models.ParseSiteModules(row.Modules)); err != nil {
		return probeFail(err)
	}
	return nil
}

// Probe 全接口探测：Test 的展开版——按降级组把对接用的每个站点接口逐个
// 打一遍（newapi.ProbeAll：读接口 + 推送写链路的建删回环），逐项回报可用
// 性/耗时/摘要，并按组裁决 pass/degrade/fail。组全挂 = 该能力在本站点走
// 不通，errorf 落日志（调用侧各有备胎：日志 export→分页、分组→缓存、
// 模型→本地目录、无 id→按名找回、无变化→按 id 读回）。认证失败时不逐个
// 撞后续接口（每次都是一次完整登录尝试，会把站点登录限流烧穿），后续行
// 标 skipped。账号密码站点同样经 SessionStore 预热落库会话。同步入口，
// 保留给测试；页面走 StartProbe/ProbeStatus 的异步两段式（点按钮立即
// 回骨架，后台边测边更新，前端轮询渐进填充——探测动辄十几秒，同步等
// 会让页面干等）。
func (e *Sites) Probe(ctx context.Context, id int) (*newapi.ProbeReport, error) {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub site get: %s", err)
		return nil, err
	}
	client, err := e.clientFor(row)
	if err != nil {
		return nil, err
	}
	if err := client.SetProxy(row.Proxy); err != nil {
		return nil, err
	}
	modules := siteEnabledModules(row)
	report := client.StreamProbe(ctx, modules, func(platform.ProbeResult) {})
	logProbeVerdicts(e.Log, row.Id, report)
	return report, nil
}

// ---- 异步探测任务：启动即回 + 轮询渐进（页面不卡等）----

// probeJob 是一轮在途探测：report 由探测 goroutine 逐行推进（mu 护快照），
// 轮询端拿到的是当前已完成的渐进视图。
type probeJob struct {
	mu      sync.Mutex
	siteId  int
	report  *newapi.ProbeReport
	done    bool
	started time.Time
}

func (j *probeJob) snapshot() (*newapi.ProbeReport, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.report, j.done
}

func (j *probeJob) set(row newapi.ProbeResult) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for i := range j.report.Rows {
		if j.report.Rows[i].Key == row.Key {
			j.report.Rows[i] = row
			return
		}
	}
	j.report.Rows = append(j.report.Rows, row)
}

func (j *probeJob) finish(report *newapi.ProbeReport) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.report = report
	j.done = true
}

// probeJobs 是进程内任务注册表：探测与站点行一样是短生命周期的实时动作，
// 不落库——TTL 到期即清（管理页轮询期间的 10 分钟窗口远够用）。
var probeJobs = struct {
	mu sync.Mutex
	m  map[string]*probeJob
}{m: map[string]*probeJob{}}

const probeJobTTL = 10 * time.Minute

// StartProbe 异步启动一轮全接口探测：校验站点/凭据（失败立即报），发全
// pending 骨架随任务号立即返回，探测在后台 goroutine 里边测边推进——HTTP
// 请求本身不再扛十几秒的探测时长。同站点已有在途探测时直接复用其任务号
// （双击/重复点击不叠加真实探测）。返回任务号与初始骨架报告。
func (e *Sites) StartProbe(ctx context.Context, id int) (string, *newapi.ProbeReport, error) {
	var row models.Site
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil, verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub site get: %s", err)
		return "", nil, err
	}
	client, err := e.clientFor(row)
	if err != nil {
		return "", nil, err
	}
	if err := client.SetProxy(row.Proxy); err != nil {
		return "", nil, err
	}

	probeJobs.mu.Lock()
	// 同站点在途任务直接复用；顺带清 TTL 尸体
	for key, job := range probeJobs.m {
		if job.done && time.Since(job.started) > probeJobTTL {
			delete(probeJobs.m, key)
		}
	}
	for key, job := range probeJobs.m {
		if !job.done && job.siteId == row.Id {
			report, _ := job.snapshot()
			probeJobs.mu.Unlock()
			return key, report, nil
		}
	}
	probeId := fmt.Sprintf("%d-%d", row.Id, time.Now().UnixNano())
	modules := siteEnabledModules(row)
	job := &probeJob{siteId: row.Id, report: client.ProbeSkeleton(modules), started: time.Now()}
	probeJobs.m[probeId] = job
	probeJobs.mu.Unlock()

	// 探测脱离请求生命周期：请求一返回 goroutine 继续跑（130s 上界由
	// StreamProbe 自己的整轮预算封顶）。
	go func() {
		report := client.StreamProbe(context.Background(), modules, job.set)
		job.finish(report)
		logProbeVerdicts(e.Log, row.Id, report)
	}()
	return probeId, job.report, nil
}

// ProbeStatus 轮询一轮异步探测的当前快照：rows 渐进填充（pending 行尚未
// 轮到），done 标记整轮结束（Groups 只在结束时给裁决）。任务不存在/过期
// 显式报错。
func (e *Sites) ProbeStatus(_ context.Context, siteId int, probeId string) (*newapi.ProbeReport, bool, error) {
	probeJobs.mu.Lock()
	job, ok := probeJobs.m[probeId]
	probeJobs.mu.Unlock()
	if !ok || job.siteId != siteId {
		return nil, false, verrf("探测任务不存在或已过期，请重新发起")
	}
	report, done := job.snapshot()
	return report, done, nil
}

// logProbeVerdicts 把组裁决落日志：全挂组 errorf（能力走不通是运营事故），
// 其余 info 一行总览。
func logProbeVerdicts(log *logger.Helper, siteId int, report *newapi.ProbeReport) {
	for _, g := range report.Groups {
		if g.Verdict == "fail" {
			log.Errorf("nasub site probe %d: group %s ALL interfaces unusable: %s",
				siteId, g.Key, g.Detail)
		}
	}
	var passed, total int
	for _, g := range report.Groups {
		total++
		if g.Verdict == "pass" {
			passed++
		}
	}
	log.Infof("nasub site probe %d: %d/%d capability groups pass", siteId, passed, total)
}

// ---- 组装与校验 ----

// buildRow 校验表单并组装新站点行（Create 专用）：结算方式与模块勾选在
// 此定档——方式白名单、模块白名单、方式↔模块硬约束一次收口。
func (e *Sites) buildRow(c dto.SiteControl, by int, byName string) (*models.Site, *siteCredential, error) {
	name := strings.TrimSpace(c.Name)
	if name == "" || len([]rune(name)) > siteNameMax {
		return nil, nil, verrf("请填写站点名称（最多 64 个字符）")
	}
	if !models.ValidPlatform(c.Platform) {
		return nil, nil, verrf("平台类型不在支持范围")
	}
	settleMode := c.SettleMode
	if settleMode == "" {
		settleMode = models.SettleModeLog // 缺省 = 日志结算（现行口径，与列默认一致）
	}
	if !models.ValidSettleMode(settleMode) {
		return nil, nil, verrf("结算方式不在支持范围")
	}
	modules, err := normalizeSiteModulesFor(settleMode, c.Modules)
	if err != nil {
		return nil, nil, err
	}
	baseUrl := NormalizeBaseUrl(c.BaseUrl)
	if err := ValidateBaseUrl(baseUrl); err != nil {
		return nil, nil, err
	}
	cred, err := buildCredential(c.Platform, c)
	if err != nil {
		return nil, nil, err
	}
	modulesJSON, err := json.Marshal(modules)
	if err != nil {
		return nil, nil, err
	}
	row := &models.Site{
		Name: name, BaseUrl: baseUrl, Platform: c.Platform, Enabled: true,
		Modules: string(modulesJSON), SettleMode: settleMode,
		CreateBy: by, UpdateBy: by, UpdatedName: byName, Version: 1,
	}
	return row, cred, nil
}

// normalizeSiteModulesFor 校验模块勾选并复核结算方式的硬约束：log 必含
// 日志读取（日志结算是按日志明细算的）、quota_daily 必含渠道读取（收盘
// 差值靠渠道清单快照）。空勾选 = 全开。
func normalizeSiteModulesFor(settleMode string, in []string) ([]string, error) {
	if len(in) == 0 {
		return append([]string(nil), models.SiteModules...), nil // 空勾选 = 全开
	}
	modules, err := models.NormalizeSiteModules(in)
	if err != nil {
		return nil, verrf("模块勾选不在支持范围")
	}
	// 结算方式的最低接口组合（用户口径 2026-12-12）：两种方式都必含分组；
	// 方式1 必含日志读取、方式2 必含渠道读取。修改渠道/禁用启用/状态回读
	// 不在最低组合——站点不支持时相应功能降级，不挡推送与结算。
	missing := make([]string, 0, 2)
	for _, m := range models.SiteModulesRequiredBySettleMode(settleMode) {
		found := false
		for _, got := range modules {
			if got == m {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, m)
		}
	}
	if len(missing) > 0 {
		names := make([]string, 0, len(missing))
		for _, m := range missing {
			names = append(names, siteModuleLabel(m))
		}
		return nil, verrf("「%s」模块不可取消勾选：该结算方式的最低接口组合依赖它", strings.Join(names, "」「"))
	}
	return modules, nil
}

// siteModuleLabel 模块键的用户面名称（校验文案用）。
func siteModuleLabel(m string) string {
	switch m {
	case models.SiteModuleLogRead:
		return "日志读取"
	case models.SiteModuleStateRead:
		return "渠道读取"
	case models.SiteModuleCatalog:
		return "分组（模型目录）"
	}
	return m
}

// siteEnabledModules 站点启用的可选模块键列表（探针过滤入参）：按白名单
// 序输出，未勾选组不进计划。
func siteEnabledModules(row models.Site) []string {
	enabled := models.ParseSiteModules(row.Modules)
	out := make([]string, 0, len(models.SiteModules))
	for _, m := range models.SiteModules {
		if enabled[m] {
			out = append(out, m)
		}
	}
	return out
}

// siteSaveProbe 保存/测试时的现场探测分流：渠道读取模块启用时 Ping（读
// 渠道——推送前链路的真验证），未启用改走 PingAuth（认证轻探测：读渠道
// 不在该站点的启用范围，不越权调用）。
func siteSaveProbe(ctx context.Context, client platform.SiteAPI, mods map[string]bool) error {
	if mods[models.SiteModuleStateRead] {
		return client.Ping(ctx)
	}
	return client.PingAuth(ctx)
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

// checkUnique 名称与地址的唯一性预检（excludeId 供 Update 排除自身）。
// 唯一性口径是**启用站点之间**（2026-12-12）：禁用站点不占名字/地址——
// 「停用旧站 → 新建正确口径的新站」的选错兜底路径依赖这一点；重新启用
// 时由 SetStatus 的冲突检查把关。名称冲突先报——它是表单第一项。
func (e *Sites) checkUnique(ctx context.Context, name, baseUrl string, excludeId int) error {
	q := func(col string, val string) *gorm.DB {
		q := e.Orm.WithContext(ctx).Model(&models.Site{}).
			Where(col+" = ?", val).
			Where("enabled = ?", true)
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
func (e *Sites) clientFor(row models.Site) (platform.SiteAPI, error) {
	box, err := requireMasterBox()
	if err != nil {
		return nil, err
	}
	return SiteClient(e.Orm, box, row)
}

// SiteClient 用行上已保存的凭据组 client——站点模块内共享的组连接入口
// （Test 与看板 runner 同源）：按平台描述符注册表组装（凭据槽投影 +
// Build），会话持久化由描述符声明（newapi_login=true），持久化的会话先
// 被领养，认证链从复用开始。主密钥缺失/凭据解不开按调用方的错误口径上
// 抛（service 的 ValidationError 固定文案 / board 视为该站点本轮不可用）。
func SiteClient(orm *gorm.DB, box *secret.Key, row models.Site) (platform.SiteAPI, error) {
	cred, err := openCredential(box, row.Id, row.Credential)
	if err != nil {
		return nil, err
	}
	return buildFor(row.BaseUrl, cred, platform.PlatformHooks{
		SessionStore: siteSessionStore(orm, box, row.Id, row.Version),
	})
}

// clientForCredential 用未落库的明文凭据组 client（Create/Update 探测用）：
// 查平台注册表组装，不接会话持久化（无行可回写）。
func clientForCredential(baseUrl string, cred *siteCredential) (platform.SiteAPI, error) {
	return buildFor(baseUrl, cred, platform.PlatformHooks{})
}

// buildFor 按平台描述符注册表组装 SiteAPI：解封凭据 → 描述符 → 凭据槽
// 投影 → Build。未注册的平台键按固定文案拒绝。
func buildFor(baseUrl string, cred *siteCredential, hooks platform.PlatformHooks) (platform.SiteAPI, error) {
	desc, ok := platform.Descriptor(cred.Kind)
	if !ok {
		return nil, verrf("平台类型不在支持范围")
	}
	return desc.Build(baseUrl, projectCreds(cred, desc.Slots), hooks)
}

// projectCreds 把密封凭据按平台凭据槽 schema 投影成 Build 入参（槽键即
// 密封 JSON 字段名：token/username/password）。
func projectCreds(cred *siteCredential, slots []platform.CredentialSlot) map[string]string {
	m := make(map[string]string, len(slots))
	for _, s := range slots {
		switch s.Key {
		case "token":
			m[s.Key] = cred.Token
		case "username":
			m[s.Key] = cred.Username
		case "password":
			m[s.Key] = cred.Password
		}
	}
	return m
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
func (e *Sites) adoptSession(box *secret.Key, row *models.Site, client platform.SiteAPI) {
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
	enabled := siteEnabledModules(r)
	return dto.SiteView{
		Id: r.Id, Name: r.Name, BaseUrl: r.BaseUrl, Platform: r.Platform,
		Enabled: r.Enabled, CredentialSet: len(r.Credential) > 0,
		SettleMode: r.SettleMode, Modules: enabled,
		UpdatedAt: r.UpdatedAt.Unix(), UpdatedName: r.UpdatedName,
	}
}
