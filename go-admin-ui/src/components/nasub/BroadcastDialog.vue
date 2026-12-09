<template>
  <!-- 每日播报弹窗（layout/index.vue 挂载，替代原导航栏下方的跑马灯播报条）：
       一次列出当天所有还没确认过的生效播报，点「确认」记账收摊。账本记在
       localStorage（按播报 id × 当天日期），「每天一次」落在人-浏览器这一级：
       同一条播报今天确认过就不再弹；跨天日期对不上、账本作废，重新弹一次；
       当天新发布的播报不在账本里，轮询拉到后单独获得属于它的一次。 -->
  <el-dialog
    v-model="visible"
    :title="$t('nasub.broadcastDialog.title')"
    append-to-body
    :close-on-click-modal="false"
    :close-on-press-escape="false"
    :show-close="false"
    class="ga-dlg ga-dlg--xs"
  >
    <!-- 说明行：喇叭徽标（new-api 公告面板的 IconBadge 位）+ 待确认计数，
         一眼看清有几条、确认的后果 -->
    <div class="dialog-sub">
      <span class="sub-badge" aria-hidden="true"><el-icon><Bell /></el-icon></span>
      <span>{{ $t('nasub.broadcastDialog.pendingCount', { count: pending.length }) }}</span>
    </div>
    <div class="broadcast-list">
      <div v-for="(item, idx) in pending" :key="item.id" class="broadcast-item">
        <!-- 左侧要点圆点 + 标题/「新」标/时间同行：行形取自 new-api 公告
             列表（状态点 + 标题 + 日期），正文随标题铺开可换行 -->
        <span class="item-dot" aria-hidden="true" />
        <div class="item-body">
          <div class="item-head">
            <span class="item-title">{{ item.title }}</span>
            <el-tag v-if="isFresh(item)" class="item-new" type="danger" size="small" effect="light" round>
              {{ $t('nasub.broadcastDialog.newTag') }}
            </el-tag>
            <time v-if="item.createdAt" class="item-time">
              <span class="time-idx">{{ idx + 1 }}.</span> {{ formatTime(item.createdAt) }}
            </time>
          </div>
          <div v-if="item.content" class="item-content">{{ item.content }}</div>
        </div>
      </div>
    </div>
    <template #footer>
      <el-button type="primary" @click="confirmAll">{{ $t('nasub.broadcastDialog.confirm') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Bell } from '@element-plus/icons-vue'

import { useBroadcastStore } from '@/stores/broadcast'
import { useVisiblePolling } from '@/composables/useVisiblePolling'
import { fmtMinute } from '@/utils/format'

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

const { t } = useI18n()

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

/** 还没确认过的生效播报：弹窗正文与显隐都按它算。展示按发布时间倒序
 * （最新的在最上，同秒按 id 倒序兜底）——与后端 id 倒序互为保险。 */
const pending = computed(() =>
  store.items
    .filter(b => !confirmed.value.has(b.id))
    .sort((a, b) => (b.createdAt ?? 0) - (a.createdAt ?? 0) || b.id - a.id)
)

/** 当天发布的播报标「新」：不是今天发的条目不给标，旧公告重弹不打新标。 */
const isFresh = (item: { createdAt?: number }) => {
  if (!item.createdAt) return false
  const d = new Date(item.createdAt * 1000)
  const now = new Date()
  return d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()
}

/** 发布时间标签（unix 秒）：今天发只说钟点，今年发省年份，跨年带全日期——
 * 常态只看「今天几点发的」，旧播报一眼分得清新旧。 */
const formatTime = (sec?: number) => {
  if (!sec) return ''
  const d = new Date(sec * 1000)
  const now = new Date()
  const whole = fmtMinute(d)
  if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) {
    return `${t('nasub.broadcastDialog.todayLabel')} ${whole.slice(11)}`
  }
  if (d.getFullYear() === now.getFullYear()) return whole.slice(5)
  return whole
}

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
/* 说明行：喇叭徽标 + 计数（new-api 公告面板的 badge + description 位）。 */
.dialog-sub {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
  font-size: 12px;
  color: var(--el-text-color-secondary);

  .sub-badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 26px;
    height: 26px;
    border-radius: 8px;
    background: var(--el-color-warning-light-9);
    color: var(--el-color-warning);
    font-size: 15px;
  }
}

/* 列表滚动区封顶，条多在弹窗内滚（new-api 公告面板 max-h 同口径）。 */
.broadcast-list {
  max-height: min(60vh, 520px);
  overflow: auto;
}

/* 行形取自 new-api 公告列表：要点圆点 + 标题/日期同行 + 分隔线。 */
.broadcast-item {
  display: flex;
  gap: 10px;
  padding: 12px 2px;
  border-radius: 4px;

  &:first-child {
    padding-top: 0;
  }

  &:last-child {
    padding-bottom: 4px;
  }

  & + .broadcast-item {
    border-top: 1px solid var(--el-border-color-lighter);
  }

  .item-dot {
    flex: none;
    width: 8px;
    height: 8px;
    margin-top: 7px;
    border-radius: 50%;
    background: var(--el-color-warning);
  }

  .item-body {
    flex: 1 1 auto;
    min-width: 0;
  }

  .item-head {
    display: flex;
    align-items: baseline;
    gap: 8px;
    /* 窄弹窗里标题过长时时间折到下一行右对齐，不挤压标题 */
    flex-wrap: wrap;
  }

  /* 配色口径：标题用主文字色（不再红），加粗即重点；暖橙圆点是唯一的
       行级强调，红只留给「新」标——红从「整条都急」收敛成「标记一件事」。 */
  .item-title {
    color: var(--el-text-color-primary);
    font-weight: 700;
    line-height: 22px;
    word-break: break-word;
  }

  /* 当天新发布的播报带「新」标（el-tag 基线对齐随 head 的 baseline）。 */
  .item-new {
    flex: none;
  }

  .item-time {
    flex: none;
    margin-left: auto;
    font-size: 12px;
    color: var(--el-text-color-secondary);
    white-space: nowrap;

    /* 序号：倒序排好后第 1 条就是最新的，读起来有序。 */
    .time-idx {
      color: var(--el-text-color-placeholder);
    }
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
