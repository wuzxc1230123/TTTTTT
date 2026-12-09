import { defineStore } from 'pinia'

import { listActiveBroadcasts } from '@/api/nasub'

/**
 * 生效播报（每日播报弹窗的数据源）。
 *
 * 单独一个 store：BroadcastDialog 驱动拉取（挂载首拉 + 5 分钟可见轮询，
 * 当天新发布的播报就是从这条轮询进来的），管理端 BroadcastPanel 每次增删
 * 改后也调 fetchActive 让弹窗立即跟上。倒序（最新在前）是后端给的展示
 * 顺序，原样存，弹窗按它列条目。
 */
export const useBroadcastStore = defineStore('broadcast', {
  state: () => ({
    items: [] as { id: number; title: string; content: string; createdAt?: number }[],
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
        // 倒序（最新在前）是后端给的展示顺序，原样存，弹窗按它列条目；
        // createdAt（unix 秒）带上，弹窗每条标发布时间。
        this.items = (res.data?.list || []).map(b => ({ id: b.id, title: b.title, content: b.content, createdAt: b.createdAt }))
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
