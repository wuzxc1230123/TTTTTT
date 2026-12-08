package service

import "sync"

// ErrCodes 是 nasub 业务错误的稳定错误码注册表：code → 默认中文文案（与各
// 服务里 ValidationError/errf 的原文逐字一致）。apis 出口按文案反查出 code
// 写进 X-Nasub-Error-Code 响应头，前端按 code 做英文映射——文案随后端演进
// 改动时只需同步本表（errcode_test 会对每条中文做源码存在性检查，防陈旧）。
//
// 收录口径：静态、用户可触发的业务/表单错误全收；带 %d/%s 动态数字的文案
// 无法反查，不收录（前端回退原文）。
var ErrCodes = map[string]string{
	// ── 供应商/子供应商/账号 ──
	"user.not_found":              "用户不存在",
	"user.not_supplier":           "所选用户不是供应商",
	"user.not_supplier_alt":       "该用户不是供应商",
	"user.name_taken":             "用户名已存在",
	"user.name_len":               "用户名须为 3–64 个字符",
	"user.password_len":           "密码须为 6–128 个字符",
	"user.nickname_required":      "昵称必填且不超过 128 个字符",
	"user.already_supplier":       "该用户已是供应商",
	"user.cannot_disable_self":    "不能停用当前登录账号",
	"supplier.type_invalid":       "类型只能是供应商或总供应商（子供应商由总供应商创建）",
	"supplier.role_missing":       "供应商角色未配置，请先执行菜单初始化",
	"supplier.role_no_menus":      "供应商角色还没有任何菜单授权，请先配置",
	"supplier.sub_role_missing":   "子供应商角色未配置，请先执行角色初始化迁移",
	"supplier.sub_role_no_menus":  "子供应商角色还没有任何菜单授权，请先执行角色初始化迁移",
	"supplier.target_role_bad":    "目标角色未配置或没有任何菜单授权，请先执行菜单初始化",
	"supplier.has_subs_unmake":    "该总代名下还有子供应商，先移除子供应商再取消供应商身份",
	"supplier.has_subs_demote":    "该总代名下还有子供应商，先移除子供应商再改回供应商",
	"supplier.has_supplies":       "该供应商名下还有上传批次（渠道主表），不能取消供应商身份",
	"supplier.has_channels":       "该供应商名下还有渠道（含已删除的），不能取消供应商身份",
	"supplier.has_settlements":    "该供应商已有结账记录，不能取消供应商身份",
	"supplier.workspace_missing":  "供应商工作台菜单尚未配置，无法设为供应商",
	"sub.not_owned":               "子供应商不存在或不归属本总代",
	"sub.type_locked":             "子供应商的类型不可修改（归属其总代）",
	"sub.master_only_manage":      "仅总供应商可以管理子供应商",
	"sub.master_only_create":      "仅总供应商可以创建子供应商",
	"sub.master_only_update":      "仅总供应商可以修改子供应商",

	// ── 结算/账单 ──
	"settle.bill_missing_or_settled": "勾选的账单不存在、不属于该供应商或已结算",
	"settle.bill_conflict":           "勾选的账单已被结算，请刷新后重试",
	"settle.bill_state_changed":      "账单状态已变更，请刷新后重试",
	"settle.amount_negative":         "金额须为非负数（负数仅用于冲销已有记录）",
	"settle.amount_range":            "金额须在 -10^12 至 10^12 之间",
	"settle.rate_range":              "汇率须在 0.1 至 100 之间（0 表示未填）",
	"settle.note_len":                "备注不超过 200 个字符",
	"settle.period_future":           "结算期间不能晚于当前时间",
	"reversal.amount_positive":       "冲销金额须为负数",
	"reversal.missing":               "被冲销的记录不存在",
	"reversal.not_owned":             "被冲销的记录不属于该供应商",
	"reversal.of_reversal":           "冲销记录不能再被冲销，请冲销原记录",
	"reversal.with_bills":            "冲销不能同时勾选账单",
	"reversal.no_own_rate":           "该用户在此分组没有自己的特殊折扣（生效值可能是总代家族折扣，请在总代处操作）",

	// ── 折扣申请/审批/分组 ──
	"rates.suppliers_only":     "仅供应商可以申请折扣",
	"rates.rate_range":         "折扣须在 0 至 1000 之间（1 = 按面额结算）",
	"rates.reason_len":         "申请说明不超过 200 个字符",
	"rates.review_note_len":    "审批备注不超过 200 个字符",
	"apply.missing":            "申请不存在",
	"apply.voided":             "该申请已作废，无法审批",
	"apply.reviewed":           "该申请已审批，不能重复处理",
	"apply.state_changed":      "该申请状态已变更，请刷新后重试",
	"group.not_found":          "分组不存在",
	"group.missing_or_deleted": "分组不存在或已删除",
	"group.disabled_apply":     "分组已停用，无法申请其折扣",
	"group.disabled_set":       "分组已停用，无法设定折扣",

	// ── 播报 ──
	"broadcast.not_found":  "播报不存在或已删除",
	"broadcast.title_need": "请填写播报标题",
	"broadcast.title_len":  "标题最多 64 个字符",
	"broadcast.content_len": "内容最多 255 个字符",

	// ── 站点/模板/分组/模型（后台管理面） ──
	"pool.not_found":          "站点不存在",
	"pool.unreachable":        "站点不存在或连接不可用",
	"pool.addr_empty":         "地址为空",
	"pool.addr_invalid":       "地址须为 http(s):// 或 socks5(h)://host:port（可含账号密码）",
	"template.not_found":      "模板不存在",
	"template.name_taken":     "模板名称已被使用",
	"template.name_exists":    "模板名称已存在",
	"template.name_occupied":  "模板名称已被一个已删除的模板占用，请换一个名称",
	"template.pool_locked":    "模板站点不可修改，请保持原站点或新建模板",
	"template.pool_missing":   "模板绑定的站点不存在，无法启用",
	"template.pool_no_new":    "模板绑定的站点已停止接收新渠道，无法启用；请先启用站点",
	"template.pool_unreach":   "模板绑定的站点连接不可用，无法启用；请稍后重试",
	"template.model_name_len": "模型名须为 1–128 个字符",
	"template.models_empty":   "可用模型范围不能为空：至少选择一个模型",
	"template.models_required": "清单不能为空：该类型必须保留可选模型（如需还原名单请重置数据）",
	"template.models_min_on":  "至少保留一个启用中的模型：清单不允许全部停用",
	"template.models_all_off": "至少选择一个模型",
	"template.read_disabled_models_failed": "读取停用模型失败，请稍后重试",
	"group.name_required":     "分组名不能为空",
	"group.name_len":          "分组名不能超过 40 个字符",
	"group.note_len":          "备注不能超过 40 个字符",

	// ── 代理池 ──
	"proxy.not_found":        "代理不存在或已删除",
	"proxy.none_valid":       "没有可入库的代理（全部非法或重复）",
	"proxy.none_submitted":   "至少提交一条代理",
	"proxy.addr_scheme":      "代理只支持 http/https/socks5/socks5h 地址，如 socks5://user:pass@host:1080",
	"proxy.private_blocked":  "不允许内网/回环代理地址，请填写公网可达的代理",

	// ── 上号/批次（channels/create/supplies 域） ──
	"supply.user_out_of_scope":      "供应商只能为自己上号",
	"supply.group_missing":          "所选渠道分组不存在或已停用，请重新选择",
	"supply.group_type_mismatch":    "渠道分组 %s 不属于所选分类，请重新选择",
	"supply.group_no_templates":     "渠道分组 %s 下没有启用的模板，请联系管理员",
	"supply.label_required":         "批次名称（标识）不能为空",
	"supply.label_invalid":          "批次名称（标识）须为 1–40 个字符且不含控制字符",
	"supply.key_empty_or_too_large": "密钥不能为空且不超过 64KB",
	"supply.key_too_large":          "密钥过长（最多 64KB）",
	"supply.mode_invalid":           "mode 只能为 single、batch 或 multi_to_single",
	"supply.multi_key_mode_invalid": "multi_key_mode 只能为 random 或 polling",
	"supply.single_key_limit":       "单个添加只能填一个密钥，多个密钥请选择批量添加或多密钥聚合",
	"supply.single_for_vertex":      "Vertex AI API 密钥模式只支持单个上号",
	"supply.codex_single_only":      "Codex 渠道只支持单个添加",
	"supply.proxy_one_line":         "匹配上号的代理只支持填一行（全部命中共用），留空则直连",
	"supply.batch_mode_mismatch":    "匹配上号只支持单个上传或批量上传（聚合）",
	"supply.proxy_in_extra":         "出口代理与 RPM 保护请用上号表单的专用字段（proxy / rpm），不接受 extra.setting",
	"supply.proxy_in_extra_edit":    "出口代理与 RPM 保护请用编辑表单的专用字段（proxy / rpm），不接受 extra.setting",
	"supply.rpm_negative":           "RPM 上限不能为负数",
	"supply.rpm_ramp_range":         "RPM 爬坡时间须在 0–60 分钟",
	"supply.rpm_needs_limit":        "配置了爬坡时间就必须启用 RPM 上限",
	"supply.key_mode_aws_only":      "key_mode 仅 AWS 渠道支持",
	"supply.key_mode_invalid":       "key_mode 只能为 bedrock 或 claude_proxy",
	"supply.aws_base_url_required":  "AWS 渠道需要填写 Base URL（extra.base_url）",
	"supply.aws_key_format":         "AWS 密钥格式须为 密钥,BaseURL",
	"supply.azure_base_url_required": "Azure 渠道需要填写资源地址（extra.base_url）",
	"supply.type_unsupported_vendor": "不支持的供应商类型（仅 OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI）",
	"supply.type_unsupported_channel": "不支持的渠道类型（仅 OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI）",
	"supply.other_config_required":  "该渠道类型需要填写版本/区域等配置（extra.other）",
	"supply.addr_follows_template":  "该类型地址随模板下发，不接受上号时填写",
	"supply.no_model_intersection":  "所选模型与该分类的启用模板无交集",
	"supply.type_closed":            "该分类未开放",
	"supply.supply_not_found":       "批次不存在",
	"supply.retry_not_found":        "要补齐的批次不存在",
	"supply.retry_replay_conflict":  "要重试的提交不存在",
	"supply.replay_id_reused":       "该提交标识已被另一次内容不同的提交使用，请重新生成后再提交",
	"supply.nothing_to_update":      "没有可修改的内容（密钥与上号配置均为空）",
	"supply.all_push_failed":        "全部命中推送失败",
	"supply.model_out_of_scope":     "模型不在可选范围内",
	"supply.model_not_in_channel":   "模型不在该渠道的清单里",
	"supply.template_gone_for_models": "渠道模板已删除或未配置模型，无法调整模型范围",
	"supply.no_intersecting_models": "该模板没有与所选模型相交的模型",
	"supply.batch_already_present":  "该批次的命中都已在，无需补齐",
	"supply.resync_in_progress":     "已有全量复刻在进行中",
	"supply.resync_denied":          "仅全部数据管理员可触发全量复刻",
	"supply.resync_view_denied":     "无权查看全量复刻",

	// ── 渠道操作/状态（channels 域） ──
	"channel.not_found":            "渠道不存在",
	"channel.pushing":              "渠道正在推送到站点，请稍后再试",
	"pool.down_retry_later":        "站点暂时不可用，请稍后再试",
	"channel.gone":                 "渠道已在 new-api 删除",
	"channel.push_failed":          "渠道推送到站点失败，请联系管理员重试",
	"channel.no_placement_on_site": "该渠道在此站点没有可用的投放",
	"newapi.rate_limited":          "new-api 限流，请约 3 分钟后再试",
	"newapi.unavailable":           "new-api 暂时不可用",
	"channel.create_failed_no_repush": "该渠道当时未能推送到站点，站点上没有它可改；系统不保存密钥，无法在这里补推，请用同一把密钥重新上号",
	"channel.create_failed_reonboard": "系统不保存密钥，该渠道当时未能推送到站点，无法补推；请用同一把密钥重新上号，或联系管理员处理",
	"channel.status_invalid":       "status 只能为 1 或 2",
	"channel.not_synced_yet":       "渠道刚创建，new-api 尚未同步，请稍后再试",
	"channel.test_needs_key_read":  "站点不支持读取渠道密钥，无法直接测官方",
	"channel.test_no_key_returned": "站点未返回渠道密钥，无法直接测官方",
	"channel.test_key_guarded":     "该站点的渠道密钥受二次安全验证保护（仅 root 账号过两步验证可读），无法直接测官方，请改用「经 New API 测试」",
	"channel.test_not_online":      "渠道未在站点上线，无法直接测官方",
	"channel.adopt_state_unreadable": "站点状态尚不可读（无快照），无法采纳",
	"channel.remote_blocks_disable": "远端平台不允许自助禁用/删除该渠道（供应商账号权限限制），请联系平台管理员处理",
	"channel.pool_no_new_retry":    "该渠道所在站点已停止接收新渠道，暂不能重试推送，请先启用站点",
	"channel.placement_not_failed": "该投放未失败，无法重试",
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
