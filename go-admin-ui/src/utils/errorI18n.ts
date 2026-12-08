import { i18n } from '@/lang'

/**
 * 后端业务错误文案的翻译层。
 *
 * nasub 的业务校验错误是服务端拼接的中文字符串（ValidationError），框架的
 * `{code,msg}` 信封把它们原样送到前端——en-US 用户在拦截器 toast 里看到的
 * 就是中文原文。完整的解法是后端下发稳定错误码；在那之前，这里按「已知
 * 中文文案 → 英文」的映射表翻译最常见的静态消息：
 *
 *   - 只覆盖**静态**文案：带 %d/%.2f 之类动态数字的消息无法精确匹配，回退
 *     中文原文（宁缺毋滥，翻错比不翻更糟）。
 *   - zh-CN 下直接原样返回——映射表对中文用户零影响。
 *   - 映射缺失不是错误：未收录的消息按原文展示，需要时往表里补一行。
 *
 * 与后端的漂移防线：服务端改文案时这里不会自动知道——tests/unit 覆盖表
 * 本身的形状（键唯一、值非空），文案对齐靠 code review。
 */

const zhToEn: Record<string, string> = {
  // ── 供应商/子供应商 ──
  '用户不存在': 'Account not found',
  '所选用户不是供应商': 'The selected user is not a supplier',
  '该用户不是供应商': 'The selected user is not a supplier',
  '用户名已存在': 'Username already exists',
  '该用户已是供应商': 'The user is already a supplier',
  '仅总供应商可以管理子供应商': 'Only master suppliers can manage sub-suppliers',
  '仅总供应商可以创建子供应商': 'Only master suppliers can create sub-suppliers',
  '子供应商不存在或不归属本总代': 'Sub-supplier not found, or not under this master supplier',
  '不能停用当前登录账号': 'You cannot disable the account you are signed in with',
  '账号已停用，请联系管理员': 'Account disabled — contact an administrator',
  '该总代名下还有子供应商，先移除子供应商再取消供应商身份':
    'This master still has sub-suppliers — remove them before unmarking the supplier',
  '该总代名下还有子供应商，先移除子供应商再改回供应商':
    'This master still has sub-suppliers — remove them before demoting',
  '该供应商名下还有上传批次（渠道主表），不能取消供应商身份':
    'This supplier still has upload batches and cannot be unmarked',
  '该供应商名下还有渠道（含已删除的），不能取消供应商身份':
    'This supplier still has channels (deleted ones included) and cannot be unmarked',
  '该供应商已有结账记录，不能取消供应商身份':
    'This supplier has settlement records and cannot be unmarked',
  '该账号的角色含 %d 个工作台之外的菜单，先调整角色再设为供应商':
    'The role holds menus outside the workspace — adjust the role first',
  '用户名须为 3–64 个字符': 'Username must be 3–64 characters',
  '密码须为 6–128 个字符': 'Password must be 6–128 characters',
  '昵称必填且不超过 128 个字符': 'Nickname is required (at most 128 characters)',
  '供应商角色未配置，请先执行菜单初始化': 'Workspace role not configured — run the menu initialization first',
  '供应商角色还没有任何菜单授权，请先配置': 'Workspace role has no menus granted yet',
  '子供应商角色未配置，请先执行角色初始化迁移': 'Sub-supplier role not configured — run the role initialization first',
  '子供应商角色还没有任何菜单授权，请先执行角色初始化迁移':
    'Sub-supplier role has no menus granted yet — run the role initialization first',
  '类型只能是供应商或总供应商（子供应商由总供应商创建）':
    'Type must be supplier or master supplier (sub-suppliers are created by the master)',
  '供应商工作台菜单尚未配置，无法设为供应商': 'Workspace menus are not configured yet',

  // ── 结算/账单 ──
  '勾选的账单不存在、不属于该供应商或已结算': 'Selected bills not found, not owned by this supplier, or already settled',
  '勾选的账单已被结算，请刷新后重试': 'Selected bills are already settled — refresh and retry',
  '金额须为非负数（负数仅用于冲销已有记录）': 'Amount must be non-negative (negatives are only for reversals)',
  '冲销金额须为负数': 'A reversal amount must be negative',
  '被冲销的记录不存在': 'The record to reverse does not exist',
  '被冲销的记录不属于该供应商': 'The record to reverse does not belong to this supplier',
  '冲销记录不能再被冲销，请冲销原记录': 'A reversal cannot be reversed — reverse the original instead',
  '冲销不能同时勾选账单': 'A reversal cannot also settle bills',
  '账单状态已变更，请刷新后重试': 'Bill state changed — refresh and retry',
  '金额须在 -10^12 至 10^12 之间': 'Amount must be within ±10^12',
  '汇率须在 0.1 至 100 之间（0 表示未填）': 'Exchange rate must be 0.1–100 (0 = not provided)',
  '备注不超过 200 个字符': 'Note is limited to 200 characters',
  '结算期间不能晚于当前时间': 'The settlement period cannot be in the future',
  '播报不存在或已删除': 'Broadcast not found or deleted',

  // ── 折扣申请/审批 ──
  '仅供应商可以申请折扣': 'Only suppliers can apply for rates',
  '折扣须在 0 至 1000 之间（1 = 按面额结算）': 'Rate must be within (0, 1000]; 1 = face value',
  '申请说明不超过 200 个字符': 'Reason is limited to 200 characters',
  '分组不存在': 'Group not found',
  '分组已停用，无法申请其折扣': 'Group is disabled — its rate cannot be applied for',
  '分组已停用，无法设定折扣': 'Group is disabled — its rate cannot be set',
  '该申请已作废，无法审批': 'This application is voided and cannot be reviewed',
  '该申请已审批，不能重复处理': 'Already reviewed',
  '该申请状态已变更，请刷新后重试': 'Application state changed — refresh and retry',
  '审批备注不超过 200 个字符': 'Review note is limited to 200 characters',
  '该用户在此分组没有自己的特殊折扣（生效值可能是总代家族折扣，请在总代处操作）':
    'No own rate on this group here — the effective one may be the master family rate (manage it on the master)',

  // ── 渠道/站点域（推送与读取） ──
  '渠道正在推送到站点，请稍后再试': 'A push to the site is in progress — retry shortly',
  '站点暂时不可用，请稍后再试': 'The site is temporarily unavailable — retry shortly',
  '渠道已在 new-api 删除': 'The channel no longer exists on the new-api site',
  '渠道推送失败，请联系管理员重试': 'Push failed — contact an administrator',
  '该渠道在此站点没有可用的投放': 'This channel has no usable placement on that site',
  'new-api 限流，请约 3 分钟后再试': 'new-api is rate-limiting — retry in about 3 minutes',
  'new-api 暂时不可用': 'new-api is temporarily unavailable',
  '系统不保存密钥，该渠道当时未能推送到站点，无法补推；请用同一把密钥重新上号，或联系管理员处理':
    'Keys are never stored: this channel failed to push at submission time and cannot be re-pushed. Re-onboard with the same key, or contact an administrator'
}

/**
 * 稳定错误码 → 英文（首选路径）：后端在 X-Nasub-Error-Code 响应头下发与
 * go-admin service/errcode.go 注册表同码集的 code，这里按 code 翻译——文案
 * 随后端演进改动不会破坏映射。未收录的 code 回退中文串映射，再回退原文。
 */
const codeEn: Record<string, string> = {
  'user.not_found': 'Account not found',
  'user.not_supplier': 'The selected user is not a supplier',
  'user.not_supplier_alt': 'The selected user is not a supplier',
  'user.name_taken': 'Username already exists',
  'user.name_len': 'Username must be 3–64 characters',
  'user.password_len': 'Password must be 6–128 characters',
  'user.nickname_required': 'Nickname is required (at most 128 characters)',
  'user.already_supplier': 'The user is already a supplier',
  'user.cannot_disable_self': 'You cannot disable the account you are signed in with',
  'supplier.type_invalid': 'Type must be supplier or master supplier (sub-suppliers are created by the master)',
  'supplier.role_missing': 'Workspace role not configured — run the menu initialization first',
  'supplier.role_no_menus': 'Workspace role has no menus granted yet',
  'supplier.sub_role_missing': 'Sub-supplier role not configured — run the role initialization first',
  'supplier.sub_role_no_menus': 'Sub-supplier role has no menus granted yet — run the role initialization first',
  'supplier.target_role_bad': 'Target role not configured or has no menus — run the menu initialization first',
  'supplier.has_subs_unmake': 'This master still has sub-suppliers — remove them before unmarking the supplier',
  'supplier.has_subs_demote': 'This master still has sub-suppliers — remove them before demoting',
  'supplier.has_supplies': 'This supplier still has upload batches and cannot be unmarked',
  'supplier.has_channels': 'This supplier still has channels (deleted ones included) and cannot be unmarked',
  'supplier.has_settlements': 'This supplier has settlement records and cannot be unmarked',
  'supplier.workspace_missing': 'Workspace menus are not configured yet',
  'sub.not_owned': 'Sub-supplier not found, or not under this master supplier',
  'sub.type_locked': 'A sub-supplier’s type cannot be changed here (it belongs to its master)',
  'sub.master_only_manage': 'Only master suppliers can manage sub-suppliers',
  'sub.master_only_create': 'Only master suppliers can create sub-suppliers',
  'sub.master_only_update': 'Only master suppliers can modify sub-suppliers',

  'settle.bill_missing_or_settled': 'Selected bills not found, not owned by this supplier, or already settled',
  'settle.bill_conflict': 'Selected bills are already settled — refresh and retry',
  'settle.bill_state_changed': 'Bill state changed — refresh and retry',
  'settle.amount_negative': 'Amount must be non-negative (negatives are only for reversals)',
  'settle.amount_range': 'Amount must be within ±10^12',
  'settle.rate_range': 'Exchange rate must be 0.1–100 (0 = not provided)',
  'settle.note_len': 'Note is limited to 200 characters',
  'settle.period_future': 'The settlement period cannot be in the future',
  'reversal.amount_positive': 'A reversal amount must be negative',
  'reversal.missing': 'The record to reverse does not exist',
  'reversal.not_owned': 'The record to reverse does not belong to this supplier',
  'reversal.of_reversal': 'A reversal cannot be reversed — reverse the original instead',
  'reversal.with_bills': 'A reversal cannot also settle bills',
  'reversal.no_own_rate': 'No own rate on this group here — the effective one may be the master family rate (manage it on the master)',

  'rates.suppliers_only': 'Only suppliers can apply for rates',
  'rates.rate_range': 'Rate must be within (0, 1000]; 1 = face value',
  'rates.reason_len': 'Reason is limited to 200 characters',
  'rates.review_note_len': 'Review note is limited to 200 characters',
  'apply.missing': 'Application not found',
  'apply.voided': 'This application is voided and cannot be reviewed',
  'apply.reviewed': 'Already reviewed',
  'apply.state_changed': 'Application state changed — refresh and retry',
  'group.not_found': 'Group not found',
  'group.missing_or_deleted': 'Group not found or deleted',
  'group.disabled_apply': 'Group is disabled — its rate cannot be applied for',
  'group.disabled_set': 'Group is disabled — its rate cannot be set',

  'broadcast.not_found': 'Broadcast not found or deleted',
  'broadcast.title_need': 'Please fill in the broadcast title',
  'broadcast.title_len': 'Title is limited to 64 characters',
  'broadcast.content_len': 'Content is limited to 255 characters',

  'pool.not_found': 'Site not found',
  'pool.unreachable': 'Site not found or unreachable',
  'pool.addr_empty': 'Address is empty',
  'pool.addr_invalid': 'Address must be http(s):// or socks5(h)://host:port (credentials allowed)',
  'template.not_found': 'Template not found',
  'template.name_taken': 'Template name already in use',
  'template.name_exists': 'Template name already exists',
  'template.name_occupied': 'The template name is taken by a deleted template — pick another',
  'template.pool_locked': 'The template’s site cannot be changed — keep it or create a new template',
  'template.pool_missing': 'The template’s bound site does not exist — cannot enable',
  'template.pool_no_new': 'The template’s bound site stopped accepting new channels — enable the site first',
  'template.pool_unreach': 'The template’s bound site is unreachable — retry later',
  'template.model_name_len': 'Model name must be 1–128 characters',
  'template.models_empty': 'Model scope cannot be empty — select at least one model',
  'template.models_required': 'The list cannot be empty: this type must keep selectable models (reset the data to restore)',
  'template.models_min_on': 'Keep at least one enabled model — the list cannot be fully disabled',
  'template.models_all_off': 'Select at least one model',
  'template.read_disabled_models_failed': 'Failed to read disabled models — retry later',
  'group.name_required': 'Group name cannot be empty',
  'group.name_len': 'Group name is limited to 40 characters',
  'group.note_len': 'Note is limited to 40 characters',

  'proxy.not_found': 'Proxy not found or deleted',
  'proxy.none_valid': 'No proxies were stored (all invalid or duplicated)',
  'proxy.none_submitted': 'Submit at least one proxy',
  'proxy.addr_scheme': 'Proxies support http/https/socks5/socks5h addresses, e.g. socks5://user:pass@host:1080',
  'proxy.private_blocked': 'Private/loopback proxy addresses are not allowed — use a publicly reachable proxy',

  'supply.user_out_of_scope': 'Suppliers can only onboard for themselves',
  'supply.group_missing': 'The selected channel group does not exist or is disabled — pick again',
  'supply.group_type_mismatch': 'Channel group {g} does not belong to the selected type — pick again',
  'supply.group_no_templates': 'No enabled templates under channel group {g} — contact an administrator',
  'supply.label_required': 'Batch name (label) cannot be empty',
  'supply.label_invalid': 'Batch name (label) must be 1–40 characters without control characters',
  'supply.key_empty_or_too_large': 'Keys cannot be empty and are limited to 64KB',
  'supply.key_too_large': 'Key too large (64KB max)',
  'supply.mode_invalid': 'mode must be single, batch or multi_to_single',
  'supply.multi_key_mode_invalid': 'multi_key_mode must be random or polling',
  'supply.single_key_limit': 'Single mode takes one key — use batch or multi-key aggregation for more',
  'supply.single_for_vertex': 'Vertex AI key mode supports single onboarding only',
  'supply.codex_single_only': 'Codex channels support single submission only',
  'supply.proxy_one_line': 'Paste one proxy line (shared by all hits); leave empty to go direct',
  'supply.batch_mode_mismatch': 'Matching onboarding supports single or batch upload (aggregated)',
  'supply.proxy_in_extra': 'Proxy and RPM belong to the onboarding form’s own fields (proxy / rpm) — extra.setting is not accepted',
  'supply.proxy_in_extra_edit': 'Proxy and RPM belong to the edit form’s own fields (proxy / rpm) — extra.setting is not accepted',
  'supply.rpm_negative': 'RPM limit cannot be negative',
  'supply.rpm_ramp_range': 'RPM ramp must be 0–60 minutes',
  'supply.rpm_needs_limit': 'A ramp time requires the RPM limit to be enabled',
  'supply.key_mode_aws_only': 'key_mode is only supported for AWS channels',
  'supply.key_mode_invalid': 'key_mode must be bedrock or claude_proxy',
  'supply.aws_base_url_required': 'AWS channels require Base URL (extra.base_url)',
  'supply.aws_key_format': 'AWS key format must be key,BaseURL',
  'supply.azure_base_url_required': 'Azure channels require the resource address (extra.base_url)',
  'supply.type_unsupported_vendor': 'Unsupported vendor type (OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI only)',
  'supply.type_unsupported_channel': 'Unsupported channel type (OpenAI/Azure/Anthropic/OpenRouter/Gemini/AWS/VertexAI only)',
  'supply.other_config_required': 'This channel type requires version/region config (extra.other)',
  'supply.addr_follows_template': 'The address for this type is delivered by the template — do not fill it at onboarding',
  'supply.no_model_intersection': 'The submitted models intersect none of this type’s enabled templates',
  'supply.type_closed': 'This type is not open',
  'supply.supply_not_found': 'Batch not found',
  'supply.retry_not_found': 'The batch to refill does not exist',
  'supply.retry_replay_conflict': 'The submission to retry does not exist',
  'supply.replay_id_reused': 'This submission id was used by a different submission — generate a new one',
  'supply.nothing_to_update': 'Nothing to update (keys and onboarding config are both empty)',
  'supply.all_push_failed': 'All hits failed to push',
  'supply.model_out_of_scope': 'A model is outside the selectable scope',
  'supply.model_not_in_channel': 'A model is not in this channel’s list',
  'supply.template_gone_for_models': 'The channel’s template is deleted or has no models — cannot adjust the model scope',
  'supply.no_intersecting_models': 'This template has no models intersecting the selected ones',
  'supply.batch_already_present': 'All hits of this batch are already present — nothing to refill',
  'supply.resync_in_progress': 'A full resync is already running',
  'supply.resync_denied': 'Only full-data administrators can trigger a full resync',
  'supply.resync_view_denied': 'Not allowed to view the full resync',

  'channel.not_found': 'Channel not found',
  'channel.pushing': 'A push to the site is in progress — retry shortly',
  'pool.down_retry_later': 'The site is temporarily unavailable — retry shortly',
  'channel.gone': 'The channel no longer exists on the new-api site',
  'channel.push_failed': 'Push to the site failed — contact an administrator',
  'channel.no_placement_on_site': 'This channel has no usable placement on that site',
  'newapi.rate_limited': 'new-api is rate-limiting — retry in about 3 minutes',
  'newapi.unavailable': 'new-api is temporarily unavailable',
  'channel.create_failed_no_repush': 'This channel failed to push at submission time; there is nothing on the site to edit, and keys are never stored, so it cannot be re-pushed. Re-onboard with the same key',
  'channel.create_failed_reonboard': 'Keys are never stored: this channel failed to push at submission time and cannot be re-pushed. Re-onboard with the same key, or contact an administrator',
  'channel.status_invalid': 'status must be 1 or 2',
  'channel.not_synced_yet': 'The channel was just created and new-api has not synced it yet — retry shortly',
  'channel.test_needs_key_read': 'The site does not support reading channel keys — official test unavailable',
  'channel.test_no_key_returned': 'The site did not return the channel key — official test unavailable',
  'channel.test_key_guarded': 'The site guards its channel keys behind step-up verification (root accounts only, after a second-factor check) — official test unavailable; use “Test via New API” instead',
  'channel.test_not_online': 'The channel is not online on the site — official test unavailable',
  'channel.adopt_state_unreadable': 'The site state is not readable yet (no snapshot) — cannot adopt',
  'channel.remote_blocks_disable': 'The remote platform does not allow self-service disable/delete of this channel (supplier permissions) — contact the platform administrator',
  'channel.pool_no_new_retry': 'This channel’s site stopped accepting new channels — enable the site before retrying the push',
  'channel.placement_not_failed': 'This placement has not failed — nothing to retry'
}

/** 翻译一条后端错误文案：en-US 下先按稳定错误码，再按中文串映射，最后回退
 *  原样。zh-CN 全程原样返回。 */
export function translateBackendMessage(msg: string, code?: string): string {
  if (!msg) return msg
  if (i18n.global.locale.value !== 'en-US') return msg
  if (code && codeEn[code]) return codeEn[code]
  return zhToEn[msg] ?? msg
}
