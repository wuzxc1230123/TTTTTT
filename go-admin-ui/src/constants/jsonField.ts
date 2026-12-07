/**
 * JSON 对象字段的纯逻辑（编辑器、表单保存前校验、单测共用）。
 *
 * 口径与后端 validateExtra / newapi.ParseExtra 一致：这类字段的值要么是
 * 空串（= 未配置），要么是一个 JSON 对象的文本。模型映射这类「名 → 名」的
 * 字段另外要求值都是字符串（new-api 按 map[string]string 解析）。
 *
 * 可视化行编辑的几条规则也在这里：键留空的行是半截输入、不落库；JSON 对象
 * 表达不了「重复的键」，也表达不了「某一格还没写完的 JSON 文本」——这两种
 * 情况对外回传一段**必然非法**的占位串（见 invalidDraft），让保存前的校验
 * 把它拦下，而不是悄悄丢行或悄悄改变量类型。
 */

/** 校验没过时的原因。bad = 不是合法 JSON；notObject = 合法但不是对象；notString = 对象里有非字符串的值。 */
export type JsonFieldIssue = 'bad' | 'notObject' | 'notString'

export interface JsonFieldSpec {
  /** 值必须都是字符串（模型映射类：请求名 → 上游名）；缺省 = 任意 JSON 值。 */
  stringValues?: boolean
}

export type JsonFieldCheck = { ok: true } | { ok: false; issue: JsonFieldIssue }

export type JsonFieldParse =
  { ok: true; value: Record<string, unknown> } | { ok: false; issue: 'bad' | 'notObject' }

/** 报错提示里展示的「应该长什么样」：模型映射用这一句（new-api 的原例）。 */
export const MAPPING_EXAMPLE = '{"gpt-4":"Azure-GPT4"}'

/** 占位串的标记：JSON 文本里不可能以「<」开头，所以它一定是非法 JSON。 */
const DRAFT_MARK = '<<unsaved>>'

/**
 * 可视化表里还没法落库时的占位值：必然通不过 checkJsonField（后端同口径也
 * 会拒），调用方据此在保存前拦下；detail 是给报错文案用的原始信息。
 */
export function invalidDraft(reason: 'duplicate-keys' | 'bad-value', detail: unknown): string {
  return `${DRAFT_MARK}${reason}:${JSON.stringify(detail)}`
}

/** 文本 → 对象。空串/纯空白 = 未配置（空对象）。 */
export function parseJsonField(text: string): JsonFieldParse {
  const src = (text ?? '').trim()
  if (!src) return { ok: true, value: {}}
  let parsed: unknown
  try {
    parsed = JSON.parse(src)
  } catch {
    return { ok: false, issue: 'bad' }
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { ok: false, issue: 'notObject' }
  }
  return { ok: true, value: parsed as Record<string, unknown> }
}

/** 保存前校验：空 = 通过；其余必须是 JSON 对象，按 spec 可再要求值都是字符串。 */
export function checkJsonField(text: string, spec: JsonFieldSpec = {}): JsonFieldCheck {
  const parsed = parseJsonField(text)
  if (!parsed.ok) return { ok: false, issue: parsed.issue }
  if (spec.stringValues && Object.values(parsed.value).some(v => typeof v !== 'string')) {
    return { ok: false, issue: 'notString' }
  }
  return { ok: true }
}

// ── 可视化键值行 ────────────────────────────────────────────────────

/**
 * 一行键值。typed = 这个值在 JSON 里不是字符串（数字/布尔/对象/数组…），
 * 行里以 JSON 文本呈现、保存时按 JSON 解析回去；字符串行原样往返（"500"
 * 不会悄悄变成数字 500）。
 */
export interface JsonRow {
  key: string
  value: string
  typed: boolean
}

/** JSON 对象 → 键值行。调用方保证传入的是对象（parseJsonField 的 value）。 */
export function rowsFromObject(obj: Record<string, unknown>): JsonRow[] {
  return Object.entries(obj).map(([key, v]) => ({
    key,
    typed: typeof v !== 'string',
    value: typeof v === 'string' ? v : JSON.stringify(v)
  }))
}

/** 行里的一格文本 → JSON 值。typed 行按 JSON 解析；其余一律是字符串。 */
function cellValue(row: JsonRow): unknown {
  if (!row.typed) return row.value
  try {
    return JSON.parse(row.value)
  } catch {
    return row.value
  }
}

export interface RowsState {
  /** 这张表对应的对象：键留空的行不计；typed 行的坏文本按字面字符串落（只用于展示）。 */
  obj: Record<string, unknown>
  /** 重复的键（去重，按首次出现顺序）。 */
  duplicates: string[]
  /** 值不是合法 JSON 文本的 typed 行序号（1 起）。 */
  badValues: number[]
  /** 键留空的行序号（1 起）——半截输入，不落库。 */
  drafts: number[]
}

/** 读一遍键值行：对象形态 + 各类问题的定位。编辑器与单测共用。 */
export function evaluateRows(rows: JsonRow[]): RowsState {
  // 无原型的对象：键名恰好是 __proto__ 时也能落成自有属性（普通对象上赋值会改成原型）
  const obj: Record<string, unknown> = Object.create(null)
  const seen = new Set<string>()
  const dup = new Set<string>()
  const badValues: number[] = []
  const drafts: number[] = []
  rows.forEach((row, i) => {
    const key = row.key.trim()
    if (!key) {
      if (row.value.trim()) drafts.push(i + 1)
      return
    }
    if (seen.has(key)) dup.add(key)
    seen.add(key)
    if (row.typed && !isValidJsonText(row.value)) badValues.push(i + 1)
    obj[key] = cellValue(row)
  })
  return { obj, duplicates: [...dup], badValues, drafts }
}

export function isValidJsonText(text: string): boolean {
  try {
    JSON.parse(text)
    return true
  } catch {
    return false
  }
}

/**
 * 键值行 → 落库文本。表里有重复键或没写完的 typed 值时回传占位串（保存被
 * 校验拦下）；否则是缩进 2 格的 JSON——给人读的格式，机器口径与紧凑形态等价。
 * 一行有效行都没有 = 空串（= 未配置，与后端「非空即有配置」同口径）。
 */
export function textFromRows(rows: JsonRow[]): string {
  const state = evaluateRows(rows)
  if (state.duplicates.length > 0) return invalidDraft('duplicate-keys', state.duplicates)
  if (state.badValues.length > 0) return invalidDraft('bad-value', state.badValues)
  return Object.keys(state.obj).length > 0 ? JSON.stringify(state.obj, null, 2) : ''
}

/**
 * 两段文本是不是「同样的键值、同样的顺序」——只差空白与缩进时算相同。
 * 编辑器用它分辨外部带来的值是「与自己等价的微调」还是真换了一份内容。
 */
export function sameJsonField(a: string, b: string): boolean {
  const x = parseJsonField(a)
  const y = parseJsonField(b)
  if (!x.ok || !y.ok) return a.trim() === b.trim()
  return JSON.stringify(x.value) === JSON.stringify(y.value)
}

// ── 批量添加映射（模型映射专用） ────────────────────────────────────

/** 一条映射：from = 用户请求的模型名，to = 实际发往上游的模型名。 */
export interface MappingPair {
  from: string
  to: string
}

/** 改名规则：加/去前后缀（去支持逗号分隔的多个候选）或替换文本。 */
export type MappingRule =
  | { type: 'strip-prefix'; affixes: string }
  | { type: 'strip-suffix'; affixes: string }
  | { type: 'add-prefix'; affix: string }
  | { type: 'add-suffix'; affix: string }
  | { type: 'replace'; find: string; with: string }

export interface MappingDerivation {
  pairs: MappingPair[]
  /** 规则对它不起作用的名字（改名前后相同）——不生成映射。 */
  unchanged: string[]
  /** 改出来的请求名与前面某一条撞了的名字（后面的让路）。 */
  conflicts: string[]
}

/** 把一条规则作用到一个名字上；原样返回 = 规则不起作用。 */
export function applyMappingRule(name: string, rule: MappingRule): string {
  if (rule.type === 'add-prefix') return `${rule.affix}${name}`
  if (rule.type === 'add-suffix') return `${name}${rule.affix}`
  if (rule.type === 'replace') return rule.find ? name.split(rule.find).join(rule.with) : name
  const affixes = rule.affixes.split(',').map(s => s.trim()).filter(Boolean)
  for (const affix of affixes) {
    if (rule.type === 'strip-prefix' && name.startsWith(affix)) return name.slice(affix.length)
    if (rule.type === 'strip-suffix' && name.endsWith(affix)) return name.slice(0, -affix.length)
  }
  return name
}

/**
 * 给一批名字套一条改名规则，推出映射对。
 *
 * alias = true：这批名字是上游名，规则推出「用户叫什么」（from = 改出来的，
 * to = 原名）；false：这批名字是用户叫的名字，规则推出「发往上游的名字」。
 */
export function deriveMappingPairs(names: readonly string[], alias: boolean, rule: MappingRule): MappingDerivation {
  const out: MappingDerivation = { pairs: [], unchanged: [], conflicts: [] }
  const seen = new Set<string>()
  const taken = new Set<string>()
  for (const raw of names) {
    const name = raw.trim()
    if (!name || seen.has(name)) continue
    seen.add(name)
    const derived = applyMappingRule(name, rule).trim()
    if (!derived || derived === name) {
      out.unchanged.push(name)
      continue
    }
    const pair: MappingPair = alias ? { from: derived, to: name } : { from: name, to: derived }
    if (taken.has(pair.from)) {
      out.conflicts.push(name)
      continue
    }
    taken.add(pair.from)
    out.pairs.push(pair)
  }
  return out
}

/**
 * 把映射对并进现有映射：已有的请求名留在原位、换成新的上游名，新的追加在
 * 后面。现有文本不是「值都是字符串的 JSON 对象」时返回 null（调用方提示先
 * 修好）。并完为空 = 空串。
 */
export function mergeMappingPairs(current: string, pairs: readonly MappingPair[]): string | null {
  const parsed = parseJsonField(current)
  if (!parsed.ok) return null
  const mapping: Record<string, string> = Object.create(null)
  for (const [key, v] of Object.entries(parsed.value)) {
    if (typeof v !== 'string') return null
    mapping[key] = v
  }
  for (const pair of pairs) mapping[pair.from] = pair.to
  return Object.keys(mapping).length > 0 ? JSON.stringify(mapping, null, 2) : ''
}
