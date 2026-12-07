/**
 * JSON 代码框的键盘编辑（纯函数，代码框与单测共用）。
 *
 * 浏览器在 textarea 里的默认行为对写 JSON 不友好：Tab 会跳走焦点、回车不
 * 带缩进、括号和引号要成对地手敲两遍。这里把这几个键改写成一次文本编辑：
 * 返回 null = 不接管，交给浏览器。
 */

export interface TextEdit {
  /** 编辑后的全文。 */
  value: string
  /** 编辑后的选区（起点 = 终点即光标位置）。 */
  start: number
  end: number
}

/** 成对的符号：敲左边，右边一起补上。 */
const PAIRS: Record<string, string> = { '"': '"', '{': '}', '[': ']' }
const OPENERS = new Set(['{', '['])
const INDENT = '  '

const lineStartOf = (value: string, pos: number) => value.lastIndexOf('\n', pos - 1) + 1
const indentOf = (value: string, pos: number) => /^[ \t]*/.exec(value.slice(lineStartOf(value, pos), pos))?.[0] ?? ''

/**
 * 一次按键要做的文本编辑。
 *
 * @param value    当前全文
 * @param start    选区起点
 * @param end      选区终点（= start 即没有选区）
 * @param key      KeyboardEvent.key
 * @param shift    是否按着 Shift（Tab 用：反向缩进）
 */
export function applyCodeKey(value: string, start: number, end: number, key: string, shift = false): TextEdit | null {
  const next = value[end] ?? ''
  const prev = value[start - 1] ?? ''
  const hasSelection = end > start

  if (key === 'Tab') {
    return editIndent(value, start, end, !shift)
  }

  if (key === 'Enter' && !hasSelection) {
    const indent = indentOf(value, start)
    // 光标夹在一对括号中间：撑开三行，光标落在缩进好的中间行
    if (OPENERS.has(prev) && (next === '}' || next === ']')) {
      const inner = `${indent}${INDENT}`
      const insert = `\n${inner}\n${indent}`
      const caret = start + 1 + inner.length
      return { value: value.slice(0, start) + insert + value.slice(end), start: caret, end: caret }
    }
    const insert = `\n${OPENERS.has(prev) ? indent + INDENT : indent}`
    const caret = start + insert.length
    return { value: value.slice(0, start) + insert + value.slice(end), start: caret, end: caret }
  }

  // 右边就是同一个closing符号：跨过去，而不是再敲一个（自动补的右半边）
  if (!hasSelection && next === key && (key === '"' || key === '}' || key === ']')) {
    return { value, start: start + 1, end: start + 1 }
  }

  const closer = PAIRS[key]
  if (closer) {
    // 有选区：用这一对把它包起来，选区不动
    if (hasSelection) {
      return {
        value: value.slice(0, start) + key + value.slice(start, end) + closer + value.slice(end),
        start: start + 1,
        end: end + 1
      }
    }
    return {
      value: value.slice(0, start) + key + closer + value.slice(end),
      start: start + 1,
      end: start + 1
    }
  }

  return null
}

/** 一行能退掉的缩进：一个 Tab，或至多两个空格。 */
const outdentOf = (line: string) => {
  const lead = /^[ \t]*/.exec(line)?.[0] ?? ''
  return lead.startsWith('\t') ? 1 : Math.min(INDENT.length, lead.length)
}

/**
 * Tab / Shift+Tab：跨行的选区把选中的每一行增减一级缩进，单行内则在光标
 * 处插入缩进 / 把光标退到行首方向。光标与选区端点随所在行的行首平移，
 * 退缩进时不越过行首。
 */
function editIndent(value: string, start: number, end: number, deeper: boolean): TextEdit {
  const from = lineStartOf(value, start)
  // 选区止于行首（上一行的换行符之后）时，最后一行其实没被选中，不算进来
  const selEnd = end > start && value[end - 1] === '\n' ? end - 1 : end
  const nl = value.indexOf('\n', selEnd)
  const to = nl === -1 ? value.length : nl
  const lines = value.slice(from, to).split('\n')

  if (lines.length === 1 && deeper) {
    // 单行：在光标处插入缩进（有选区则替换掉选区），不挪动行首
    return { value: value.slice(0, start) + INDENT + value.slice(end), start: start + INDENT.length, end: start + INDENT.length }
  }

  const cuts = lines.map(line => (deeper ? INDENT.length : outdentOf(line)))
  const block = lines.map((line, i) => (deeper ? INDENT + line : line.slice(cuts[i]!))).join('\n')
  /** pos 随行首平移的量：前面各行行首的增减之和，再加上本行里光标左侧的那一截。 */
  const shiftAt = (pos: number) => {
    const offset = Math.min(Math.max(pos, from), to) - from
    const idx = Math.min(value.slice(from, from + offset).split('\n').length - 1, lines.length - 1)
    let delta = 0
    for (let i = 0; i < idx; i++) delta += deeper ? cuts[i]! : -cuts[i]!
    // 本行：增缩进时光标若在行内容之前（含行首），跟着缩进走；退缩进时只退到行首
    const inLine = offset - lines.slice(0, idx).join('\n').length - idx
    return delta + (deeper ? cuts[idx]! : -Math.min(cuts[idx]!, Math.max(0, inLine)))
  }
  const nextStart = start + shiftAt(start)
  const nextEnd = end + shiftAt(end)
  if (block === value.slice(from, to) && nextStart === start) {
    // 单行、没东西可退：光标退到行首（光标本来就在缩进里时），文本不变
    return { value, start: from, end: from }
  }
  return { value: value.slice(0, from) + block + value.slice(to), start: nextStart, end: nextEnd }
}
