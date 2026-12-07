import { defineStore } from 'pinia'

import { listActiveBroadcasts } from '@/api/nasub'

/**
 * 生效播报（导航栏播报条的数据源）。
 *
 * 单独一个 store 而不是组件内状态，因为布局有两处要读同一份事实：
 * layout/index.vue 决定播报条显不显示，AppMain 按「播报条在」补顶部留白
 * （fixed-header 的高度 AppMain 也有一份硬编码口径，两处读不同事实就会
 * 留一条空白——同 tagsView 的既有约定）。条目本身由播报条组件驱动拉取。
 */
export const useBroadcastStore = defineStore('broadcast', {
  state: () => ({
    items: [] as { id: number; title: string; content: string }[],
    /** 首拉是否完成：失败后允许重试，成功后布局内切页不再重复拉。 */
    loaded: false,
    loading: false
  }),
  actions: {
    async fetchActive() {
      if (this.loading) return
      this.loading = true
      try {
        const res = await listActiveBroadcasts()
        // 倒序（最新在前）是后端给的展示顺序，这里原样存，播报条按下标轮播。
        this.items = (res.data?.list || []).map(b => ({ id: b.id, title: b.title, content: b.content }))
        this.loaded = true
      } finally {
        this.loading = false
      }
    },
    /** 首拉一次；失败（已上报）不置 loaded，下次进入布局再试。 */
    ensure() {
      if (!this.loaded) return this.fetchActive()
      return Promise.resolve()
    }
  }
})
