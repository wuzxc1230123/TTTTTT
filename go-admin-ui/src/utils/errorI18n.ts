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
 * 与后端的漂移防线：后端 ErrCodes 注册表（service/errcode.go）与这里的
 * codeEn 按同一套稳定错误码对齐，后端改文案只需同步注册表；tests/unit 覆盖
 * 本表的形状（键唯一、值非空）。
 */

const zhToEn: Record<string, string> = {
  // ── 播报 ──
  '播报不存在或已删除': 'Broadcast not found or deleted',
  '请填写播报标题': 'Please fill in the broadcast title',
  '标题最多 64 个字符': 'Title is limited to 64 characters',
  '内容最多 255 个字符': 'Content is limited to 255 characters',

  // ── 账号 ──
  '账号已停用，请联系管理员': 'Account disabled — contact an administrator'
}

/** 稳定错误码 → 英文（与后端 service/errcode.go 的 ErrCodes 注册表同码）。 */
const codeEn: Record<string, string> = {
  'broadcast.not_found': 'Broadcast not found or deleted',
  'broadcast.title_need': 'Please fill in the broadcast title',
  'broadcast.title_len': 'Title is limited to 64 characters',
  'broadcast.content_len': 'Content is limited to 255 characters',

  'modelconfig.type_need': 'Choose a channel type first',
  'modelconfig.type_unknown': 'Unsupported channel type',
  'modelconfig.name_need': 'Please fill in a model name',
  'modelconfig.name_len': 'Model name is limited to 128 characters',
  'modelconfig.batch_limit': 'Add at most 100 models at a time',
  'modelconfig.ids_need': 'Select models to operate on',
  'modelconfig.not_found': 'Model not found or deleted',

  'discountgroup.not_found': 'Discount group not found or deleted',
  'discountgroup.name_need': 'Enter a group name',
  'discountgroup.name_len': 'Group name is limited to 64 characters',
  'discountgroup.name_dup': 'Group name already exists',
  'discountgroup.priority_range': 'Priority must be an integer between 0 and 9999',
  'discountgroup.weight_range': 'Weight must be an integer between 0 and 9999',
  'discountgroup.type_unknown': 'Unsupported channel type in a discount entry',
  'discountgroup.model_need': 'A discount entry is missing a model name',
  'discountgroup.model_len': 'Model name in a discount entry is limited to 128 characters',
  'discountgroup.rate_range': 'Rate must be between 0 and 99 (0.1 = 10% of face value)',

  'adminlog.time_invalid': 'Invalid time range',

  // 供应商页的账号字段校验与子供应商共用同一批中文，服务端反查落到
  // subsupplier.* 的码——两套码一起收录，两个页面的英文口径才齐
  'subsupplier.name_need': 'Enter a username (at most 32 characters)',
  'subsupplier.name_dup': 'Username already exists',
  'subsupplier.pass_need': 'Enter a password (6 to 64 characters)',
  'subsupplier.pass_range': 'Password must be 6 to 64 characters (leave empty to keep the current one)',
  'subsupplier.nick_len': 'Nickname is limited to 64 characters',
  'subsupplier.role_missing': 'The sub-supplier role is not initialised (run the database migrations first)',
  'subsupplier.not_found': 'Sub-supplier not found',
  'subsupplier.not_supplier': 'This account is not a sub-supplier',

  'supplier.role_missing': 'The supplier role is not initialised (run the database migrations first)',
  'supplier.group_need': 'Pick a discount group',
  'supplier.group_invalid': 'Discount group not found or disabled',
  'supplier.not_found': 'Supplier not found',
  'supplier.not_supplier': 'This account is not a supplier',

  // 渠道管理（行级启停/测试共用文案面）
  'supplykeychannel.not_found': 'Channel not found',
  'supplykeychannel.not_created': 'The channel has not been built yet — no status to change',
  'supplykeychannel.remote_deleted': 'The channel was deleted on the site — no status to change',

  // 结算记录（只读面）：通用文案「时间范围不合法」「供应商不存在」沿用
  // adminlog/supplier 的码，这里只收结算独有的文案
  'settlement.bill_not_found': 'Settlement bill not found or deleted',
  'settlement.date_invalid': 'Invalid bill date (expected YYYY-MM-DD)',
  'settlement.date_partial': 'The bill date range needs both ends'
}

/** 翻译一条后端错误文案：en-US 下先按稳定错误码，再按中文串映射，最后回退
 *  原样。zh-CN 全程原样返回。 */
export function translateBackendMessage(msg: string, code?: string): string {
  if (!msg) return msg
  if (i18n.global.locale.value !== 'en-US') return msg
  if (code && codeEn[code]) return codeEn[code]
  return zhToEn[msg] ?? msg
}
