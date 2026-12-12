<template>
  <canvas ref="canvasRef" class="particle-field" aria-hidden="true" />
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'

/**
 * 科技感粒子场：登录页的动态背板。
 *
 * 画布铺满宿主（absolute inset 0），粒子按面积密度播种、缓慢漂移、近距
 * 连线成网；指针作为临时节点加入网络，以更亮的连线呼应——「页面在回应
 * 你」才是科技感的来源，粒子本身只是介质。
 *
 * variant 决定整体亮度档位：'light'（浅底，连线压到 0.18 作底噪）与
 * 'dark'（深色面板，连线与粒子整体提亮，网络读得清但不喧宾）。
 *
 * 色彩从设计令牌读取（--ga-accent / --ga-brand），与主题色同源换肤；
 * prefers-reduced-motion 只画一帧静网不跑循环；页面隐藏即停摆。粒子数
 * 与连线距离随画布面积缩放，4K 不会稀成星空，手机不会挤成噪点。
 */

const props = withDefaults(
  defineProps<{
    /** 宿主底色档位：浅底用默认档，深色面板传 'dark' 提亮 */
    variant?: 'light' | 'dark'
  }>(),
  { variant: 'light' }
)

/** 粒子间连线距离（px） */
const LINK_DIST = 120
/** 指针节点连线距离（px）——比粒子间距大一圈，悬停才有「聚拢」感 */
const POINTER_DIST = 170

const canvasRef = ref<HTMLCanvasElement | null>(null)

interface Dot {
  x: number
  y: number
  /** 漂移速度，px/s */
  vx: number
  vy: number
  r: number
  /** 基础透明度 */
  a: number
  /** 少数带辉光的大点，网络的「枢纽」 */
  hub: boolean
  rgb: number[]
}

let ctx: CanvasRenderingContext2D | null = null
let dots: Dot[] = []
let width = 0
let height = 0
let rafId = 0
let running = false
let last = 0
let pointer: { x: number, y: number } | null = null
let observer: ResizeObserver | null = null

// 令牌读不到时的兜底即两个令牌的当前值，只作退化不做第二套配色
let accent: number[] = [0, 169, 179]
let brand: number[] = [62, 164, 236]

const reduced =
  typeof matchMedia === 'function' &&
  matchMedia('(prefers-reduced-motion: reduce)').matches

const parseHex = (value: string, fallback: number[]): number[] => {
  const hex = value.trim().replace('#', '')
  if (!/^[0-9a-f]{6}$/i.test(hex)) return fallback
  return [
    parseInt(hex.slice(0, 2), 16),
    parseInt(hex.slice(2, 4), 16),
    parseInt(hex.slice(4, 6), 16)
  ]
}

const readTokens = (): void => {
  const css = getComputedStyle(document.documentElement)
  accent = parseHex(css.getPropertyValue('--ga-accent'), accent)
  brand = parseHex(css.getPropertyValue('--ga-brand'), brand)
}

const seed = (): void => {
  const target = Math.min(120, Math.max(36, Math.round((width * height) / 16_000)))
  dots = Array.from({ length: target }, () => {
    const hub = Math.random() < 0.12
    return {
      x: Math.random() * width,
      y: Math.random() * height,
      vx: (Math.random() - 0.5) * 24,
      vy: (Math.random() - 0.5) * 24,
      r: hub ? 1.6 + Math.random() * 1.1 : 0.7 + Math.random() * 0.9,
      a: hub ? 0.75 + Math.random() * 0.2 : 0.32 + Math.random() * 0.4,
      hub,
      rgb: Math.random() < 0.62 ? [...accent] : [...brand]
    }
  })
}

const draw = (): void => {
  if (!ctx) return
  ctx.clearRect(0, 0, width, height)
  ctx.lineWidth = 1

  // 亮度档位：深色宿主上网络整体提亮一档，浅底维持「底噪」级别
  const dark = props.variant === 'dark'
  const linkMax = dark ? 0.30 : 0.18
  const pointerMax = dark ? 0.45 : 0.35
  const dotGain = dark ? 1.5 : 1

  // 粒子间连线：距离越近越实，封顶 linkMax——浅底上是底噪，深底上是织网
  for (let i = 0; i < dots.length; i++) {
    for (let j = i + 1; j < dots.length; j++) {
      const dx = dots[i].x - dots[j].x
      const dy = dots[i].y - dots[j].y
      const d2 = dx * dx + dy * dy
      if (d2 >= LINK_DIST * LINK_DIST) continue
      const alpha = (1 - Math.sqrt(d2) / LINK_DIST) * linkMax
      ctx.strokeStyle = `rgba(${accent[0]},${accent[1]},${accent[2]},${alpha})`
      ctx.beginPath()
      ctx.moveTo(dots[i].x, dots[i].y)
      ctx.lineTo(dots[j].x, dots[j].y)
      ctx.stroke()
    }
  }

  // 指针节点：与近邻连线并画一枚焦点光点，悬停的「回应」层
  if (pointer) {
    for (const dot of dots) {
      const dx = pointer.x - dot.x
      const dy = pointer.y - dot.y
      const d2 = dx * dx + dy * dy
      if (d2 >= POINTER_DIST * POINTER_DIST) continue
      const alpha = (1 - Math.sqrt(d2) / POINTER_DIST) * pointerMax
      ctx.strokeStyle = `rgba(${brand[0]},${brand[1]},${brand[2]},${alpha})`
      ctx.beginPath()
      ctx.moveTo(pointer.x, pointer.y)
      ctx.lineTo(dot.x, dot.y)
      ctx.stroke()
    }
    ctx.fillStyle = `rgba(${brand[0]},${brand[1]},${brand[2]},0.9)`
    ctx.shadowBlur = 14
    ctx.shadowColor = `rgba(${brand[0]},${brand[1]},${brand[2]},0.9)`
    ctx.beginPath()
    ctx.arc(pointer.x, pointer.y, 2.4, 0, Math.PI * 2)
    ctx.fill()
    ctx.shadowBlur = 0
  }

  // 粒子本体：普通点平铺，枢纽点带辉光
  for (const dot of dots) {
    if (dot.hub) {
      ctx.shadowBlur = dark ? 14 : 10
      ctx.shadowColor = `rgba(${dot.rgb[0]},${dot.rgb[1]},${dot.rgb[2]},0.8)`
    }
    ctx.fillStyle = `rgba(${dot.rgb[0]},${dot.rgb[1]},${dot.rgb[2]},${Math.min(1, dot.a * dotGain)})`
    ctx.beginPath()
    ctx.arc(dot.x, dot.y, dot.r, 0, Math.PI * 2)
    ctx.fill()
    if (dot.hub) {
      ctx.shadowBlur = 0
    }
  }
}

const step = (dt: number): void => {
  const s = dt / 1000
  for (const dot of dots) {
    dot.x += dot.vx * s
    dot.y += dot.vy * s
    // 环面回绕：出一侧进另一侧，不反弹、不停顿，网络永远均匀
    if (dot.x < -20) dot.x = width + 20
    else if (dot.x > width + 20) dot.x = -20
    if (dot.y < -20) dot.y = height + 20
    else if (dot.y > height + 20) dot.y = -20
  }
}

const frame = (t: number): void => {
  if (!running) return
  const dt = Math.min(64, t - last || 16)
  last = t
  step(dt)
  draw()
  rafId = requestAnimationFrame(frame)
}

const start = (): void => {
  if (running || reduced || !ctx) return
  running = true
  last = performance.now()
  rafId = requestAnimationFrame(frame)
}

const stop = (): void => {
  running = false
  cancelAnimationFrame(rafId)
}

const resize = (): void => {
  const canvas = canvasRef.value
  if (!canvas || !ctx) return
  const rect = canvas.getBoundingClientRect()
  width = rect.width
  height = rect.height
  const dpr = Math.min(2, window.devicePixelRatio || 1)
  canvas.width = Math.round(width * dpr)
  canvas.height = Math.round(height * dpr)
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  readTokens()
  seed()
  draw()
}

const onVisibility = (): void => {
  if (document.hidden) stop()
  else start()
}

const onPointerMove = (e: MouseEvent): void => {
  if (!running) return
  const canvas = canvasRef.value
  if (!canvas) return
  const rect = canvas.getBoundingClientRect()
  pointer = { x: e.clientX - rect.left, y: e.clientY - rect.top }
}

const onPointerLeave = (): void => {
  pointer = null
}

onMounted(() => {
  const canvas = canvasRef.value
  if (!canvas) return
  ctx = canvas.getContext('2d')
  if (!ctx) return

  resize()
  observer = new ResizeObserver(resize)
  if (canvas.parentElement) observer.observe(canvas.parentElement)
  document.addEventListener('visibilitychange', onVisibility)

  const host = canvas.parentElement
  if (host) {
    host.addEventListener('mousemove', onPointerMove)
    host.addEventListener('mouseleave', onPointerLeave)
  }

  start()
  if (reduced) draw()
})

onBeforeUnmount(() => {
  stop()
  observer?.disconnect()
  document.removeEventListener('visibilitychange', onVisibility)
  const host = canvasRef.value?.parentElement
  if (host) {
    host.removeEventListener('mousemove', onPointerMove)
    host.removeEventListener('mouseleave', onPointerLeave)
  }
})
</script>

<style scoped>
/* 铺满宿主的透明画布；事件穿透，指针监听挂在宿主上 */
.particle-field {
  position: absolute;
  inset: 0;
  display: block;
  width: 100%;
  height: 100%;
  pointer-events: none;
}
</style>
