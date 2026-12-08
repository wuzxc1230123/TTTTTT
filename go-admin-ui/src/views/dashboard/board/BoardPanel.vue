<template>
  <div class="board-panel">
    <!-- 工具行：站点选择 + 同步状态 + 手动刷新 -->
    <div class="board-toolbar">
      <el-select v-model="selected" class="site-select" size="default">
        <el-option :label="t('dashboard.board.allSites')" :value="0" />
        <el-option
          v-for="s in pkg?.sites ?? []"
          :key="s.pool_id"
          :label="siteLabel(s)"
          :value="s.pool_id"
        >
          <span class="site-option">
            <span class="dot" :class="s.up ? 'up' : 'down'" />
            {{ siteLabel(s) }}
          </span>
        </el-option>
      </el-select>
      <span class="sync" :class="syncTone">
        {{ syncText }}
      </span>
      <el-button
        circle
        :icon="Refresh"
        :title="t('dashboard.board.refresh')"
        :loading="loading"
        @click="load(true)"
      />
    </div>

    <!-- 指标卡：上排 请求数/消耗/Token 数，下排 RPM/TPM/在线账号 -->
    <el-row v-if="view" :gutter="12" class="stat-row">
      <el-col v-for="card in cards" :key="card.key" :xs="12" :sm="8" :md="8">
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

    <!-- 消耗分布：总计 + 粒度/范围/口径切换（时间轴对齐 new-api 数据看板） -->
    <el-card v-if="view" shadow="never" class="chart-card">
      <div class="chart-head">
        <div class="chart-title">
          <span class="stat-icon chart"><el-icon><Histogram /></el-icon></span>
          <span class="stat-name">{{ t('dashboard.board.modelSpend') }}</span>
          <span class="chart-total">{{ t('dashboard.board.total') }}: {{ formatUsd(chartTotalUsd) }}</span>
        </div>
        <div class="chart-toggles">
          <el-radio-group v-model="granularity" size="small">
            <el-radio-button value="hour">{{ t('dashboard.board.granularityHour') }}</el-radio-button>
            <el-radio-button value="day">{{ t('dashboard.board.granularityDay') }}</el-radio-button>
            <el-radio-button value="week">{{ t('dashboard.board.granularityWeek') }}</el-radio-button>
          </el-radio-group>
          <el-select v-model="range" class="range-select" size="small">
            <el-option v-for="v in rangePresets" :key="v" :label="rangeLabel(v)" :value="v" />
          </el-select>
          <el-radio-group v-model="groupBy" size="small">
            <el-radio-button value="model">{{ t('dashboard.board.byModel') }}</el-radio-button>
            <el-radio-button value="vendor">{{ t('dashboard.board.byVendor') }}</el-radio-button>
          </el-radio-group>
          <el-radio-group v-model="chartType" size="small">
            <el-radio-button value="bar">{{ t('dashboard.board.bar') }}</el-radio-button>
            <el-radio-button value="area">{{ t('dashboard.board.area') }}</el-radio-button>
          </el-radio-group>
        </div>
      </div>
      <!-- 空态与画布互为兄弟：echarts 对自己的容器做命令式 DOM 操作，
           el-empty 若放在画布容器内会被它动掉（实测被摘出文档）。 -->
      <BoardChart
        v-if="chartRows.length"
        :rows="chartRows"
        :group-by="groupBy"
        :chart-type="chartType"
        :granularity="granularity"
        :window-hours="chartWindow"
      />
      <el-empty
        v-else
        class="chart-empty"
        :description="t('dashboard.board.chartEmpty')"
        :image-size="64"
      />
    </el-card>

    <!-- 空态/不可用 -->
    <el-card v-if="!view" shadow="never" class="empty-card">
      <el-empty :description="failed ? t('dashboard.board.unavailable') : t('dashboard.board.empty')" />
    </el-card>
  </div>
</template>

<script setup lang="ts">
/**
 * 平台数据看板面板：读后台缓存数据包（worker 每轮整包重写，读接口永不
 * 触碰站点），前端 60s 轮询一次并带 version 短路——页面隐藏即暂停，回
 * 来即补拉。站点切换与时间轴切换都纯前端过滤聚合，不产生任何额外请求；
 * 高并发访问首页时站点侧负载为零。
 *
 * 时间轴对齐 new-api 数据看板：粒度 小时/天/周，切换粒度联动默认范围
 * （24 小时/7 天/29 天）；小时档可选 24/36/48 小时（裁到后端序列窗口），
 * 天/周档预设 7/14/29 天。
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Ticket, Coin, Histogram, Odometer, Lightning, Avatar, Refresh
} from '@element-plus/icons-vue'
import { getBoard, type BoardModelHour, type BoardPackage, type BoardSite } from '@/api/nasub'
import { useVisiblePolling } from '@/composables/useVisiblePolling'
import { formatCompact, formatCount, formatUsd } from './format'
import {
  DAY_RANGE_PRESETS, DEFAULT_RANGE, HOUR_RANGE_PRESETS, clipHours, filterDays,
  foldWeeks, type TimeGranularity
} from './timeline'
import BoardChart from './BoardChart.vue'

defineOptions({ name: 'BoardPanel' })

const { t } = useI18n()

// 首页与站点同步统一 3 分钟一轮：后端 boardevery 默认 180s，前端取同一
// 节奏轮询。轮询带 version 短路，内容未变即 {unchanged:true} 空响应；
// 页面隐藏即暂停，回来后的下一跳自动补。写入侧是否存活由服务端
// worker_stale 判断（按缓存行心跳，时钟以服务端为准）；内容版本只在数据
// 变化时移动。同步文案据此分两态：版本动了是“数据更新于 …”，版本原地
// 是“数据无变化 · 最后变动 …”——静默是健康态，别让时间戳自己说话。
const POLL_MS = 180_000

const pkg = ref<BoardPackage | null>(null)
const version = ref(0)
// 供应商视图（方案决策点 D2）：sites 只含其渠道所在站点、totals 只算这些。
// scope 是站点清单戳，轮询时随 version 回传——渠道到达/离开站点而平台包
// 未动时，靠它让服务端把整包重发，而不是误判「无变化」。
const scoped = ref(false)
const scope = ref('')
// 最近一次成功加载里版本是否原地没动（轮询短路或整包内容相同）：文案据此
// 区分“刚有更新”与“链路确认过无变化”，后者正是容易被读成“数据停更”的状态。
const quiet = ref(false)
const workerStale = ref(false)
const loading = ref(false)
const failed = ref(false)
const selected = ref(0)
const groupBy = ref<'model' | 'vendor'>('model')
const chartType = ref<'bar' | 'area'>('bar')
const granularity = ref<TimeGranularity>('hour')
// 范围值的单位随粒度：小时档是小时（24/36/48），天/周档是天（7/14/29）。
// 初值取自初始粒度——联动 watch 只在切换时触发，首帧不算。
const range = ref<number>(DEFAULT_RANGE[granularity.value])

/** 切粒度联动默认范围（new-api 的 TIME_RANGE_BY_GRANULARITY 口径）。 */
watch(granularity, g => {
  range.value = DEFAULT_RANGE[g]
})

/** 当前档位的可选项与标签单位。 */
const rangePresets = computed(() =>
  granularity.value === 'hour' ? HOUR_RANGE_PRESETS : DAY_RANGE_PRESETS)

function rangeLabel(v: number): string {
  return granularity.value === 'hour'
    ? t('dashboard.board.rangeHours', { h: v })
    : t('dashboard.board.rangeDays', { d: v })
}

/** 当前视图：所有站点用服务端合计，单站点用该站行；序列按选择拼接。
 *  sites 容忍 null（旧缓存包或空轮次）。 */
const view = computed(() => {
  const p = pkg.value
  const sites = p?.sites ?? []
  if (!p || !sites.length) return null
  if (selected.value === 0) {
    return {
      name: t('dashboard.board.allSites'),
      ...p.totals,
      series: sites.flatMap(s => s.series),
      daily: sites.flatMap(s => s.daily ?? [])
    }
  }
  const site = sites.find(s => s.pool_id === selected.value)
  return site
    ? { name: site.name, ...metricsOf(site), series: site.series, daily: site.daily ?? [] }
    : null
})

/** 后端小时序列的窗口（近 N 小时；旧缓存包按 24 兜底）。小时档位选得再
 *  大也只能裁到这个窗口——后端没升级时选 36/48 自动回落到 24。 */
const maxHourWindow = computed(() => pkg.value?.window_hours ?? 24)

/** 图表的小时窗口：所选小时档位裁到后端序列窗口内。 */
const chartWindow = computed(() => Math.min(range.value, maxHourWindow.value))

/** 图表数据按所选粒度/范围从缓存包里裁剪聚合——不发任何请求。小时序列
 *  先裁进所选小时窗口：停摆站保留的旧序列带着几天前的小时桶，会串味。 */
const chartRows = computed<BoardModelHour[]>(() => {
  const v = view.value
  if (!v) return []
  if (granularity.value === 'hour') return clipHours(v.series, chartWindow.value)
  const days = filterDays(v.daily, range.value)
  return granularity.value === 'week' ? foldWeeks(v.daily, range.value) : days
})

const chartTotalUsd = computed(() => chartRows.value
  .reduce((sum, r) => sum + r.quota_usd, 0))

const cards = computed(() => {
  const v = view.value
  if (!v) return []
  const last24 = t('dashboard.board.last24')
  return [
    { key: 'requests', icon: Ticket, tone: 'blue', name: t('dashboard.board.requests'), value: formatCompact(v.requests), sub: last24 },
    { key: 'spend', icon: Coin, tone: 'green', name: t('dashboard.board.spend'), value: formatUsd(v.quota_usd), sub: last24 },
    { key: 'tokens', icon: Histogram, tone: 'purple', name: t('dashboard.board.tokens'), value: formatCompact(v.tokens), sub: last24 },
    { key: 'rpm', icon: Odometer, tone: 'blue', name: t('dashboard.board.rpm'), value: formatCount(v.rpm), sub: t('dashboard.board.rpmDesc') },
    { key: 'tpm', icon: Lightning, tone: 'orange', name: t('dashboard.board.tpm'), value: formatCompact(v.tpm), sub: t('dashboard.board.tpmDesc') },
    { key: 'online', icon: Avatar, tone: 'pink', name: t('dashboard.board.online'), value: formatCount(v.online_accounts), sub: t('dashboard.board.current') }
  ]
})

/** 写入侧心跳超龄（服务端判断并随响应下发）：内容版本不随轮次移动后，
 *  “没有新包”不再等于“链路停了”——静默是健康态，心跳停了才是。 */
const isStale = computed(() => workerStale.value && !failed.value)

const syncTone = computed(() =>
  (failed.value ? 'failed' : isStale.value ? 'stale' : ''))

const syncText = computed(() => {
  if (!version.value) return ''
  if (failed.value) return t('dashboard.board.backendUnreachable')
  if (isStale.value) return t('dashboard.board.syncStale')
  const at = new Date(version.value * 1000)
  const p = (v: number) => String(v).padStart(2, '0')
  const hhmmss = `${p(at.getHours())}:${p(at.getMinutes())}:${p(at.getSeconds())}`
  return quiet.value
    ? `${t('dashboard.board.syncedQuiet')} ${hhmmss}`
    : `${t('dashboard.board.syncedAt')} ${hhmmss}`
})

function metricsOf(s: BoardSite) {
  return {
    requests: s.requests, tokens: s.tokens, quota_usd: s.quota_usd,
    rpm: s.rpm, tpm: s.tpm, online_accounts: s.online_accounts
  }
}

function siteLabel(s: BoardSite): string {
  return s.up ? s.name : `${s.name} · ${t('dashboard.board.offline')}`
}

/** force=true 不带 version——手动刷新一定拿整包；轮询带 version，未变即短
 *  路（服务端只回 generated_at 与 worker_stale），高并发轮询的响应体接近
 *  于零。 */
async function load(force = false) {
  loading.value = true
  const before = version.value
  try {
    const res = await getBoard(force ? undefined : version.value || undefined,
      force ? undefined : scope.value || undefined)
    const env = res.data
    if (env.package) {
      pkg.value = env.package
    }
    workerStale.value = !!env.worker_stale
    version.value = env.generated_at
    scoped.value = !!env.scoped
    scope.value = env.scope ?? ''
    // 版本原地没动 = 这一轮（含手动刷新的整包）向服务端确认过内容无变化。
    // 比较的是版本本身，不碰两端时钟，静默多久都不误判。
    quiet.value = before === env.generated_at
    failed.value = false
  } catch {
    // 拦截器已提示过一次；首页不重复弹错，仅在无数据时落空态。
    failed.value = true
  } finally {
    loading.value = false
  }
}

const poll = () => load(false)
// 首次进入、以及从 keep-alive 缓存回到首页，都整包重取（force）并带 loading：
// 离开了多久没数，带 version 短路的轻量轮询留给定时节拍。
const reload = () => load(true)

// 轮询只在页面看得见时进行：页面隐藏跳过节拍、回到可见即补；首页在
// keep-alive 缓存里，离开时停，回来时重启一个定时器并重取一次。首挂为什么
// 走 mounted、缓存后的再进入为什么走 activated，写在 useVisiblePolling 里
// （真机实测：只挂 activated，首次进入首页不发请求；定时器不随 deactivated
// 停，每次回到首页叠一个，轮询请求随切换次数成倍增长）。
useVisiblePolling(POLL_MS, poll, reload)
onMounted(reload)
</script>

<style lang="scss" scoped>
.board-panel {
  .board-toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 12px;

    .site-select {
      width: 220px;
    }

    .sync {
      // 设计令牌而非硬编码灰：暗色方案下 #606266/#909399 会跌破 4.5:1
      // （dark-mode-audit 实测 2.70:1），token 两套主题都过审计。
      color: var(--ga-text-3);
      font-size: 13px;

      &.stale {
        color: var(--ga-warning);
      }

      &.failed {
        color: var(--ga-danger);
      }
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

      &.orange {
        background: var(--ga-chart-5);
      }

      &.pink {
        background: var(--ga-chart-6);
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

  .chart-card {
    border-radius: 8px;

    :deep(.el-card__body) {
      padding: 16px 20px;
    }

    // 与画布同高的空态占位（画布 360px），保证卡片高度稳定
    .chart-empty {
      display: flex;
      align-items: center;
      justify-content: center;
      height: 360px;
    }

    .chart-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      flex-wrap: wrap;
      gap: 8px;
      margin-bottom: 8px;

      .chart-title {
        display: flex;
        align-items: center;
        gap: 8px;
      }

      .chart-total {
        color: var(--ga-text-3);
        font-size: 13px;
        margin-left: 8px;
      }

      .chart-toggles {
        display: flex;
        align-items: center;
        gap: 8px;

        .range-select {
          width: 110px;
        }
      }
    }
  }

  .empty-card {
    border-radius: var(--ga-radius-lg);
  }

  .site-option {
    display: inline-flex;
    align-items: center;
    gap: 8px;

    .dot {
      width: 8px;
      height: 8px;
      border-radius: 50%;

      // 在线点呼吸:同 admin.scss 的 ga-pulse 节奏,本地守卫降级
      &.up {
        background: var(--ga-success);
        animation: ga-pulse 2s var(--ga-ease) infinite;
      }

      &.down {
        background: var(--ga-text-disabled);
      }
    }
  }
}

@media (prefers-reduced-motion: reduce) {
  .board-panel .site-option .dot.up {
    animation: none;
  }
}
</style>
