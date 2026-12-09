package service

import "sync"

// ErrCodes 是 nasub 业务错误的稳定错误码注册表：code → 默认中文文案（与各
// 服务里 ValidationError 的原文逐字一致）。apis 出口按文案反查出 code
// 写进 X-Nasub-Error-Code 响应头，前端按 code 做英文映射——文案随后端演进
// 改动时只需同步本表（errcode_test 会对每条中文做源码存在性检查，防陈旧）。
//
// 收录口径：静态、用户可触发的业务/表单错误全收；带 %d/%s 动态数字的文案
// 无法反查，不收录（前端回退原文）。
var ErrCodes = map[string]string{
	// ── 播报 ──
	"broadcast.not_found":   "播报不存在或已删除",
	"broadcast.title_need":  "请填写播报标题",
	"broadcast.title_len":   "标题最多 64 个字符",
	"broadcast.content_len": "内容最多 255 个字符",

	// ── 模型配置 ──
	"modelconfig.type_need":    "请先选择渠道类型",
	"modelconfig.type_unknown": "渠道类型不受支持",
	"modelconfig.name_need":    "请填写模型名",
	"modelconfig.name_len":     "模型名最多 128 个字符",
	"modelconfig.batch_limit":  "一次最多添加 100 个模型",
	"modelconfig.ids_need":     "请选择要操作的模型",
	"modelconfig.not_found":    "模型不存在或已删除",

	// ── 站点 ──
	"site.not_found":          "站点不存在或已删除",
	"site.name_need":          "请填写站点名称（最多 64 个字符）",
	"site.url_format":         "地址须为 http(s) 完整地址，且不含用户信息",
	"site.platform_invalid":   "平台类型不在支持范围",
	"site.platform_locked":    "平台类型创建后不可修改",
	"site.token_need":         "请填写访问令牌",
	"site.token_len":          "访问令牌过长",
	"site.login_need":         "请填写登录账号（最多 64 个字符）",
	"site.pass_need":          "请填写登录密码（最多 256 个字符）",
	"site.credential_need":    "地址变更需同时填写新凭据",
	"site.name_dup":           "站点名称已存在",
	"site.url_dup":            "站点地址已存在",
	"site.proxy_invalid":      "代理地址须为 http(s):// 或 socks5(h)://host[:port]（可含账号密码）",
	"site.master_key":         "主密钥未配置，无法保存凭据（配置 NASUB_MASTER_KEY）",
	"site.decrypt_failed":     "配置无法解密，主密钥可能已更换，请重新填写全部连接信息",
	"site.probe_2fa":          "该账号开启了两步验证，账号密码无法对接，请改用「Bearer Token」类型",
	"site.probe_backoff":      "站点登录会话数达上限，请稍后再试",
	"site.probe_rate_limited": "站点限流，请稍后再试",
	"site.probe_rejected":     "凭据未通过站点验证（令牌无效或账号密码错误）",
	"site.probe_unavailable":  "站点暂时不可用，请稍后再试",
	"site.probe_unreachable":  "站点不可达或地址有误",

	// ── 站点推送规则 ──
	"site.rule_not_found":    "推送规则不存在",
	"site.rule_type_unknown": "渠道分类不存在或已停用",
	"site.rule_type_dup":     "该渠道分类已添加过推送规则",
	"site.rule_group_need":   "请选择上游分组",
	"site.rule_group_len":    "分组名过长",
	"site.rule_split_range":  "分流须为 1 至 10 的整数",
	"site.rule_rate_range":   "折扣须在 0 至 2 之间（0.1 = 一折）",
	"site.rule_models_limit": "模型明细最多 500 个",
	"site.rule_model_len":    "模型明细的模型名最多 128 个字符",

	// ── 渠道分类目录 ──
	"channeltype.value_need":   "请填写分类标识",
	"channeltype.value_format": "分类标识须为小写字母开头，只含小写字母/数字/下划线",
	"channeltype.value_dup":    "分类标识已存在",
	"channeltype.name_need":    "请填写显示名（最多 64 个字符）",
	"channeltype.not_found":    "渠道分类不存在或已删除",
	"channeltype.typecode":     "类型码须为 0 或正整数（0 = 未配置）",

	// ── 子供应商 ──
	"subsupplier.name_need":    "请填写用户名（最多 32 个字符）",
	"subsupplier.name_dup":     "用户名已存在",
	"subsupplier.pass_need":    "请填写密码（6 至 64 个字符）",
	"subsupplier.pass_range":   "密码须为 6 至 64 个字符（留空则不修改）",
	"subsupplier.nick_len":     "昵称最多 64 个字符",
	"subsupplier.role_missing": "子供应商角色未初始化（请先执行数据库迁移）",
	"subsupplier.not_found":    "子供应商不存在",
	"subsupplier.not_supplier": "该账号不是子供应商",
	// 工作台创建子供应商的调用者门槛（nasub 前缀域外文案同理：静态文案
	// 须在此登记，前端 errorI18n 才能按 code 映射英文）。
	"subsupplier.caller_not_supplier": "仅供应商可以创建子供应商",
	"subsupplier.caller_is_sub":       "子供应商不能再创建子供应商",

	// ── 供应商 ──（账号字段的通用文案与子供应商共用同一批中文，反查走
	// subsupplier.* 的码；此处只收供应商独有的文案）
	"supplier.role_missing":  "供应商角色未初始化（请先执行数据库迁移）",
	"supplier.group_need":    "请选择折扣分组",
	"supplier.group_invalid": "折扣分组不存在或已停用",
	"supplier.not_found":     "供应商不存在",
	"supplier.not_supplier":  "该账号不是供应商",

	// ── 上传密钥 ──（分类停用/不存在沿用 site.rule_type_unknown 的同文案，
	// 不重复注册——文案反查共享一个码）
	"supplykey.type_code":        "该分类未配置类型码，无法推送，请联系管理员补全",
	"supplykey.label_invalid":    "标签须为 1–40 个字符且不含控制字符（留空则自动生成）",
	"supplykey.key_need":         "请粘贴密钥",
	"supplykey.key_too_big":      "密钥文本过大（上限 64KB）",
	"supplykey.single_multi":     "单个上传只能填一个密钥（多把密钥请用批量上传，多行 JSON 凭据除外）",
	"supplykey.line_limit":       "一次最多上传 50 把密钥",
	"supplykey.mode_invalid":     "mode 只能为 single 或 batch",
	"supplykey.requestid_len":    "幂等键过长（最多 64 个字符）",
	"supplykey.no_match":         "没有启用的站点规则可推送该分类",
	"supplykey.submit_not_found": "提交不存在",

	// ── 渠道管理（行级启停/测试共用文案面） ──
	"supplykeychannel.not_found":      "渠道不存在",
	"supplykeychannel.not_created":    "渠道尚未建成，无法改状态",
	"supplykeychannel.remote_deleted": "站点渠道已删除，无法改状态",

	// ── 请求日志管理（后台全局明细） ──
	"adminlog.time_invalid": "时间范围不合法",

	// ── 折扣分组 ──
	"discountgroup.not_found":      "折扣分组不存在或已删除",
	"discountgroup.name_need":      "请填写分组名称",
	"discountgroup.name_len":       "分组名称最多 64 个字符",
	"discountgroup.name_dup":       "分组名称已存在",
	"discountgroup.priority_range": "优先级须为 0 至 9999 的整数",
	"discountgroup.weight_range":   "权重须为 0 至 9999 的整数",
	"discountgroup.type_unknown":   "折扣项的渠道类型不受支持",
	"discountgroup.model_need":     "折扣项缺少模型名",
	"discountgroup.model_len":      "折扣项的模型名最多 128 个字符",
	"discountgroup.rate_range":     "折扣须在 0 至 99 之间（0.1 = 一折，1 = 面值）",

	// ── 结算记录（按天按模型的日账单，只读面） ──
	// 通用文案「时间范围不合法」「供应商不存在」沿用 adminlog/supplier 的
	// 码；这里只收结算独有的文案。
	"settlement.bill_not_found": "账单不存在或已删除",
	"settlement.date_invalid":   "账单日期不合法（应为 2006-01-02）",
	"settlement.date_partial":   "账单日期范围须两端齐全",
}

var (
	onceErrReverse sync.Once
	errReverse     map[string]string
)

// ErrorCodeOf 把一条业务错误文案反查成稳定错误码（未收录返回空串）。反查表
// 由注册表派生一次；apis 出口据此写 X-Nasub-Error-Code，前端按 code 做英文
// 映射——文案演进只需同步本表（errcode_test 会做源码存在性检查防陈旧）。
func ErrorCodeOf(msg string) string {
	onceErrReverse.Do(func() {
		errReverse = make(map[string]string, len(ErrCodes))
		for code, zh := range ErrCodes {
			errReverse[zh] = code
		}
	})
	return errReverse[msg]
}
