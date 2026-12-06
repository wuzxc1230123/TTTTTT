import { defineComponent, h, KeepAlive, nextTick, ref, type FunctionalComponent, type PropType } from 'vue'
import { mount } from '@vue/test-utils'
import { useVisiblePolling } from '@/composables/useVisiblePolling'

/**
 * A page poll that must stay quiet when nobody is watching: a hidden tab
 * skips its beats, a page parked in keep-alive stops polling altogether, and
 * both catch up on return -- with one interval, never a second stacked on
 * the first.
 */

const EVERY = 30_000

/** document.hidden is a read-only getter in jsdom; the tests set it directly. */
function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true })
}

/** What the browser fires when the tab is switched to or away from. */
const visibilityChange = () => document.dispatchEvent(new Event('visibilitychange'))

/** A page component polling on `tick`; `onReturn` is what it does when the user comes back to it. */
const Host = defineComponent({
  name: 'PollerHost',
  props: {
    tick: { type: Function as PropType<() => void>, required: true },
    onReturn: { type: Function as PropType<() => void>, default: undefined }
  },
  setup(props) {
    // No onReturn prop: undefined goes to the composable, whose catch-up on
    // return is then the poll itself.
    useVisiblePolling(EVERY, () => props.tick(), props.onReturn ? () => props.onReturn?.() : undefined)
    return () => h('div', 'page')
  }
})

/**
 * The page under a keep-alive boundary, the way the layout caches its views:
 * setting `shown` to false is the user navigating to another page.
 */
function mountCached(tick: () => void, onReturn?: () => void) {
  const shown = ref(true)
  const Root: FunctionalComponent = () =>
    h(KeepAlive, null, { default: () => (shown.value ? h(Host, { tick, onReturn }) : null) })
  return { shown, wrapper: mount(Root) }
}

describe('useVisiblePolling', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setHidden(false)
  })
  afterEach(() => {
    vi.useRealTimers()
    setHidden(false)
  })

  it('polls on the interval, and not before it', () => {
    const tick = vi.fn()
    const wrapper = mount(Host, { props: { tick }})
    expect(tick).not.toHaveBeenCalled() // the page loads its own first page

    vi.advanceTimersByTime(EVERY * 2)
    expect(tick).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('skips its beats while the page is hidden', () => {
    const tick = vi.fn()
    const wrapper = mount(Host, { props: { tick }})
    vi.advanceTimersByTime(EVERY)

    setHidden(true)
    vi.advanceTimersByTime(EVERY * 200) // a tab left open overnight
    expect(tick).toHaveBeenCalledTimes(1)

    wrapper.unmount()
  })

  it('catches up the moment the page is visible again, then keeps polling', () => {
    const tick = vi.fn()
    const wrapper = mount(Host, { props: { tick }})
    setHidden(true)
    vi.advanceTimersByTime(EVERY * 3)
    expect(tick).not.toHaveBeenCalled()

    setHidden(false)
    visibilityChange()
    expect(tick).toHaveBeenCalledTimes(1)

    vi.advanceTimersByTime(EVERY)
    expect(tick).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('asks nothing for a change that leaves the page hidden', () => {
    const tick = vi.fn()
    const wrapper = mount(Host, { props: { tick }})

    setHidden(true)
    visibilityChange()
    visibilityChange()
    expect(tick).not.toHaveBeenCalled()

    wrapper.unmount()
  })

  it('stops while its page is parked in keep-alive, and resumes with one interval', async() => {
    const tick = vi.fn()
    const { shown, wrapper } = mountCached(tick)
    vi.advanceTimersByTime(EVERY)
    expect(tick).toHaveBeenCalledTimes(1)

    // The user navigates to another page: this one is deactivated, not unmounted.
    shown.value = false
    await nextTick()
    vi.advanceTimersByTime(EVERY * 120) // an hour elsewhere in the app
    expect(tick).toHaveBeenCalledTimes(1)

    // Back: stale, so it fetches at once...
    shown.value = true
    await nextTick()
    expect(tick).toHaveBeenCalledTimes(2)

    // ...and then polls on one interval -- not the stacked pair a re-entered
    // onMounted would have left behind.
    vi.advanceTimersByTime(EVERY * 3)
    expect(tick).toHaveBeenCalledTimes(5)

    wrapper.unmount()
  })

  it('does not double the first page load under keep-alive', () => {
    // A direct child of keep-alive receives both mounted and activated on its
    // first mount: neither may fetch ahead of the interval.
    const tick = vi.fn()
    const { wrapper } = mountCached(tick)
    expect(tick).not.toHaveBeenCalled()

    vi.advanceTimersByTime(EVERY * 2)
    expect(tick).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('runs onReturn once when the user comes back to the page, and polls on after it', async() => {
    const tick = vi.fn()
    const onReturn = vi.fn()
    const { shown, wrapper } = mountCached(tick, onReturn)
    vi.advanceTimersByTime(EVERY)
    expect(tick).toHaveBeenCalledTimes(1)
    expect(onReturn).not.toHaveBeenCalled() // never ahead of the first interval

    shown.value = false
    await nextTick()
    shown.value = true
    await nextTick()
    expect(onReturn).toHaveBeenCalledTimes(1)
    expect(tick).toHaveBeenCalledTimes(1) // the return is onReturn's, not a poll

    vi.advanceTimersByTime(EVERY)
    expect(tick).toHaveBeenCalledTimes(2)
    expect(onReturn).toHaveBeenCalledTimes(1)

    wrapper.unmount()
  })

  it('keeps onReturn for the cached page: coming back from a hidden tab is a poll', async() => {
    const tick = vi.fn()
    const onReturn = vi.fn()
    const { shown, wrapper } = mountCached(tick, onReturn)

    // Back to the page while the tab is still hidden: nothing until it is seen.
    setHidden(true)
    shown.value = false
    await nextTick()
    shown.value = true
    await nextTick()
    expect(onReturn).not.toHaveBeenCalled()

    setHidden(false)
    visibilityChange()
    expect(tick).toHaveBeenCalledTimes(1)
    expect(onReturn).not.toHaveBeenCalled()

    wrapper.unmount()
  })

  it('leaves nothing behind on unmount', () => {
    const tick = vi.fn()
    const wrapper = mount(Host, { props: { tick }})

    wrapper.unmount()
    vi.advanceTimersByTime(EVERY * 2)
    visibilityChange()
    expect(tick).not.toHaveBeenCalled()
  })
})
