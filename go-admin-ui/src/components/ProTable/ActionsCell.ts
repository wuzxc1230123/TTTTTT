import { defineComponent, h, inject, ref, nextTick, onMounted, onBeforeUnmount, cloneVNode, Comment, Fragment, Teleport, watch, type InjectionKey, type PropType, type VNode } from 'vue'
import { useI18n } from 'vue-i18n'
import { More } from '@element-plus/icons-vue'

/** Element Plus spaces adjacent buttons 12px apart (.el-button + .el-button). */
const GAP = 12

/** The action cell's own horizontal padding (.cell 的 12px × 2)。 */
const CELL_PAD = 24

/**
 * 数量定则的行内上限：不超过三枚的动作全部平铺；多于三枚的前三枚行内、
 * 其余收进「更多」。列宽由 ProTable 按各行实测自适应，行内前缀永远放得
 * 下，形态只由数量决定——同样的行在任何列宽下答案一致。
 */
const INLINE_MAX = 3

/**
 * ProTable 提供的动作列宽登记表：每个动作单元格把自己实测需要的 width 报
 * 上去，列宽取各行最大值——页面不再猜列宽。
 */
export interface ActionsWidthRegistry {
  register: () => number
  update: (id: number, width: number) => void
  unregister: (id: number) => void
}

export const PROTABLE_ACTIONS_REGISTRY: InjectionKey<ActionsWidthRegistry> = Symbol('ProTableActionsWidth')

/**
 * A compiled `<slot>` outlet returns the page's actions wrapped in a Fragment,
 * and `v-for`/`<template>` wrappers nest further Fragments. The split indexes
 * individual buttons, so the wrappers come off -- and comments (a false
 * `v-if`) drop out, since they have nothing to measure.
 */
const flattenActions = (nodes: VNode[]): VNode[] =>
  nodes.flatMap(node => {
    if (!node || node.type === Comment) return []
    if (node.type === Fragment) {
      const inner = node.children
      const childList = (Array.isArray(inner)
        ? inner
        : inner && typeof inner === 'object' && 'default' in inner
          ? [(inner as { default: () => VNode[] }).default()]
          : []) as VNode[]
      return flattenActions(childList)
    }
    return [node]
  })

/**
 * One row's action cell.
 *
 * The shape is decided by the button count alone: a run of up to three shows
 * everything flat (a menu on a row that could have shown everything is one
 * more click for nothing); a longer run keeps the first three inline and puts
 * the rest behind the 「更多」 flyout. Width plays no part in the shape --
 * the column width itself is measured off these very rows (ghost run, reported
 * up through the registry), so the inline prefix always fits and clipping is
 * not a state this cell can reach.
 *
 * Measuring runs against a ghost -- the full button run, absolutely positioned
 * and invisible, that re-renders whenever the page re-renders the actions for
 * this row (data load, a per-row `v-if`, `v-permisaction` pruning, a locale
 * switch). A MutationObserver on the ghost catches each of those without
 * guessing ticks. The visible area is outside the observer, so the split's
 * own re-render never echoes back into a measure -- no oscillation.
 */
export default defineComponent({
  name: 'ProTableActionsCell',
  props: {
    /** el-table-column's default slot scope: `{ row, column, $index }`. */
    scope: { type: Object as PropType<Record<string, unknown>>, required: true }
  },
  setup(props, { slots }) {
    const { t } = useI18n()

    /**
     * -2 measuring (everything inline, trigger invisible), -1 everything
     * inline, n ≥ 0 the first n buttons inline and the rest behind the
     * trigger.
     */
    const split = ref(-2)
    const open = ref(false)
    const ghostEl = ref<HTMLElement>()
    const cellEl = ref<HTMLElement>()

    const registry = inject(PROTABLE_ACTIONS_REGISTRY, null)
    const registryId = registry?.register() ?? 0

    const measure = () => {
      const ghost = ghostEl.value
      // The .cell is the space this cell gets to fill; its parent element.
      const cell = cellEl.value?.parentElement as HTMLElement | null | undefined
      if (!ghost || !cell) return
      const cs = getComputedStyle(cell)
      const avail = cell.clientWidth - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0)
      // Zero means hidden, not narrow -- a keep-alive'd page measures to
      // nothing and would report a bogus width sight unseen. Wait for a real
      // layout; something (a refetch, the tab coming back) mutates the ghost.
      if (avail <= 0) return
      const kids = Array.from(ghost.children) as HTMLElement[]
      // The ghost's last child is the trigger: same markup as the real one,
      // so its width is the width the visible trigger will need.
      const triggerW = kids[kids.length - 1]?.offsetWidth ?? 0
      const count = kids.length - 1
      const target = count > INLINE_MAX ? INLINE_MAX : -1
      if (target !== split.value) {
        split.value = target
        // Stale menu: the row's actions changed under it.
        open.value = false
      }
      // 列宽上报：可见内容需要的宽度——≤3 枚取全行宽，>3 枚取「前缀 + 间
      // 距 + 触发器」——再加单元格内边距。ProTable 取各行最大值当列宽。
      let need = 0
      const inlineCount = Math.min(count, INLINE_MAX)
      for (let i = 0; i < inlineCount; i++) {
        need += kids[i].offsetWidth + (i > 0 ? GAP : 0)
      }
      if (count > INLINE_MAX) need += GAP + triggerW
      registry?.update(registryId, need > 0 ? Math.ceil(need) + CELL_PAD : 0)
    }

    let observer: MutationObserver | undefined
    let ghostResize: ResizeObserver | undefined
    onMounted(() => {
      observer = new MutationObserver(() => { void nextTick(measure) })
      if (ghostEl.value) {
        observer.observe(ghostEl.value, { childList: true, characterData: true, subtree: true })
      }
      // A font landing after first paint widens (or narrows) every button at
      // once without touching the DOM -- no mutation, no scroll. The ghost's
      // own size is the signal; a ResizeObserver on it re-runs the measure.
      ghostResize = new ResizeObserver(() => { void nextTick(measure) })
      if (ghostEl.value) ghostResize.observe(ghostEl.value)
      void nextTick(measure)
      // Belt for the same gap: the fonts promise resolves exactly when the
      // swap is done, even if the ghost's box somehow ends the same size.
      document.fonts?.ready.then(() => { void nextTick(measure) }).catch(() => { /* 无字体 API 的环境 */ })
    })
    onBeforeUnmount(() => {
      observer?.disconnect()
      ghostResize?.disconnect()
      registry?.unregister(registryId)
      stopMenuListeners()
    })

    /**
     * The flyout teleports to <body>: inside the table it is boxed into its
     * own row's stacking context, and the rows after it -- sticky cells paint
     * in DOM order -- would cover it. Fixed against the viewport, aligned to
     * the trigger's rect at open time.
     *
     * Scroll/resize under an open menu closes it -- but only when the anchor
     * actually moved. el-table fires `scroll` on its body wrapper as a matter
     * of course (hover sync, scrollLeft elastic correction) and a viewport
     * re-attach fires `resize`; closing on those echoes shuts the menu the
     * instant it opens. The trigger's position is the truth: it moved, the
     * menu would be pinned to a stale point; it did not, keep the menu.
     */
    const pos = ref({ top: 0, right: 0 })
    const anchor = ref({ x: 0, y: 0 })
    const triggerEl = ref<HTMLElement>()
    const close = () => { open.value = false }
    const stopMenuListeners = () => {
      window.removeEventListener('scroll', onAnchorMoved, true)
      window.removeEventListener('resize', onAnchorMoved)
    }
    const onAnchorMoved = () => {
      const el = triggerEl.value
      if (!el) return close()
      const r = el.getBoundingClientRect()
      if (Math.abs(r.left - anchor.value.x) > 4 || Math.abs(r.top - anchor.value.y) > 4) close()
    }
    watch(open, value => {
      if (value) {
        window.addEventListener('scroll', onAnchorMoved, true)
        window.addEventListener('resize', onAnchorMoved)
      } else {
        stopMenuListeners()
      }
    })
    const toggle = (event: MouseEvent) => {
      if (!open.value) {
        const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
        anchor.value = { x: rect.left, y: rect.top }
        pos.value = { top: rect.bottom + 4, right: Math.max(8, window.innerWidth - rect.right) }
      }
      open.value = !open.value
    }

    return () => {
      const raw = slots.default?.(props.scope)
      const list = flattenActions(Array.isArray(raw) ? raw : raw ? [raw] : [])
      // The full run renders twice -- hidden in the ghost, visible inline.
      // The same vnode cannot be mounted twice; clone per site.
      const ghostRun = list.map(v => cloneVNode(v))
      const kids: VNode[] = [
        h('div', { ref: ghostEl, class: 'pro-table__actions-ghost', 'aria-hidden': 'true' }, [
          ...ghostRun,
          h('button', { type: 'button', class: 'pro-table__actions-more' }, [
            h(More, { class: 'pro-table__actions-more-icon' }),
            t('components.proTable.more')
          ])
        ])
      ]
      const visible = list.map(v => cloneVNode(v))
      if (split.value === -2 || split.value === -1 || split.value >= list.length) {
        kids.push(h('div', { class: 'pro-table__actions-row' }, visible))
      } else {
        kids.push(h('div', { class: 'pro-table__actions-row' }, visible.slice(0, split.value)))
        const rest = list.slice(split.value).map(v => cloneVNode(v))
        if (rest.length) {
          kids.push(h('button', {
            ref: triggerEl,
            type: 'button',
            class: 'pro-table__actions-more',
            'aria-haspopup': 'true',
            'aria-expanded': open.value,
            onClick: toggle
          }, [
            h(More, { class: 'pro-table__actions-more-icon' }),
            t('components.proTable.more')
          ]))
          if (open.value) {
            kids.push(h(Teleport, { to: 'body' }, [
              h('div', { class: 'pro-table__actions-mask', onClick: close }),
              h('div', {
                class: 'pro-table__actions-flyout',
                style: { top: `${pos.value.top}px`, right: `${pos.value.right}px` },
                onClick: close
              }, rest)
            ]))
          }
        }
      }
      return h('div', { ref: cellEl, class: 'pro-table__actions-cell' }, kids)
    }
  }
})
