package models

import (
	"slices"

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
	Name         string `gorm:"size:64;uniqueIndex;comment:站点名称"`
	BaseUrl      string `gorm:"size:255;uniqueIndex;comment:站点地址"` // 归一形（去尾斜杠）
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
	StateScanPage      int     `gorm:"not null;default:0;comment:渠道状态跨轮扫描下一页"`
	StateScanToken     string  `gorm:"size:64;not null;default:'';comment:渠道状态扫描代际"`
	StateScanStartedAt int64   `gorm:"not null;default:0;comment:渠道状态扫描开始时间"`
	StateReadNextAt    int64   `gorm:"not null;default:0;index;comment:下次渠道状态回读时间"`
	models.ControlBy
	models.ModelTime
}

func (*Site) TableName() string    { return "nasub_site" }
func (e *Site) GetId() interface{} { return e.Id }
