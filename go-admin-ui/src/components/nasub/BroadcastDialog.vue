<template>
  <!-- 每日播报弹窗（layout/index.vue 挂载，替代原导航栏下方的跑马灯播报条）：
       一次列出当天所有还没确认过的生效播报，点「确认」记账收摊。账本记在
       localStorage（按播报 id × 当天日期），「每天一次」落在人-浏览器这一级：
       同一条播报今天确认过就不再弹；跨天日期对不上、账本作废，重新弹一次；
       当天新发布的播报不在账本里，轮询拉到后单独获得属于它的一次。 -->
  <el-dialog
    v-model="visible"
    :title="$t('nasub.broadcastDialog.title')"
    width="560px"
    append-to-body
    :close-on-click-modal="false"
    :close-on-press-escape="false"
    :show-close="false"
    class="ga-dlg"
  >
    <div class="broadcast-list">
      <div v-for="item in pending" :key="item.id" class="broadcast-item">
        <div class="item-title">{{ item.title }}</div>
        <div v-if="item.content" class="item-content">{{ item.content }}</div>
      </div>
    </div>
    <template #footer>
      <el-button type="primary" @click="confirmAll">{{ $t('nasub.broadcastDialog.confirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'

import { useBroadcastStore } from '@/stores/broadcast'
import { useVisiblePolling } from '@/composables/useVisiblePolling'

/**
 * 播报弹窗：显隐自己驱动——watch「未确认集合」，有就经 v-model 弹开，
 * 确认/撤下后集合空了就收起（宿主只管把 v-model:visible 接在一个 ref 上）。
 * 取数沿用原播报条的节奏：首次挂载拉一次，之后每 5 分钟同步最新集合——
 * 页面隐藏时跳拍，回来先补一拍；新播报就是从这条轮询进来的。
 *
 * 关窗只留「确认」一条路（叉 / ESC / 点遮罩全禁）：「点了确认才不弹」是
 * 承诺，半路溜掉等于没弹过——账本没记，watch 还攥着未确认集合，本会话内
 * 任何一拍都会把弹窗再顶回来。
 */
defineOptions({ name: 'NaSubBroadcastDialog' })

const visible = defineModel<boolean>('visible', { default: false })

/** 最新集合的同步节奏：5 分钟一次（原播报条同款）。 */
const REFRESH_MS = 300_000

// ---- 当天已确认的账本：localStorage 里只存 {day, ids}，跨天即作废 ────
const LEDGER_KEY = 'nasub.broadcast.confirmed'

/** 本地时区的当天日期 YYYY-MM-DD：弹不弹以「哪一天」为准，跨天清零。 */
const today = () => {
  const d = new Date()
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
}

/** 账本读成 Set；日期不是今天或键值损坏都当空账（跨天 / 坏档一律重弹）。 */
const readLedger = (): Set<number> => {
  try {
    const saved = JSON.parse(localStorage.getItem(LEDGER_KEY) || 'null') as { day?: string; ids?: number[] } | null
    if (saved && saved.day === today() && Array.isArray(saved.ids)) return new Set(saved.ids)
  } catch {
    // 键值损坏不应挂掉整个布局
  }
  return new Set()
}

const confirmed = ref<Set<number>>(readLedger())

const store = useBroadcastStore()

/** 还没确认过的生效播报：弹窗正文与显隐都按它算。 */
const pending = computed(() => store.items.filter(b => !confirmed.value.has(b.id)))

// 显隐跟着未确认集合走：首拉到位、轮询拉到新条都从这弹开；确认或管理员
// 停用后集合空了就收起。immediate 兜住「store 已载入、账本有漏」时弹窗
// 重挂的场景——那一步没有任何状态变化可等。
watch(pending, list => { visible.value = list.length > 0 }, { immediate: true })

/** 点确认：当前未确认的全部记账（当天内不再弹），集合清空、弹窗随之收起。 */
const confirmAll = () => {
  confirmed.value = new Set([...confirmed.value, ...pending.value.map(b => b.id)])
  try {
    localStorage.setItem(LEDGER_KEY, JSON.stringify({ day: today(), ids: [...confirmed.value] }))
  } catch {
    // 隐私模式存不进：会话内的 ref 已记账，本轮不再弹
  }
  visible.value = false
}

onMounted(() => {
  void store.ensure()
})

useVisiblePolling(REFRESH_MS, () => { void store.fetchActive() })
</script>

<style lang="scss" scoped>
/* 原播报条的红色沿用：标题仍是「要紧事」的信号，正文退回常规色好长读。 */
.broadcast-list {
  max-height: 60vh;
  overflow: auto;
}

.broadcast-item {
  padding: 12px 0;

  &:first-child {
    padding-top: 0;
  }

  & + .broadcast-item {
    border-top: 1px solid var(--el-border-color-lighter);
  }

  .item-title {
    color: var(--el-color-danger);
    font-weight: 700;
    line-height: 22px;
  }

  .item-content {
    margin-top: 4px;
    color: var(--el-text-color-regular);
    line-height: 1.6;
    white-space: pre-wrap;
    word-break: break-word;
  }
}
</style>
