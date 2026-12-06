import { onActivated, onBeforeUnmount, onDeactivated, onMounted } from 'vue'

/**
 * A poll that runs only while someone can see it.
 *
 * The interval skips its beat while `document.hidden` -- a background tab, a
 * minimized window -- and catches up the moment the page is visible again. A
 * tab left open overnight stops asking, and coming back to it shows fresh
 * data at once.
 *
 * It is keep-alive aware as well. A cached page the user navigated away from
 * is deactivated, not unmounted, and an interval started in its onMounted
 * outlives the visit: the poll keeps firing for a page nobody is looking at,
 * for as long as the tab lives. So the poll stops on deactivate, and on
 * activate it starts one interval and fetches at once (the page went stale
 * while it was cached).
 *
 * First mount goes through onMounted: a component nested under a lazy route
 * wrapper gets no activated hook the first time, only after it has been
 * deactivated once. Mounted and activated are complementary, and the guard on
 * a running interval covers the case where both fire. The first page load is
 * the caller's own -- nothing is fetched ahead of the first interval.
 *
 * `onReturn` replaces that one fetch when the user comes back to the cached
 * page: a page whose fresh load shows a loading state, or refetches whole,
 * wants that here and the light poll on the interval.
 */
export function useVisiblePolling(everyMs: number, fetch: () => void, onReturn?: () => void): void {
  let timer: ReturnType<typeof setInterval> | null = null
  let started = false

  const beat = () => {
    // A hidden page skips its beat; the change back to visible is the one
    // that catches up.
    if (!document.hidden) fetch()
  }
  const returned = () => {
    if (document.hidden) return
    if (onReturn) onReturn()
    else fetch()
  }
  const start = () => {
    if (timer !== null) return
    timer = setInterval(beat, everyMs)
    document.addEventListener('visibilitychange', beat)
    // Back in a cached page: fetch once for the time away, then poll on.
    if (started) returned()
    started = true
  }
  const stop = () => {
    if (timer !== null) clearInterval(timer)
    timer = null
    document.removeEventListener('visibilitychange', beat)
  }

  onMounted(start)
  onActivated(start)
  onDeactivated(stop)
  onBeforeUnmount(stop)
}
