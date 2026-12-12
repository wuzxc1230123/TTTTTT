<template>
  <div class="board-panel">
    <!-- 工具行：更新时间 + 手动刷新 -->
    <div class="board-toolbar">
      <span v-if="updatedAt" class="sync">{{ updatedAt }}</span>
      <el-button
        circle
        :icon="Refresh"
        :title="t('dashboard.board.refresh')"
        :loading="loading"
        @click="load()"
      />
    </div>

    <!-- 指标卡：密钥数量 / 消耗 Token（近24h）/ 消耗 Token（累计） -->
    <el-row v-if="stats" :gutter="12" class="stat-row">
      <el-col v-for="card in cards" :key="card.key" :xs="24" :sm="8">
        <el-card shadow="never" class="stat-card">
          <div class="stat-head">
            <span class="stat-icon" :class="card.tone">
              <el-icon><component :is="card.icon" /></el-icon>
            </span>
            <span class="stat-name">{{ card.name }}</span>
          </div>
          <div class="stat-value">{{ card.value }}</div>
          <div class="stat-sub">{{ card.sub }}</div>
        </el-card>
      </el-col>
    </el-row>

    <!-- 空态/不可用 -->
    <el-card v-if="!stats" shadow="never" class="empty-card">
      <el-empty :description="failed ? t('dashboard.board.unavailable') : t('dashboard.board.empty')" />
    </el-card>
  </div>
</template>

<script setup lang="ts">
/**
 * 控制台本地统计面板：读后端现查的本地数据（密钥主表 + 日志同步落库的
 * 请求日志），接口永不触碰站点。前端 180s 轮询一次整包——页面隐藏即暂
 * 停，回来即补拉。页面只出三张指标卡，没有分布图。
 */
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Ticket, Histogram, Coin, Refresh
} from '@element-plus/icons-vue'
import { getBoardStats, type BoardStats } from '@/api/nasub'
import { useVisiblePolling } from '@/composables/useVisiblePolling'
import { formatCompact, formatCount } from './format'

defineOptions({ name: 'BoardPanel' })

const { t } = useI18n()

// 后端已无缓存包与版本语义（本地现查，响应小），轮询就是整包取：节奏与
// 日志同步同拍 180s，页面隐藏跳过节拍、回来后的下一跳自动补。
const POLL_MS = 180_000

const stats = ref<BoardStats | null>(null)
const loading = ref(false)
const failed = ref(false)
// 最近一次成功加载的时刻（客户端时钟，仅展示）。
const updatedAt = ref('')

const cards = computed(() => {
  const { keys, usage } = stats.value ?? {}
  if (!keys || !usage) return []
  return [
    {
      key: 'keys', icon: Ticket, tone: 'blue',
      name: t('dashboard.board.keys'),
      value: formatCount(keys.total),
      sub: t('dashboard.board.keysSub', { on: formatCount(keys.enabled), off: formatCount(keys.disabled) })
    },
    {
      key: 'tokens24', icon: Histogram, tone: 'purple',
      name: t('dashboard.board.tokens24'),
      value: formatCompact(usage.tokens),
      sub: `${t('dashboard.board.last24')} · ${formatCount(usage.requests)} ${t('dashboard.board.requestsUnit')}`
    },
    {
      key: 'tokensTotal', icon: Coin, tone: 'green',
      name: t('dashboard.board.tokensTotal'),
      value: formatCompact(usage.tokens_total),
      sub: t('dashboard.board.tokensTotalSub')
    }
  ]
})

/** 手动刷新与轮询同一条路：整包取，接口小，不值得区分轻重。 */
async function load() {
  loading.value = true
  try {
    const res = await getBoardStats()
    stats.value = res.data
    const at = new Date()
    const p = (v: number) => String(v).padStart(2, '0')
    updatedAt.value = `${t('dashboard.board.updatedAt')} ${p(at.getHours())}:${p(at.getMinutes())}:${p(at.getSeconds())}`
    failed.value = false
  } catch {
    // 拦截器已提示过一次；首页不重复弹错，仅在无数据时落空态。
    failed.value = true
  } finally {
    loading.value = false
  }
}

const poll = () => load()
// 首次进入、以及从 keep-alive 缓存回到首页，都重取一次：离开了多久没数，
// 定时节拍补齐。轮询只在页面看得见时进行（useVisiblePolling 内部处理）。
useVisiblePolling(POLL_MS, poll, poll)
onMounted(poll)
</script>

<style lang="scss" scoped>
.board-panel {
  .board-toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 12px;

    .sync {
      // 设计令牌而非硬编码灰：暗色方案下 #606266/#909399 会跌破 4.5:1
      // （dark-mode-audit 实测 2.70:1），token 两套主题都过审计。
      color: var(--ga-text-3);
      font-size: 13px;
    }
  }

  .stat-row {
    margin-bottom: 12px;
  }

  .stat-card {
    margin-bottom: 12px;
    border-radius: var(--ga-radius-lg);

    :deep(.el-card__body) {
      padding: 16px 20px;
    }

    .stat-head {
      display: flex;
      align-items: center;
      gap: 8px;
    }

    .stat-icon {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: 28px;
      height: 28px;
      border-radius: var(--ga-radius);
      color: #fff;

      // 色板与设计令牌对齐:同样的六个 tone 槽位,颜色改由语义/图表
      // 令牌供给,明暗主题与品牌换色自动跟随。
      &.blue {
        background: var(--ga-chart-1);
      }

      &.green {
        background: var(--ga-chart-4);
      }

      &.purple {
        background: var(--ga-chart-3);
      }

      &.chart {
        background: var(--ga-chart-2);
      }
    }

    .stat-name {
      color: var(--ga-text-2);
      font-size: 14px;
    }

    .stat-value {
      margin-top: 10px;
      font-size: 28px;
      font-weight: 700;
      line-height: 1.2;
      letter-spacing: -0.02em;
      font-variant-numeric: tabular-nums;
    }

    .stat-sub {
      margin-top: 6px;
      color: var(--ga-text-3);
      font-size: 12px;
    }
  }

  .empty-card {
    border-radius: var(--ga-radius-lg);
  }
}
</style>
