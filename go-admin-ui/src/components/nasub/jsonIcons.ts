/**
 * JSON 编辑器的两个小图标：模式切换的「表格 / 花括号」与代码框标题的花括号。
 * Element Plus 的图标集里没有「{ }」，表格图标又偏大偏方，这里各画一枚
 * 24 网格的线性图标，描边随 currentColor。
 */
import { defineComponent, h, type Component, type VNode } from 'vue'

/** 一枚线性图标：24 网格、2px 描边、圆头圆角，尺寸与颜色交给外层的 class。 */
const lineIcon = (name: string, paths: VNode[]): Component => defineComponent({
  name,
  setup: () => () => h('svg', {
    viewBox: '0 0 24 24',
    fill: 'none',
    stroke: 'currentColor',
    'stroke-width': 2,
    'stroke-linecap': 'round',
    'stroke-linejoin': 'round',
    'aria-hidden': 'true'
  }, paths)
})

/** { } —— JSON 代码态 */
export const IconBraces = lineIcon('IconBraces', [
  h('path', { d: 'M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5c0 1.1.9 2 2 2h1' }),
  h('path', { d: 'M16 21h1a2 2 0 0 0 2-2v-5c0-1.1.9-2 2-2a2 2 0 0 1-2-2V5a2 2 0 0 0-2-2h-1' })
])

/** 表格 —— 可视化键值行 */
export const IconTable = lineIcon('IconTable', [
  h('rect', { x: 3, y: 3, width: 18, height: 18, rx: 2 }),
  h('path', { d: 'M3 9h18M3 15h18M9 3v18' })
])
