package models

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"go-admin/common/models"
)

// 站点平台白名单：站点管理页新建/编辑表单的平台类型二选一。两者都是标准
// New API，差别只在凭据形态——token 是静态令牌（站点侧生成的访问令牌，
// 原样作 Bearer 用）；login 是管理员账号密码（登录换 15 分钟 JWT + 30 天
// 刷新链，由连接器缓存续期，见 service/newapi）。
const (
	PlatformNewAPIToken = "newapi_token"
	PlatformNewAPILogin = "newapi_login"
)

// SitePlatforms 是白名单的展示顺序，也是唯一收的 platform 取值。
var SitePlatforms = []string{PlatformNewAPIToken, PlatformNewAPILogin}

// ValidPlatform 报一个 platform 是否在白名单内。
func ValidPlatform(p string) bool { return slices.Contains(SitePlatforms, p) }

// 结算方式白名单（建站时选定，保存后不可改——换方式须删站重加，基线
// 才能干净地落在添加时刻）：
//   - log：按同步日志明细 × 折扣链（分组 > 规则 > 面值）逐模型出账（现行）。
//   - quota_daily：按渠道累计用量每日收盘差值出账——结算消耗 = 今天收盘
//     − 昨天收盘，折扣取站点规则模型按同一折扣链解析后的最大值。
const (
	SettleModeLog        = "log"
	SettleModeQuotaDaily = "quota_daily"
)

// SettleModes 是白名单的展示顺序，也是唯一收的 settle_mode 取值。
var SettleModes = []string{SettleModeLog, SettleModeQuotaDaily}

// ValidSettleMode 报一个结算方式是否在白名单内。
func ValidSettleMode(m string) bool { return slices.Contains(SettleModes, m) }

// 可选模块 API 的稳定键（与探针能力组键同字面，前端勾选框按它渲染）：
//   - logRead：日志读取（导出流+分页）——方式1结算与日志明细页的原料。
//   - stateRead：渠道读取（清单/详情）——状态回读与方式2收盘快照的原料。
//   - board：用量统计（站点 stat/聚合）——结算对账读数的原料。
//   - catalog：模型目录（分组/可用模型实时拉取）——缺席走缓存/本地目录兜底。
//
// 必要模块（status / auth / pushWrite）不在此列：始终可用、始终探测，
// 不进勾选框。
const (
	SiteModuleLogRead   = "logRead"
	SiteModuleStateRead = "stateRead"
	SiteModuleBoard     = "board"
	SiteModuleCatalog   = "catalog"
)

// SiteModules 是可选模块的展示顺序，也是勾选框唯一收的取值。
var SiteModules = []string{SiteModuleLogRead, SiteModuleStateRead, SiteModuleBoard, SiteModuleCatalog}

// ValidSiteModule 报一个模块键是否在白名单内。
func ValidSiteModule(m string) bool { return slices.Contains(SiteModules, m) }

// SiteModulesRequiredBySettleMode 返回某结算方式强制启用的模块清单（表单
// 上表现为「勾了禁用」，落库前在此复核）：
//   - 两种方式都必含分组（catalog）——推送规则的分组/模型取数源，用户口径
//     「分组」在最低接口组合里；
//   - 方式1 必含日志读取（按日志明细出账，缺了无数据源）；
//   - 方式2 必含渠道读取（收盘差值靠渠道清单快照，缺了无数据源）。
//     修改渠道（重推/换钥）、渠道禁用启用、渠道状态回读阶梯不在最低组合，
//     站点不支持时相应功能降级，不挡结算与推送。
func SiteModulesRequiredBySettleMode(mode string) []string {
	if mode == SettleModeQuotaDaily {
		return []string{SiteModuleStateRead, SiteModuleCatalog}
	}
	return []string{SiteModuleLogRead, SiteModuleCatalog}
}

// ParseSiteModules 把 sites.modules JSON 文本解析成启用模块集合；空/非法
// 视为全开（存量站点在加列前的行为不变）。
func ParseSiteModules(modulesJSON string) map[string]bool {
	if strings.TrimSpace(modulesJSON) == "" {
		return allSiteModules()
	}
	var list []string
	if err := json.Unmarshal([]byte(modulesJSON), &list); err != nil {
		return allSiteModules()
	}
	out := make(map[string]bool, len(SiteModules)+len(list))
	for _, m := range list {
		if ValidSiteModule(m) {
			out[m] = true
		}
	}
	return out
}

// NormalizeSiteModules 校验并归并勾选结果：白名单外的键直接拒绝（不静默
// 丢弃——前端与后端的模块清单漂移要在保存时暴露），去重保序。
func NormalizeSiteModules(in []string) ([]string, error) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, m := range in {
		if !ValidSiteModule(m) {
			return nil, fmt.Errorf("unknown site module %q", m)
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out, nil
}

func allSiteModules() map[string]bool {
	out := make(map[string]bool, len(SiteModules))
	for _, m := range SiteModules {
		out[m] = true
	}
	return out
}

// Site 是一个待对接的 New API 站点（nasub_site，「配置与运维 · 站点管理」
// 页维护）。它是后续推送动作的目标清单：**已禁用的站点不再被推送**——
// 推送方取目标时按 enabled = 1 过滤，这里的开关立即生效，不需要任何
// 重载动作。
//
// Credential 与 LoginSession 都是密封密文（service/secret，AAD 绑定
// site:<id>:<列>），任何 API 都不回显，页面上只有「已设置」布尔。
// LoginSession 是账号密码站点的登录会话（JWT + 轮换刷新链）：持久化它
// 是 Token 复用的一半——重启后连接器接着同一会话续期，不重复登录（站点
// 登录接口限流且有会话数上限）；另一半是进程内的缓存复用，在 service/newapi。
type Site struct {
	models.Model
	// Name / BaseUrl 在**启用站点之间**唯一（应用层 checkUnique + 启用动作
	// 的冲突检查收口，DB 索引为普通索引）：结算方式建站后不可改，选错的
	// 处理路径是「停用旧站 → 新建正确口径的新站」，新站常复用旧站的名称
	// 与地址——禁用行不阻塞登记，重新启用时才做冲突检查。
	Name         string `gorm:"size:64;index;comment:站点名称"`
	BaseUrl      string `gorm:"size:255;index;comment:站点地址"` // 归一形（去尾斜杠）
	Platform     string `gorm:"size:24;comment:平台类型"`              // newapi_token / newapi_login
	Enabled      bool   `gorm:"default:true;comment:启用"`           // 停用即不再推送
	Credential   []byte `gorm:"comment:凭据密文"`
	LoginSession []byte `gorm:"comment:登录会话密文"`
	// 上游分组缓存：站点真实分组接口（GET /api/group/）最近一次的结果，
	// JSON 数组文本；改地址即作废（分组属于旧地址）。FetchedAt 是 unix 秒，
	// 0 = 未取过。
	GroupsJSON      string `gorm:"comment:上游分组缓存JSON"`
	GroupsFetchedAt int64  `gorm:"comment:分组拉取时间unix秒"`
	UpdatedName     string `gorm:"size:64;comment:最近修改人"` // 写路径随手冗余，免 join sys_user
	Version         int    `gorm:"comment:乐观锁"`           // 会话落库的版本栅栏用
	// Proxy 是管理调用的出口代理（http(s):// 或 socks5(h)://，可含账号密码；
	// 空 = 直连）——推送、状态对账、日志同步的全部站点调用走它。
	Proxy string `gorm:"size:255;comment:管理调用出口代理"`
	// QuotaPerUnit 是站点的配额换算单位（多少 quota = 1 美元）：看板轮从
	// /api/status 回写；0 = 未取过，读侧按 new-api 默认 500000 兜底。
	QuotaPerUnit       float64 `gorm:"default:0;comment:配额换算单位(看板轮回写)"`
	// Modules 是可选模块 API 的启用清单（JSON 数组文本，键见 SiteModule*）：
	// 空/非法 = 全开（存量站点加列前行为不变）。探针只测启用组，运行时
	// 只调启用模块——必要模块（status/auth/pushWrite）不入清单、始终可用。
	Modules string `gorm:"type:text;comment:启用模块API JSON数组"`
	// SettleMode 是结算方式（建站选定后不可改）：log=日志明细×折扣链
	// （现行默认）；quota_daily=渠道累计用量每日收盘差值。
	SettleMode    string `gorm:"size:16;not null;default:log;comment:结算方式log/quota_daily"`
	StateScanPage int    `gorm:"not null;default:0;comment:渠道状态跨轮扫描下一页"`
	StateScanToken     string  `gorm:"size:64;not null;default:'';comment:渠道状态扫描代际"`
	StateScanStartedAt int64   `gorm:"not null;default:0;comment:渠道状态扫描开始时间"`
	StateReadNextAt    int64   `gorm:"not null;default:0;index;comment:下次渠道状态回读时间"`
	models.ControlBy
	models.ModelTime
}

func (*Site) TableName() string    { return "nasub_site" }
func (e *Site) GetId() interface{} { return e.Id }
