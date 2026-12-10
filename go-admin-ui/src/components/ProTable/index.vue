<template>
  <div ref="rootRef" class="pro-table" :class="{ 'pro-table--flat': !panels }">
    <!--
      On a phone the filters are collapsed behind a button. Left open they cost
      181px -- a quarter of the screen -- before a single row is visible, and a
      list page whose first screen is a form is not a list page. The count on
      the button is what makes collapsing safe: a filter still applied while the
      panel is shut would otherwise be invisible, and an empty-looking list with
      no explanation is worse than the space the form took.
    -->
    <div v-if="asCards && $slots.search" class="pro-table__filter-bar">
      <el-button text @click="filtersOpen = !filtersOpen">
        <el-icon class="pro-table__filter-icon"><Search /></el-icon>
        {{ $t('components.proTable.filters') }}<template v-if="activeFilters"> · {{ activeFilters }}</template>
      </el-button>
    </div>

    <!--
      On a phone the filters live in a sheet that rises from the bottom, not in
      a panel that pushes the list down. Inline, they cost 181px before a single
      row is visible; in a sheet they cost a button, and the list stays the page.
      Rising from the bottom rather than the side puts the controls within reach
      of the thumb that opened them.
    -->
    <el-drawer
      v-if="asCards && $slots.search"
      v-model="filtersOpen"
      direction="btt"
      size="auto"
      :with-header="false"
      class="pro-table__sheet"
    >
      <div class="pro-table__sheet-grip" />
      <el-form :model="table.query" label-position="top" class="pro-table__sheet-form" @submit.prevent="submitFilters">
        <slot name="search" />
        <div class="pro-table__sheet-actions">
          <el-button @click="resetFilters">{{ $t('common.reset') }}</el-button>
          <el-button type="primary" native-type="submit" :loading="table.loading">{{ $t('components.proTable.showResults') }}</el-button>
        </div>
      </el-form>
    </el-drawer>

    <component
      :is="panelTag"
      v-if="$slots.search && !asCards"
      v-bind="panelProps"
      class="pro-table__search-panel"
    >
      <!--
        A grid, not an inline row. Inline, the fields wrap wherever they happen
        to run out of room, so the second line starts under whichever field was
        widest and no two pages break in the same place. Fixed columns line the
        labels and the controls up down the panel, and -- because a row now holds
        a known number of fields -- make "everything past the first row" a
        question the component can answer.
      -->
      <el-form
        :model="table.query"
        label-width="auto"
        class="pro-table__search"
        :style="{
          gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`,
          // Clamped here rather than in a second CSS rule: a field asking for
          // two columns of a one-column grid would overflow it.
          '--wide-span': Math.min(2, cols)
        }"
        :data-visible="collapsed ? collapsible() : 0"
        @submit.prevent="table.search"
      >
        <slot name="search" />
        <!--
          The actions sit in the last column, which is where the eye ends up
          after reading the fields and where the toolbar and the row actions
          below already are. Not an el-form-item: it would be counted as a field
          by the rule that hides the overflow, and it carries no label.
        -->
        <div class="pro-table__search-actions">
          <el-button @click="handleReset">{{ $t('common.reset') }}</el-button>
          <!--
            native-type="submit" makes this the form's default submit button, so
            Enter in any search field reaches @submit.prevent above and nothing
            else needs a @keyup.enter of its own. Without it the browser's implicit
            submission rule applies, which only fires when the form has exactly one
            field that blocks it -- so Enter worked on some search bars, did
            nothing on others, and double-fired on any page that added its own
            @keyup.enter to compensate.
          -->
          <el-button type="primary" native-type="submit" :loading="table.loading">{{ $t('common.search') }}</el-button>
          <!--
            Offered only when something is actually hidden. A toggle on a panel
            that already shows every filter is a control whose two states look
            identical, and pages here carry between two and four filters -- so on
            a wide screen most of them never collapse at all.
          -->
          <el-button
            v-if="collapsible()"
            link
            type="primary"
            @click="collapsed = !collapsed"
          >
            {{ collapsed ? $t('components.proTable.expand') : $t('components.proTable.collapse') }}
            <el-icon class="pro-table__search-caret" :class="{ 'is-open': !collapsed }"><ArrowDown /></el-icon>
          </el-button>
        </div>
      </el-form>
    </component>

    <component
      :is="panelTag"
      v-bind="panelProps"
      class="pro-table__data-panel"
    >
      <div class="pro-table__data">
        <div v-if="$slots.toolbar && !asCards" class="pro-table__toolbar">
          <slot name="toolbar" />
          <el-button
            class="pro-table__refresh"
            :loading="table.loading"
            circle
            :title="$t('common.refresh')"
            @click="table.getList"
          >
            <el-icon><Refresh /></el-icon>
          </el-button>
        </div>

        <!--
          Below the breakpoint the table is replaced rather than restyled. A
          table squeezed into 375px still has to be dragged sideways to read;
          62% of a typical list here sits outside the viewport. The default slot
          is still read for its column definitions -- it is simply not rendered.
        -->
        <MobileCards
          v-if="asCards"
          :rows="stack as unknown as Record<string, unknown>[]"
          :columns="cardColumns()"
          :row-key="rowKey"
          :selection="selection"
          :actions="!!$slots.actions"
          :selected="selectedKeys"
          :loading="table.loading"
          :has-more="hasMore"
          :show-end="table.total > table.query.pageSize"
          @toggle="row => toggleCardRow(row as unknown as TRow)"
          @load-more="loadMore"
        >
          <template v-if="$slots.actions" #actions="scope">
            <slot name="actions" v-bind="scope" />
          </template>
        </MobileCards>

        <el-table
          v-else
          ref="tableRef"
          v-loading="table.loading"
          :data="table.rows"
          :row-key="rowKey"
          v-bind="$attrs"
          @selection-change="table.handleSelectionChange"
          @sort-change="table.handleSortChange"
        >
          <!--
            No reserve-selection: it makes el-table keep rows selected across a data
            change and, crucially, skip the selection-change event. After a bulk
            delete the deleted ids stayed in the selection, the bulk button stayed
            enabled, and a second click deleted ids that no longer existed.
          -->
          <el-table-column v-if="selection" type="selection" width="45" />
          <slot />
          <!--
            The pinned action column is rendered here rather than by each page, so
            the class the nowrap rule needs cannot be misspelled or forgotten. Pages that
            wrote it themselves used at least two different class conventions, none of
            them documented, and getting it wrong wraps the cell -- which changes the
            row height of the pinned column only, so the pinned rows stop lining up
            with the scrolling ones.
          -->
          <el-table-column
            v-if="$slots.actions"
            :label="$t('common.actions')"
            fixed="right"
            :width="actionsWidth ?? (autoActionsWidth || 120)"
            class-name="pro-table__actions"
          >
            <!--
              The fit is by button count, not by width: up to three actions render
              flat, a longer run keeps the first three inline and folds the rest
              into the 「更多」 flyout. The column width itself is measured off
              these rows (ActionsCell reports each row's needs; the widest wins),
              so pages size nothing and no run can be clipped -- a page may still
              pin `actionsWidth` by hand when it knows better.
            -->
            <template #default="scope">
              <ActionsCell :scope="scope">
                <slot name="actions" v-bind="scope" />
              </ActionsCell>
            </template>
          </el-table-column>
          <template #empty>
            <slot name="empty">
              <el-empty :image-size="80" :description="$t('common.empty')" />
            </slot>
          </template>
        </el-table>

        <!--
          `pagination` carries both the page and the size, and handlePagination
          writes both back into the query -- which flows straight back down as
          :page and :limit. Handling update:page and update:limit as well would
          only set the same values a moment earlier.
        -->
        <!--
          Page actions move to the thumb.
          A row of small buttons in the top-right corner is a pointer's layout:
          on a phone they are the furthest thing from the hand and the smallest
          target on screen. Collapsed into one floating button, which opens the
          page's own toolbar above it -- so a page contributes the same buttons to
          both layouts and states them once.
        -->
        <div v-if="asCards && $slots.toolbar" class="pro-table__fab">
          <div v-show="fabOpen" class="pro-table__fab-menu">
            <slot name="toolbar" />
            <el-button class="pro-table__fab-refresh" :loading="table.loading" @click="table.getList">
              <el-icon><Refresh /></el-icon>{{ $t('common.refresh') }}
            </el-button>
          </div>
          <button
            type="button"
            class="pro-table__fab-btn"
            :class="{ 'is-open': fabOpen }"
            :aria-expanded="fabOpen"
            :aria-label="$t('components.proTable.pageActions')"
            @click="fabOpen = !fabOpen"
          >
            <el-icon><Plus /></el-icon>
          </button>
        </div>

        <Pagination
          v-if="paginated && !asCards"
          v-show="table.total > 0"
          :total="table.total"
          :page="table.query.pageIndex"
          :limit="table.query.pageSize"
          @pagination="table.handlePagination"
        />

        <!--
          Below the pager, still inside the data panel: pages that carry a
          line about the rows just shown (a filtered sum, a footnote) would
          otherwise float on the page gutter outside the card.
        -->
        <slot name="footer" />
      </div>
    </component>
  </div>
</template>

<script setup lang="ts" generic="TRow extends object, TQuery extends object">
import { ref, reactive, computed, watch, useSlots, provide, type Ref } from 'vue'
import { ElCard } from 'element-plus'
import { ArrowDown, Plus, Refresh, Search } from '@element-plus/icons-vue'
import Pagination from '@/components/Pagination/index.vue'
import ActionsCell, { PROTABLE_ACTIONS_REGISTRY } from './ActionsCell'
import MobileCards from './MobileCards.vue'
import { readCardColumns } from './columns'
import { searchFieldSpans, colsFor, collapseTo } from './search'
import { useElementWidth } from '@/composables/useElementWidth'
import { useNarrowScreen } from '@/composables/useNarrowScreen'
import type { UseTableReturn } from '@/composables/useTable'

/**
 * Wiring for a list page: search form, toolbar, table and pagination, all bound
 * to one useTable result.
 *
 * Columns stay as <el-table-column> in the default slot rather than moving into
 * a `columns` array. A column config looks tidier until the first page needs a
 * switch, a tag, a nested prop or a conditional button -- then it grows render
 * functions and per-type flags, and ends up a worse version of the slot API
 * Element Plus already has. What repeats across pages is the plumbing, so only
 * the plumbing is here.
 *
 *   <ProTable :table="table" selection row-key="userId">
 *     <template #search>...el-form-items...</template>
 *     <template #toolbar>...buttons...</template>
 *     <el-table-column label="登录名" prop="username" />
 *     <template #footer>...a line about the rows shown...</template>
 *   </ProTable>
 *
 * Attributes not listed below land on the inner el-table, so `border`,
 * `max-height`, `row-class-name` and the rest work as usual.
 */
defineOptions({ name: 'ProTable', inheritAttrs: false })

const props = withDefaults(defineProps<{
  /**
   * The useTable result driving this table.
   *
   * The component is generic in the row and query types rather than declaring
   * them as some open Record: `UseTableReturn` is invariant in both -- among
   * other things it holds `(rows: TRow[]) => void` -- so a widened parameter
   * would reject every page that types its own rows, which is the point of
   * typing them.
   */
  table: UseTableReturn<TRow, TQuery>
  /** Render a leading selection column. */
  selection?: boolean
  /** Primary key. Also enables selection that survives paging. */
  rowKey?: string
  /**
   * Render the pager. Turn off for the endpoints that answer with the whole
   * collection -- pass `paginated: false` to useTable as well, so it stops
   * sending paging keys the endpoint does not read.
   */
  paginated?: boolean
  /**
   * Width of the action column. Left unset (the norm), the column measures
   * itself off the rendered rows -- the widest visible action run plus the
   * cell padding -- so pages size nothing and no run gets clipped. Pass a
   * number only to pin it by hand when the measurement would be wrong for a
   * reason the component cannot see.
   */
  actionsWidth?: number | string
  /**
   * Swap the table for a card list below `cardBreakpoint`. Turn off for tables
   * whose value is the side-by-side comparison itself -- a field editor whose
   * whole point is that reading is the one such page here.
   */
  card?: boolean
  /** Viewport width, in px, below which cards take over. */
  cardBreakpoint?: number
  /**
   * Draw the two halves as cards. Turn off inside a dialog, which is a panel
   * already -- cards within a card read as a stack of boxes, and the dialog's
   * own padding is the framing the content needs.
   */
  panels?: boolean
}>(), {
  card: true,
  cardBreakpoint: 768,
  selection: false,
  rowKey: '',
  paginated: true,
  actionsWidth: undefined,
  panels: true
})

const tableRef = ref()
const rootRef = ref<HTMLElement>()
const panelWidth = useElementWidth(rootRef)

// ---- 动作列宽自适应：各行动作单元格实测上报，取最大值当列宽 ----
const actionWidths = reactive(new Map<number, number>())
let actionSeq = 0
provide(PROTABLE_ACTIONS_REGISTRY, {
  register: () => ++actionSeq,
  update: (id: number, width: number) => {
    if (width > 0) actionWidths.set(id, width)
    else actionWidths.delete(id)
  },
  unregister: (id: number) => actionWidths.delete(id)
})
const autoActionsWidth = computed(() => {
  let max = 0
  actionWidths.forEach(w => { if (w > max) max = w })
  return max
})

/**
 * resetQuery drops the sort key from the query, but the header keeps drawing
 * its arrow until el-table is told as well -- leaving the column marked as
 * sorted while the list is not. Clearing it lives here rather than in useTable,
 * which stays free of anything Element Plus.
 */
const handleReset = async() => {
  tableRef.value?.clearSort()
  // Not required for correctness: with reserve-selection gone, el-table clears
  // its own selection as soon as `rows` is reassigned, and emits
  // selection-change so useTable follows. This only makes the boxes untick on
  // the click rather than when the response lands -- otherwise a slow list
  // request leaves them visibly ticked while the bulk buttons are already
  // disabled. Do NOT copy this onto every data-changing path; the others are
  // handled by that reassignment.
  tableRef.value?.clearSelection()
  await props.table.resetQuery()
}

// Shared with the pages, which need the same answer -- see useNarrowScreen.
const slots = useSlots()
const narrow = useNarrowScreen(props.cardBreakpoint - 1)
const asCards = computed(() => props.card && narrow.value)

/**
 * Read on every render rather than memoised: a page may add or drop a column
 * with v-if, and a cached list would keep showing the old one. Reading is a
 * walk over a handful of vnodes, which is cheaper than being wrong.
 */
const cardColumns = () => readCardColumns(slots.default)

/**
 * el-table owns selection in table mode; in card mode nothing does, so this
 * holds it and reports through the same handler useTable already listens to.
 */
// `ref([]) as Ref<TRow[]>`, not `ref<TRow[]>([])`: UnwrapRefSimple rewrites
// the generic and the result stops matching TRow. useTable does the same.
const cardSelection = ref([]) as Ref<TRow[]>
const selectedKeys = computed(() => new Set(
  cardSelection.value.map(row => keyOf(row))
))

const keyOf = (row: TRow) => {
  if (!props.rowKey) return row
  return props.rowKey.split('.').reduce<unknown>(
    (value, key) => (value == null ? undefined : (value as Record<string, unknown>)[key]),
    row as unknown
  )
}

const toggleCardRow = (row: TRow) => {
  const key = keyOf(row)
  const next = cardSelection.value.filter(picked => keyOf(picked) !== key)
  if (next.length === cardSelection.value.length) next.push(row)
  cardSelection.value = next
  props.table.handleSelectionChange(next)
}

// Leaving the card view hands selection back to el-table, which starts empty;
// carrying stale rows across would leave the bulk buttons enabled for rows
// nothing is showing as ticked.
watch(asCards, () => {
  if (cardSelection.value.length) {
    cardSelection.value = []
    props.table.handleSelectionChange([])
  }
})

/**
 * Columns in the search grid, from the panel's own width -- not the window's,
 * which is a different number on any page that puts something beside the table.
 * Below 768px the filters are in the sheet instead, so the single-column case
 * only comes up in a very narrow panel on a wide screen.
 */
const cols = computed(() => colsFor(panelWidth.value))

// Both halves are drawn the same way, so what a panel is gets said once.
// 用组件对象而非 'el-card' 字符串:字符串在运行时按全局注册解析,按需引入
// 后 el-card 不再全局注册,面板会退化成无名标签、间距塌成 0(这一坑由
// protable-layout e2e 抓到)。:is 接受组件对象,与解析器无关。
const panelTag = computed(() => (props.panels ? ElCard : 'div'))
const panelProps = computed(() => (props.panels ? { shadow: 'never' } : {}))

// 默认展开：筛选条件全部直接可见（用户无需点「展开」找条件）；
// 字段多/窄屏时仍提供「收起」能力——collapsible() 决定按钮是否出现。
const collapsed = ref(false)

/**
 * How many filters stay on screen when the panel is collapsed, 0 meaning it
 * shows all of them.
 *
 * Read during render, like the card columns and for the same reason: a page can
 * add or drop a filter, and calling the slot from a computed would hold vnodes
 * built in someone else's render context. It costs a handful of vnodes -- the
 * fields' own contents sit in lazy slots that are not invoked -- and it is not
 * re-run by typing in a filter, which belongs to that field's render effect
 * rather than this one.
 */
const collapsible = () => collapseTo(searchFieldSpans(slots.search), cols.value)

const filtersOpen = ref(false)
const fabOpen = ref(false)

// The sheet closes on submit: on a phone the result *is* the feedback, and a
// panel left open would cover it.
const submitFilters = async() => {
  await props.table.search()
  filtersOpen.value = false
}

const resetFilters = async() => {
  await handleReset()
  filtersOpen.value = false
}

// Leaving the narrow layout with the menu open would leave it floating over a
// desktop toolbar that is visible again anyway.
watch(asCards, cards => { if (!cards) fabOpen.value = false })

/**
 * How many filters are actually applied, for the button's badge.
 *
 * Read off the query rather than the form, because a filter can be set from
 * outside it -- clicking the department tree on sys-user, or a chart
 * drill-down -- and those are exactly the ones a user would not think to look
 * for behind a collapsed panel.
 */
const PAGING_KEYS = new Set(['pageIndex', 'pageSize', 'orderBy', 'sort', 'order'])

// 挂载时的出厂默认快照。筛选计数相对它算"用户改动数":像 status='1'
// 这类默认值从第一帧起就在生效,把它算进计数会让数字常驻 1——关在抽屉
// 后面、被用户真正改过的条件,才是这个数字要显形的东西。
const queryBaseline = JSON.parse(JSON.stringify(props.table.query ?? {})) as Record<string, unknown>

const activeFilters = computed(() =>
  Object.entries((props.table.query ?? {}) as Record<string, unknown>).filter(([key, value]) => {
    if (PAGING_KEYS.has(key)) return false
    if (value === undefined || value === null || value === '') return false
    if (Array.isArray(value) && value.length === 0) return false
    return JSON.stringify(value) !== JSON.stringify(key in queryBaseline ? queryBaseline[key] : undefined)
  }).length
)

/**
 * Cards accumulate; the table paginates.
 *
 * A pager is a poor fit for a phone -- the controls alone measure 450px against
 * a 317px column, and nobody types a page number on a touch screen. So in card
 * mode each page is appended to what is already on screen and the pager is
 * replaced by a sentinel that loads the next one as it scrolls into view.
 *
 * Kept here rather than in useTable so the desktop path is untouched: useTable
 * still replaces `rows` per page, and this only stacks them for the cards.
 */
const stack = ref([]) as Ref<TRow[]>

watch(() => props.table.rows, rows => {
  if (!asCards.value) return
  // search() and resetQuery() both reset pageIndex, so page one is also the
  // signal that the list has been re-queried and the stack is stale.
  stack.value = props.table.query.pageIndex <= 1 ? [...rows] : [...stack.value, ...rows]
}, { immediate: true })

// Entering card mode mid-session starts from whatever page is loaded; leaving
// it hands the list back to the pager, which reads table.rows directly.
watch(asCards, cards => {
  if (cards) stack.value = [...props.table.rows]
})

const hasMore = computed(() => props.paginated && stack.value.length < props.table.total)

const loadMore = () => {
  if (props.table.loading || !hasMore.value) return
  return props.table.handlePagination({
    page: props.table.query.pageIndex + 1,
    limit: props.table.query.pageSize
  })
}

/**
 * Ticking a row from a click on the row: the one thing el-table's own instance
 * does that `table` cannot. Exposed by name rather than by handing out the
 * instance, so the rest of its imperative API does not become an ambient escape
 * hatch -- the same reason complex forms expose `validate` and not their
 * FormInstance.
 */
defineExpose({
  toggleRowSelection: (row: TRow, selected?: boolean) =>
    tableRef.value?.toggleRowSelection(row, selected)
})
</script>

<style lang="scss" scoped>
/*
 * Two cards: the query above, the data below.
 *
 * Drawn here rather than by each page, so the seam sits in the same place on
 * all of them. They are separate surfaces because they answer to different
 * things -- the form decides which rows are on screen, the table and its
 * toolbar act on the rows that already are -- and a page-coloured gap says that
 * more plainly than a rule inside one card, which reads as one block of
 * controls with a line drawn through it.
 *
 * Neither panel needs a rule of its own: el-card draws the surface, and the gap
 * between them is the one the stylesheet already gives any two stacked cards
 * (.el-card + .el-card), so a list page is spaced like everything else.
 */

/*
 * Inside a dialog the cards come off -- the dialog is the card -- and the two
 * halves are separated the way this layout separated them before the panels
 * existed.
 */
.pro-table--flat .pro-table__search {
  padding-bottom: 12px;
  margin-bottom: 12px;
  border-bottom: 1px solid var(--ga-border-light);
}

/*
 * The filter grid.
 *
 * Column count is set inline from the measured panel width -- the stylesheet
 * cannot see how much room the component was given, only how wide the window
 * is, and those differ on any page that puts something beside the table.
 * minmax(0, 1fr) rather than 1fr: a date range picker has a min-content width
 * of its own, and plain 1fr lets it push its column past its share.
 */
.pro-table__search {
  display: grid;
  column-gap: 16px;
  row-gap: 16px;

  :deep(.el-form-item) {
    /* The grid owns the spacing; the form-item's own bottom margin would add a
       second, uneven gap to it. */
    margin: 0;
  }

  /* Fields fill their column. Pages used to set a pixel width on each control,
     which is what an inline row needs and what a grid column undoes. */
  :deep(.el-input),
  :deep(.el-select),
  :deep(.el-tree-select),
  :deep(.el-date-editor) { width: 100%; }
}

/*
 * Collapsing.
 *
 * data-visible is how many fields stay on screen, and 0 means the panel is
 * showing all of them. :nth-of-type counts rendered elements, so a field
 * switched off with v-if -- sys-user's department filter on the desktop layout
 * -- does not take up one of the visible slots, and searchFieldSpans skips it
 * for the same reason.
 *
 * The buttons are not an el-form-item, so they are never the element this hides.
 */
.pro-table__search[data-visible="1"] :deep(.el-form-item:nth-of-type(n + 2)),
.pro-table__search[data-visible="2"] :deep(.el-form-item:nth-of-type(n + 3)),
.pro-table__search[data-visible="3"] :deep(.el-form-item:nth-of-type(n + 4)) {
  display: none;
}

/*
 * Last column, hard against the right edge -- the same edge the toolbar, the
 * row actions and the pager below all end on.
 *
 * grid-column: -2 / -1 pins them there whatever the field count is: with a row
 * to spare they sit at the end of it, and with the row full they take the last
 * column of the next one rather than being pushed to its left.
 */
.pro-table__search-actions {
  display: flex;
  grid-column: -2 / -1;
  gap: 8px;
  align-items: center;
  justify-content: flex-end;

  /* Element Plus spaces adjacent buttons itself, which leaves this run unevenly
     spaced -- its 12px between the two it recognises, the declared 8px around
     the toggle. The gap above is meant to be the only spacing here. */
  :deep(.el-button + .el-button) { margin-left: 0; }
}

.pro-table__search-caret {
  margin-left: 2px;
  transition: transform 0.2s ease;

  &.is-open { transform: rotate(180deg); }
}

/*
 * A filter wide enough to need two columns -- a date range with times in it is
 * about 340px before the label. Pages ask for this on the form-item; how much
 * they get is the grid's to say, since it is the only side that knows whether
 * there are two columns to give. (`span 1`, where a one-column panel lands, is
 * the same placement as no rule at all.)
 */
.pro-table__search :deep(.el-form-item.is-wide) {
  grid-column: span var(--wide-span);
}

/*
 * Edge to edge on a phone: the data card is the whole viewport there, so its
 * border and radius frame the content against nothing.
 */
@media (max-width: 767px) {
  .pro-table__data-panel {
    border: 0;
    border-radius: 0;
  }
}
/*
 * The floating action button.
 *
 * Fixed to the viewport rather than the list, so it stays reachable while the
 * list scrolls. 56px is the Material size and comfortably past the 44px iOS
 * minimum; bottom-right is where a thumb rests on a phone held in either hand.
 */
.pro-table__fab {
  position: fixed;
  right: 16px;
  bottom: 24px;
  z-index: 100;
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 8px;
}

.pro-table__fab-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 56px;
  height: 56px;
  color: #fff;
  cursor: pointer;
  background: var(--ga-brand, #1668dc);
  border: none;
  border-radius: 50%;
  box-shadow: 0 4px 12px rgb(0 0 0 / 18%);
  transition: transform 0.2s ease;

  .el-icon { font-size: 24px; }

  &.is-open { transform: rotate(45deg); }
}

.pro-table__fab-menu {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 8px;
  padding: 8px;
  background: var(--ga-bg-container, #fff);
  border: 1px solid var(--ga-border-light, #0505050f);
  border-radius: 10px;
  box-shadow: 0 6px 20px rgb(0 0 0 / 12%);

  // The page's own buttons, restacked. Element Plus lays sibling buttons out
  // in a row with a left margin; here each one is a full-width menu entry.
  :deep(.el-button) {
    justify-content: flex-start;
    min-width: 120px;
    min-height: 40px;
    margin: 0 !important;
  }
}

.pro-table__fab-refresh { justify-content: flex-start; }

// Clears the button so it never covers the last card.
@media (max-width: 767px) {
  .pro-table__data { padding-bottom: 72px; }
}

/*
 * The filter sheet.
 *
 * label-position: top rather than left -- a left label column costs horizontal
 * room the controls need, and stacked labels are what a phone form looks like.
 */
:global(.pro-table__sheet) {
  border-radius: 16px 16px 0 0;

  .el-drawer__body { padding: 0 16px 16px; }
}

.pro-table__sheet-grip {
  width: 36px;
  height: 4px;
  margin: 8px auto 12px;
  background: var(--ga-border, #d9d9d9);
  border-radius: 2px;
}

.pro-table__sheet-form {
  :deep(.el-form-item) { margin-bottom: 14px; }

  /* No !important: the pages no longer set a width on their search controls,
     and Element Plus's own widths are a single class each. */
  :deep(.el-input),
  :deep(.el-select),
  :deep(.el-tree-select),
  :deep(.el-date-editor) { width: 100%; }
}

.pro-table__sheet-actions {
  display: flex;
  gap: 10px;
  padding-top: 4px;

  :deep(.el-button) {
    flex: 1;
    min-height: 44px;
    margin: 0;
  }
}

.pro-table__filter-bar {
  display: flex;
  justify-content: flex-start;
  padding-bottom: 8px;
  margin-bottom: 8px;
  border-bottom: 1px solid var(--ga-border-light);
}

.pro-table__filter-icon { margin-right: 4px; }

/*
 * The toolbar sits on the right, over the table's right edge, where the row
 * actions and the pager also are. Left-aligned it started a second column of
 * interaction on a page that already has one, and the refresh button was
 * stranded on the far side of it.
 */
.pro-table__toolbar {
  display: flex;
  align-items: center;
  /*
   * row-reverse rather than reordering the markup. Pages declare their toolbar
   * most-important-first -- add, then edit, then delete -- which is the order
   * Tab and a screen reader should follow, and the order 27 pages already
   * write. Visually the run reads toward the right edge, so the primary action
   * belongs at that end; reversing here puts it there without moving it in the
   * DOM or asking every page to rewrite its slot backwards.
   *
   * justify-content: flex-start with the row reversed packs the row against
   * the right -- the main axis now runs right to left.
   */
  flex-direction: row-reverse;
  justify-content: flex-start;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

/*
 * One step down from the page's default button. These are secondary to the
 * table -- the row is chrome above the data, not the point of the screen --
 * and at the default 32px with 14px text they carried more weight than the
 * rows they act on.
 */
.pro-table__toolbar :deep(.el-button) {
  height: 28px;
  padding: 0 12px;
  font-size: 13px;
}

.pro-table__refresh {
  flex-shrink: 0;
  /*
   * Last in the markup, which the reversed row would otherwise put at the far
   * left -- adrift from the buttons it belongs beside. A negative order pulls
   * it back to the start of the reversed line, i.e. the right-hand end of the
   * run, leaving the primary action against the table's edge and refresh just
   * inside it.
   */
  order: -1;
  /* It re-reads what is on screen rather than changing it, so it sits slightly
     apart from the actions instead of in the same run. */
  margin-left: 4px;
  /* Circle: overrides the toolbar's button padding, and matches the round
     instrument buttons the rest of the chrome speaks in. */
  width: 28px;
  padding: 0;
  border-radius: 50%;
}

/*
 * Empty state: the stock el-empty drawing is the one place a list page shows
 * something that is not ours. The image slot is filled by the component
 * markup, so this is done in CSS -- the stock drawing is retired and the
 * brand's wave motif (the same path the login backdrop and the hero use)
 * takes its place, drawn from a data URI onto a quiet plate.
 */
.pro-table :deep(.el-empty__image) {
  width: 160px;
  height: 112px;
  background: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 160 112'%3E%3Crect x='24' y='30' width='112' height='52' rx='14' fill='none' stroke='%23e8edf3' stroke-width='3'/%3E%3Cpath d='M40 56c6-5 12-5 18 0s12 5 18 0 12-5 18 0 12 5 18 0' fill='none' stroke='%2313c2c2' stroke-width='3' stroke-linecap='round'/%3E%3C/svg%3E") no-repeat center / contain;

  img {
    display: none;
  }
}

/* el-table renders the cell, so this needs :deep to reach it. Lives with the
   component that emits the class rather than in the global stylesheet. */
.pro-table :deep(.pro-table__actions .cell) {
  white-space: nowrap;
}

/*
 * The per-button fit (ActionsCell.ts renders these; the :deep chain runs
 * from .pro-table, whose scope id the slot-rendered elements do not carry).
 *
 * The flyout anchors to the sticky cell (the nearest positioned ancestor --
 * .cell is static), which is why the cell's own overflow: hidden does not
 * clip it: clipping only reaches descendants whose containing block passes
 * through the clipper. A transparent fixed mask under it catches the
 * outside click, the way a popper would, without owing Element Plus a
 * controlled dropdown.
 */
.pro-table :deep(.pro-table__actions-cell) {
  display: flex;
  gap: 12px;
  align-items: center;
  justify-content: center;
  min-width: 0;

  /* The flex gaps own the spacing; Element Plus's own 12px between sibling
     buttons would double it. */
  .el-button + .el-button { margin-left: 0; }
}

/* The full button run, invisible and out of flow -- what measure() reads so
   the fit is computed from real widths, never from a clipped layout. */
.pro-table :deep(.pro-table__actions-ghost) {
  position: absolute;
  top: 0;
  left: 0;
  display: flex;
  gap: 12px;
  align-items: center;
  visibility: hidden;
  pointer-events: none;
  white-space: nowrap;

  .el-button + .el-button { margin-left: 0; }
}

.pro-table :deep(.pro-table__actions-row) {
  display: flex;
  gap: 12px;
  align-items: center;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;

  .el-button + .el-button { margin-left: 0; }
}

.pro-table :deep(.pro-table__actions-more) {
  display: inline-flex;
  flex-shrink: 0;
  gap: 2px;
  align-items: center;
  padding: 0;
  font-size: 13px;
  color: var(--el-color-primary);
  cursor: pointer;
  background: none;
  border: none;
}

.pro-table :deep(.pro-table__actions-more-icon) {
  /* The More icon is a horizontal ⋯; stood on end it is the ⋮ the rest of
     the admin reads as "more". */
  transform: rotate(90deg);
}

/*
 * The mask and flyout teleport to <body>, so they leave this component's
 * subtree and every .pro-table-anchored selector stops matching -- :global
 * it is. Coordinates arrive inline (top/right from the trigger's rect at
 * open time); fixed against the viewport beats the sticky cells' paint
 * order, which is what covered an in-table flyout.
 */
:global(.pro-table__actions-mask) {
  position: fixed;
  inset: 0;
  z-index: 1999;
}

:global(.pro-table__actions-flyout) {
  position: fixed;
  z-index: 2000;
  display: flex;
  min-width: 130px;
  flex-direction: column;
  align-items: stretch;
  padding: 6px;
  background: var(--el-bg-color-overlay, #fff);
  border: 1px solid var(--el-border-color-light);
  border-radius: 10px;
  box-shadow: var(--el-box-shadow-light);
}

/* Flat :global selectors, not nested under the block above: a selector nested
   in :global still gets the scoped attribute appended, and the menu's buttons
   -- rendered by the page's slot -- carry the page's scope id, not this
   component's. Nested rules would never match.
 *
 * Menu rows: a hairline divider between rows and a soft hover so the rows
 * read as menu items. The color is NOT overridden -- these are the page's
 * link buttons, and forcing the menu's dark text made a hovered row read as
 * a different kind of control than the inline links beside it; the flyout
 * rows keep the same primary blue the row shows. */
:global(.pro-table__actions-flyout .el-button) {
  justify-content: center;
  margin: 0;
  padding: 7px 14px;
  border-radius: 6px;
}

:global(.pro-table__actions-flyout .el-button:hover) {
  background: var(--el-fill-color-light);
}

/* The divider: an inset hairline on every row after the first -- the button's
   own width, inset by the container's 6px padding, so the line reads as a
   separator inside the card rather than a rule across the whole menu. */
:global(.pro-table__actions-flyout .el-button + .el-button) {
  margin-left: 0;
  border-top: 1px solid var(--el-border-color-extra-light);
  border-top-right-radius: 0;
  border-top-left-radius: 0;
}

:global(.pro-table__actions-flyout .el-button + .el-button:last-child) {
  border-bottom-right-radius: 6px;
  border-bottom-left-radius: 6px;
}
</style>
