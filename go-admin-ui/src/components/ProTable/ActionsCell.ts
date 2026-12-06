import { defineComponent, h, ref, nextTick, onMounted, onBeforeUnmount, cloneVNode, Comment, Fragment, Teleport, watch, type PropType, type VNode } from 'vue'
import { useI18n } from 'vue-i18n'
import { More } from '@element-plus/icons-vue'

/** Element Plus spaces adjacent buttons 12px apart (.el-button + .el-button). */
const GAP = 12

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
 * One row's action cell, with a per-button fit.
 *
 * `actionsWidth` is the page's guess about how wide its buttons render, and
 * guesses go stale -- a button is added, a label translates longer, a
 * permission keeps one the guess did not count. Clipping at the cell's
 * ellipsis used to be the answer, which left real actions nobody could reach;
 * collapsing the whole row into 「更多」 was the second answer, which hid
 * actions that fit just to be consistent. This is the third: the buttons are
 * measured as they render, the prefix that fits stays inline, and only the
 * rest go into the 「更多」 flyout.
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
     * -2 measuring (everything inline, trigger invisible), -1 everything fits
     * and stays inline, n ≥ 0 the first n buttons inline and the rest behind
     * the trigger.
     */
    const split = ref(-2)
    const open = ref(false)
    const ghostEl = ref<HTMLElement>()
    const cellEl = ref<HTMLElement>()

    const measure = () => {
      const ghost = ghostEl.value
      // The .cell is the space this cell gets to fill; its parent element.
      const cell = cellEl.value?.parentElement as HTMLElement | null | undefined
      if (!ghost || !cell) return
      const cs = getComputedStyle(cell)
      const avail = cell.clientWidth - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0)
      // Zero means hidden, not narrow -- a keep-alive'd page measures to
      // nothing and would collapse every row sight unseen. Wait for a real
      // layout; something (a refetch, the tab coming back) mutates the ghost.
      if (avail <= 0) return
      const kids = Array.from(ghost.children) as HTMLElement[]
      // The ghost's last child is the trigger: same markup as the real one,
      // so its width is the width the visible trigger will need.
      const triggerW = kids[kids.length - 1]?.offsetWidth ?? 0
      // Fewer than three buttons never collapse: a row with one or two
      // actions shows them all inline, overflow or not -- a menu on a row
      // that could have shown everything is one more click for nothing. The
      // threshold is on the button count, not the width, so the same row
      // answers the same way at any column size.
      const buttonCount = kids.length - 1
      if (buttonCount < 3) {
        if (split.value !== -1) {
          split.value = -1
          open.value = false
        }
        return
      }
      let acc = 0
      let k = 0
      for (const kid of kids.slice(0, -1)) {
        const need = kid.offsetWidth + (k > 0 ? GAP : 0)
        if (acc + need + GAP + triggerW <= avail) {
          acc += need
          k++
        } else break
      }
      // Every button fits (even with the trigger): keep them all inline. The
      // trigger has to be *shown* to be measured, so a fitting run also
      // proves the run without it fits.
      const target = k >= kids.length - 1 ? -1 : k
      if (target !== split.value) {
        split.value = target
        // Stale menu: the row's actions changed under it.
        open.value = false
      }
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
