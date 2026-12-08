import { onBeforeUnmount, onDeactivated } from 'vue'

/**
 * 任务型轮询——useVisiblePolling 的条件版：普通页面轮询「永动」，而进度
 * 类轮询（如台账 resync job）只在任务 running 期间跑。调用方用 sync(active)
 * 跟着任务状态启停，composable 负责其余一切：
 *
 * - 后台标签页跳拍（document.hidden 时不发请求），回到可见页且任务仍在
 *   跑时立即补一拍——离开期间的状态变化不等人。
 * - 组件卸载/keep-alive 失活即停，定时器与监听器撤干净，不再泄漏。
 *
 * fetch 自行兜错（拦截器已报错的那种静默续拍由它决定）。
 */
export function useJobPolling(fetch: () => Promise<void> | void, everyMs = 5000) {
  let timer: ReturnType<typeof setInterval> | null = null
  let active = false

  const beat = () => {
    if (!document.hidden) void fetch()
  }
  const onVisibility = () => {
    if (!document.hidden && active) beat()
  }
  const start = () => {
    active = true
    if (timer !== null) return
    timer = setInterval(beat, everyMs)
    document.addEventListener('visibilitychange', onVisibility)
  }
  const stop = () => {
    active = false
    if (timer !== null) clearInterval(timer)
    timer = null
    document.removeEventListener('visibilitychange', onVisibility)
  }

  onDeactivated(stop)
  onBeforeUnmount(stop)

  return { start, stop, sync: (run: boolean) => (run ? start() : stop()) }
}
