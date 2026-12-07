/**
 * JSON 代码框的着色：把文本切成带类名的 span，交给代码框里压在输入框
 * 下面的高亮层渲染。输入框自己的文字是透明的，用户看到的是这一层。
 *
 * 边打边坏的 JSON 也要有着色（写到一半的字符串、多出来的逗号），所以这里
 * 不做语法判定，只按「长得像什么」上色：值是否合法由 jsonField 的校验说。
 *
 * 输出只包含转义过的文本与 span，不引入任何用户输入以外的标记。
 */

const escapeHtml = (text: string) =>
  text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

const PUNCT = new Set(['{', '}', '[', ']', ',', ':'])
/** 单词（数字 / 字面量 / 非法残留）到下一个分隔符为止。 */
const WORD_END = /[\s{[\]}:,"]/

export function highlightJson(source: string): string {
  let out = ''
  let i = 0
  while (i < source.length) {
    const ch = source[i]
    if (ch === '"') {
      // 字符串字面量；没闭合的（正在输入）也按字符串上色
      let j = i + 1
      while (j < source.length && source[j] !== '"') {
        if (source[j] === '\\') j++
        j++
      }
      const closed = j < source.length
      const end = closed ? j + 1 : j
      let k = end
      while (k < source.length && /\s/.test(source[k])) k++
      const isKey = source[k] === ':'
      out += `<span class="tok-${isKey ? 'key' : 'str'}">${escapeHtml(source.slice(i, end))}</span>`
      i = end
    } else if (PUNCT.has(ch)) {
      out += `<span class="tok-punct">${ch}</span>`
      i++
    } else {
      let j = i
      while (j < source.length && !WORD_END.test(source[j])) j++
      if (j === i) {
        // 不在分隔符表里的单字符（引号之外不多见）：原样输出，保证前进
        out += escapeHtml(ch)
        i++
        continue
      }
      const word = source.slice(i, j)
      const kind = word === 'true' || word === 'false' ? 'bool'
        : word === 'null' ? 'null'
          : /^-?\d/.test(word) ? 'num' : 'bad'
      out += `<span class="tok-${kind}">${escapeHtml(word)}</span>`
      i = j
    }
  }
  // 以换行结尾时输入框会多显示一个空行，pre 会把末尾换行吃掉——补一个对齐
  return source.endsWith('\n') ? `${out}\n` : out
}
