<template>
  <div ref="el" class="board-chart" />
</template>

<script setup lang="ts">
/**
 * 模型消耗分布图（echarts 按需动态加载——首页是首屏页面，图表库不进
 * 首屏包）。堆叠柱状图或面积图，按模型或按厂商聚合，与参考看板的经典
 * 模式一致。序列（y 轴）是美元消耗。时间轴粒度（小时/天/周）与轴标签
 * 格式对齐 new-api 的数据看板（formatChartTime）：小时 `MM-DD HH:00`、
 * 天 `MM-DD`、周 `MM-DD - MM-DD`。rows 由 BoardPanel 按所选粒度/范围备好
 * （空序列由面板直接渲染空态，不进本组件）；小时粒度下轴铺满所选窗口
 * （近 24/36/48 小时）的整点桶，缺口补零，不再只画有数据的桶。
 */
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { BoardModelHour } from '@/api/nasub'
import { formatAxisUsd, vendorOf } from './format'
import { axisLabel, hourSlots, type TimeGranularity } from './timeline'

const props = defineProps<{
  rows: BoardModelHour[]
  groupBy: 'model' | 'vendor'
  chartType: 'bar' | 'area'
  granularity: TimeGranularity
  windowHours: number
}>()

const el = ref<HTMLDivElement>()
let chart: {
  setOption(o: unknown, opts?: { notMerge?: boolean }): void
  resize(): void
  dispose(): void
} | null = null
let ro: ResizeObserver | null = null

onMounted(async() => {
  const echarts = await import('echarts/core')
  const { BarChart, LineChart } = await import('echarts/charts')
  const { GridComponent, TooltipComponent, LegendComponent } = await import('echarts/components')
  const { CanvasRenderer } = await import('echarts/renderers')
  echarts.use([BarChart, LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer])
  if (!el.value) return
  chart = echarts.init(el.value)
  chart.setOption(buildOption(props))
  ro = new ResizeObserver(() => chart?.resize())
  ro.observe(el.value)
})

watch(() => [props.rows, props.groupBy, props.chartType, props.granularity, props.windowHours], () => {
  chart?.setOption(buildOption(props), { notMerge: true })
})

onBeforeUnmount(() => {
  ro?.disconnect()
  chart?.dispose()
  chart = null
})

interface Slice { hour: number; name: string; usd: number }

/**
 * 图表皮肤：echarts 画在 canvas 上吃不到 CSS 变量，渲染时从设计令牌取
 * 计算值。每次 buildOption 都重新读取——数据轮询与粒度切换本来就会重建
 * 图表，明暗切换随之在下一帧生效，无需额外的观察器。
 */
function chartSkin() {
  const css = getComputedStyle(document.documentElement)
  const v = (name: string, fallback: string) => css.getPropertyValue(name).trim() || fallback
  return {
    palette: [1, 2, 3, 4, 5, 6, 7, 8].map(i => v(`--ga-chart-${i}`, '#1668dc')),
    hairline: v('--ga-border-light', '#e8edf3'),
    text: v('--ga-text-3', 'rgba(15, 30, 55, 0.45)'),
    textStrong: v('--ga-text-1', 'rgba(15, 30, 55, 0.88)'),
    surface: v('--ga-bg-elevated', '#ffffff')
  }
}

/** '#rrggbb' → 'rgba(r, g, b, a)'，供渐变的透明端使用。 */
function withAlpha(hex: string, alpha: number): string {
  const full = hex.length === 4
    ? hex.slice(1).split('').map(c => c + c).join('')
    : hex.slice(1)
  const n = Number.parseInt(full, 16)
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`
}

function buildOption({ rows, groupBy, chartType, granularity, windowHours }:
{
  rows: BoardModelHour[]; groupBy: 'model' | 'vendor'; chartType: 'bar' | 'area'; granularity: TimeGranularity; windowHours: number
}) {
  const nameOf = (m: string) => (groupBy === 'vendor' ? vendorOf(m) : m)
  const slices: Slice[] = rows.map(r => ({ hour: r.hour, name: nameOf(r.model), usd: r.quota_usd }))
  // 小时粒度铺满整点桶（连续时间轴，缺口为零值）；天/周仍只画有数据的桶。
  const buckets = granularity === 'hour' && slices.length
    ? hourSlots(windowHours)
    : [...new Set(slices.map(s => s.hour))].sort((a, b) => a - b)
  const byName = new Map<string, number>()
  for (const s of slices) byName.set(s.name, (byName.get(s.name) ?? 0) + s.usd)
  const names = [...byName.entries()].sort((a, b) => b[1] - a[1]).map(([n]) => n)
  const skin = chartSkin()
  const series = names.map((name, i) => {
    const color = skin.palette[i % skin.palette.length]
    return {
      name,
      type: chartType === 'bar' ? 'bar' : 'line',
      stack: 'total',
      barMaxWidth: 26,
      smooth: chartType === 'area' ? false : undefined,
      itemStyle: { color },
      areaStyle: chartType === 'area' ? {
        color: {
          type: 'linear',
          x: 0,
          y: 0,
          x2: 0,
          y2: 1,
          colorStops: [
            { offset: 0, color: withAlpha(color, 0.30) },
            { offset: 1, color: withAlpha(color, 0.02) }
          ]
        }
      } : undefined,
      emphasis: { focus: 'series' },
      data: buckets.map(h => slices.filter(s => s.hour === h && s.name === name)
        .reduce((sum, s) => sum + s.usd, 0))
    }
  })
  return {
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: chartType === 'bar' ? 'shadow' : 'line' },
      backgroundColor: withAlpha(skin.surface, 0.96),
      borderColor: skin.hairline,
      textStyle: { color: skin.textStrong },
      valueFormatter: (v: number) => formatAxisUsd(v)
    },
    // 轴与图例取令牌的发丝线/三档文字色:明暗两套皮肤都可读
    legend: {
      type: 'scroll', bottom: 0, icon: 'roundRect', itemHeight: 10, itemWidth: 14,
      textStyle: { color: skin.text }
    },
    grid: { left: 8, right: 16, top: 24, bottom: names.length > 8 ? 56 : 32, containLabel: true },
    xAxis: {
      type: 'category',
      data: buckets.map(h => axisLabel(h, granularity)),
      axisLine: { lineStyle: { color: skin.hairline }},
      axisTick: { show: false },
      axisLabel: { color: skin.text }
    },
    yAxis: {
      type: 'value',
      splitLine: { lineStyle: { color: skin.hairline }},
      axisLabel: { color: skin.text, formatter: (v: number) => formatAxisUsd(v) }
    },
    color: skin.palette,
    series
  }
}
</script>

<style lang="scss" scoped>
.board-chart {
  width: 100%;
  height: 360px;
}
</style>
