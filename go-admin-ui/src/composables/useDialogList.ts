import { ref } from 'vue'
import type { Ref } from 'vue'

/**
 * 弹窗内嵌列表的状态机：rows/loading/total/页码 + load()。
 *
 * 主列表页已有 useTable；弹窗里的子列表比它小两号——只要「打开弹窗取数、
 * 换页重取、失败清空（拦截器已报错，不再叠第二条 toast）」这一件事。
 * fetch 拿到当页页码后返回 `{ list, count }` 信封或裸数组，两者都收。
 *
 * 不收编带筛选+跨页勾选（reserve-selection）的大弹窗表：那已经是一个
 * useTable 的形状，硬套会丢掉勾选语义——这类表直接用 useTable。
 */
export interface DialogListPage {
  pageIndex: number
  pageSize: number
}

export function useDialogList<TRow>(
  fetch: (page: DialogListPage) => Promise<TRow[] | { list?: TRow[], count?: number }>,
  options: { pageSize?: number } = {}
) {
  const rows: Ref<TRow[]> = ref([])
  const loading = ref(false)
  const pageIndex = ref(1)
  const pageSize = options.pageSize ?? 10
  const total = ref(0)

  /**
   * Identifies the most recent load. A response that lands after a newer one
   * was asked for is dropped: the page index or filter it belongs to is no
   * longer what the dialog shows (useTable keeps the same guard).
   */
  let currentToken = 0

  const load = async() => {
    const token = ++currentToken
    loading.value = true
    try {
      const data = await fetch({ pageIndex: pageIndex.value, pageSize })
      if (token !== currentToken) return
      if (Array.isArray(data)) {
        rows.value = data
        total.value = data.length
      } else {
        rows.value = data.list ?? []
        total.value = data.count ?? 0
      }
    } catch {
      if (token !== currentToken) return
      // 拦截器已报错：弹窗内只清空行集，不叠第二条提示。
      rows.value = []
      total.value = 0
    } finally {
      if (token === currentToken) loading.value = false
    }
  }

  /** Pagination 的 @pagination 处理器：v-model:page 已先行更新 pageIndex。 */
  const onPageChange = () => {
    void load()
  }

  /** 打开弹窗/换筛选时归位：回到第一页并清掉上一轮的行集。在途的那一页
   *  作废——它回来会把刚清掉的行集再填上。 */
  const reset = () => {
    currentToken++
    loading.value = false
    pageIndex.value = 1
    rows.value = []
    total.value = 0
  }

  return { rows, loading, pageIndex, pageSize, total, load, onPageChange, reset }
}
