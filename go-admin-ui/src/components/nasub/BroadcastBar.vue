<template>
  <!-- 播报条：导航栏正下方、标签栏正上方（layout/index.vue），对全部登录
       用户展示。无播报时整条不渲染——AppMain 的顶部留白按同一 store 的
       事实计算，两边不会互相错位。 -->
  <div v-if="store.items.length" class="broadcast-bar">
    <span class="label">{{ $t('nasub.broadcastBar.label') }}</span>

    <!-- 跑马灯：内容从容器右缘入场，向左匀速慢滑，滑出左缘（animationend）
         即切下一条。padding-left:100% 把入场起点顶到容器右缘之外（相对宽
         度，窄窗口同样成立）；key 换条目 = 动画自动重放。悬停暂停（慢读者
         不再被 50px/s 拖走），点击弹全文——长正文此前只有滑过的一次机会。 -->
    <el-popover trigger="click" width="440" placement="bottom-start">
      <template #reference>
        <div class="body" :title="$t('nasub.broadcastBar.clickHint')" @mouseenter="paused = true" @mouseleave="paused = false">
          <span
            :key="current?.id ?? index"
            ref="runner"
            class="runner"
            :class="{ paused }"
            :style="{ animationDuration: duration + 's' }"
            @animationend="next()"
          >
            <span class="title">{{ current?.title }}</span>
            <span v-if="current?.content" class="content">{{ current.content }}</span>
          </span>
        </div>
      </template>
      <div class="popover-copy">
        <div class="pop-title">{{ current?.title }}</div>
        <div class="pop-content">{{ current?.content }}</div>
      </div>
    </el-popover>

    <div class="ops">
      <span class="counter">{{ index + 1 }} / {{ store.items.length }}</span>
      <el-button v-if="store.items.length > 1" size="small" class="next" @click="next()">
        {{ $t('nasub.broadcastBar.next') }}
      </el-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'

import { useBroadcastStore } from '@/stores/broadcast'
import { useVisiblePolling } from '@/composables/useVisiblePolling'

/**
 * 播报条（导航栏下方）：内容向左缓慢滑过，滑完自动切下一条（倒序，最新
 * 在前），也可「下一条」手动跳。滑动时长按内容实际宽度校准（匀速 px/s），
 * 单条播完从头再滑。条目来自 broadcast store（AppMain 也按它算留白）；
 * 首次挂载拉一次，之后每 5 分钟同步一次最新集合——页面隐藏时跳拍，回来
 * 先补一拍。
 */
defineOptions({ name: 'NaSubBroadcastBar' })

/** 滚动速度（px/s）：缓慢匀速，读得清。 */
const SPEED_PX_S = 50
/** 时长下限：内容再短也至少滑 8 秒，避免一闪而过。 */
const MIN_DURATION_S = 8
/** 最新集合的同步节奏：5 分钟一次。 */
const REFRESH_MS = 300_000

const store = useBroadcastStore()
const index = ref(0)
const current = computed(() => store.items[index.value])
const runner = ref<HTMLElement | null>(null)
// 挂载后按实际宽度校准；先给个默认值让首条能滑起来。
const duration = ref(12)
// 悬停暂停：animation-play-state 冻结进行中的滑动，移开即续。
const paused = ref(false)

/** 按内容实际宽度（含右缘入场的 padding）重算时长：匀速滚动。 */
function measure() {
  void nextTick(() => {
    const el = runner.value
    if (el && el.scrollWidth > 0) {
      duration.value = Math.max(MIN_DURATION_S, Math.round(el.scrollWidth / SPEED_PX_S))
    }
  })
}

/** 切下一条（循环）；key 换条目，动画自动从头重放。 */
function next() {
  if (store.items.length <= 1) {
    // 单条：滑完从头再滑——key 不变动画已结束，手动重置重放。
    const el = runner.value
    if (!el) return
    el.style.animation = 'none'
    // 强制 reflow，动画才真正重启
    void el.offsetWidth
    el.style.animation = ''
    measure()
    return
  }
  index.value = (index.value + 1) % store.items.length
}

// 条目数变化（停用/删除/新增）时下标取模归位；时长不在此处动——当前条目
// 若未换，不打断进行中的滑动。
watch(() => store.items.length, n => {
  if (n > 0) index.value = index.value % n
})

// 换条（含手动「下一条」）后按新内容宽度校准时长。
watch(() => current.value?.id, () => measure())

onMounted(() => {
  void store.ensure()
  measure()
})

useVisiblePolling(REFRESH_MS, () => { void store.fetchActive() })
</script>

<style lang="scss" scoped>
/* 参考稿的读法：一条白底横幅，红色是「这是要紧事」的信号——标签、标题、
   正文同一红，粗细分层。高度 40px，AppMain 的顶部留白有一份同样的 40。 */
.broadcast-bar {
  display: flex;
  align-items: center;
  gap: 12px;
  height: 40px;
  padding: 0 16px;
  background: var(--el-bg-color);
  border-bottom: 1px solid var(--el-border-color-light);
  overflow: hidden;
}

.label {
  flex-shrink: 0;
  padding: 2px 10px;
  border: 1px solid var(--el-color-danger-light-5);
  border-radius: 4px;
  background: var(--el-color-danger-light-9);
  color: var(--el-color-danger);
  font-size: 13px;
  font-weight: 600;
  line-height: 20px;
}

.body {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  overflow: hidden;
  cursor: pointer;
}

.runner {
  display: inline-flex;
  align-items: center;
  gap: 12px;
  white-space: nowrap;
  /* 入场起点在容器右缘之外：padding 取容器宽（100% 相对包含块）。 */
  padding-left: 100%;
  color: var(--el-color-danger);
  font-size: 14px;
  animation-name: broadcast-slide-left;
  animation-timing-function: linear;
  animation-iteration-count: 1;
  will-change: transform;

  &.paused {
    animation-play-state: paused;
  }

  .title {
    font-weight: 700;
  }
}

.popover-copy {
  .pop-title {
    font-weight: 700;
    margin-bottom: 8px;
    color: var(--el-color-danger);
  }

  .pop-content {
    white-space: pre-wrap;
    word-break: break-word;
    line-height: 1.6;
  }
}

.ops {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 10px;
  margin-left: auto;

  .counter {
    color: var(--el-text-color-secondary);
    font-size: 12px;
    font-variant-numeric: tabular-nums;
  }
}

/* 一条内容滑出左缘（animationend）即切下一条，无淡入淡出——滑动本身就是
   过渡。 */
@keyframes broadcast-slide-left {
  from { transform: translateX(0); }
  to   { transform: translateX(-100%); }
}
</style>
