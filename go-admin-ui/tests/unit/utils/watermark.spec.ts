import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { applyWatermark, removeWatermark } from '@/utils/watermark'

/**
 * The session watermark: one tile, one overlay, tamper watch.
 *
 * jsdom has no 2d canvas, so every test stubs `getContext` -- the utility must
 * treat a null context as "no watermark today" without crashing, which is
 * itself one of the behaviours under test.
 */

const OVERLAY_ID = 'app-watermark-overlay'

/** Minimal 2D context: the utility only measures and draws. */
const stubCanvas = (): void => {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    measureText: () => ({ width: 60 }),
    fillText: vi.fn(),
    scale: vi.fn(),
    translate: vi.fn(),
    rotate: vi.fn()
  } as unknown as CanvasRenderingContext2D)
  vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue('data:image/png;base64,AA')
}

/** MutationObserver callbacks run on microtasks; one macrotask is enough. */
const flush = () => new Promise(resolve => setTimeout(resolve, 0))

const overlay = () => document.getElementById(OVERLAY_ID) as HTMLDivElement | null

describe('applyWatermark', () => {
  beforeEach(() => {
    document.body.innerHTML = ''
    document.documentElement.className = ''
    stubCanvas()
  })

  afterEach(() => {
    removeWatermark()
    vi.restoreAllMocks()
  })

  it('creates a fixed, click-through overlay above Element Plus popups', () => {
    applyWatermark('alice')

    const el = overlay()
    expect(el).not.toBeNull()
    expect(el!.style.position).toBe('fixed')
    expect(el!.style.pointerEvents).toBe('none')
    expect(Number(el!.style.zIndex)).toBeGreaterThan(2000)
    expect(el!.getAttribute('aria-hidden')).toBe('true')
    expect(el!.style.backgroundImage).toContain('data:image/png')
  })

  it('drops empty or blank content instead of drawing an empty tile', () => {
    applyWatermark('   ')
    expect(overlay()).toBeNull()

    applyWatermark([])
    expect(overlay()).toBeNull()
  })

  it('treats an unavailable canvas as no watermark, not a crash', () => {
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)

    expect(() => applyWatermark('alice')).not.toThrow()
    // The overlay div exists but carries no image, so nothing is visible.
    expect(overlay()?.style.backgroundImage).toBe('')
  })

  it('does not redraw when the same content is applied again', () => {
    applyWatermark('alice')
    const first = overlay()!.style.backgroundImage

    applyWatermark('alice')
    expect(overlay()!.style.backgroundImage).toBe(first)
  })

  it('re-attaches the overlay after it is deleted from the DOM', async() => {
    applyWatermark('alice')
    overlay()!.remove()

    await flush()
    expect(overlay()).not.toBeNull()
    expect(overlay()!.style.backgroundImage).toContain('data:image/png')
  })

  it('restores the style after the overlay is edited', async() => {
    applyWatermark('alice')
    overlay()!.style.display = 'none'

    await flush()
    expect(overlay()!.style.display).not.toBe('none')
    expect(overlay()!.style.pointerEvents).toBe('none')
  })

  it('stops recreating the overlay once removed', async() => {
    applyWatermark('alice')
    removeWatermark()
    expect(overlay()).toBeNull()

    // The scheme watcher outlives removal by design; it must stay a no-op
    // while there is no content, not resurrect a cleared watermark.
    document.documentElement.classList.add('dark')
    await flush()
    expect(overlay()).toBeNull()
  })

  it('repaints with the dark fill when the dark class lands on <html>', async() => {
    const contexts: { fillStyle: string }[] = []
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(() => {
      const ctx = {
        fillStyle: '',
        measureText: () => ({ width: 60 }),
        fillText: vi.fn(),
        scale: vi.fn(),
        translate: vi.fn(),
        rotate: vi.fn()
      }
      contexts.push(ctx)
      return ctx as unknown as CanvasRenderingContext2D
    })

    applyWatermark('alice')
    expect(contexts.at(-1)!.fillStyle).toBe('rgba(0, 0, 0, 0.08)')

    document.documentElement.classList.add('dark')
    await flush()

    expect(contexts.length).toBeGreaterThan(1)
    expect(contexts.at(-1)!.fillStyle).toBe('rgba(255, 255, 255, 0.1)')
    expect(overlay()!.style.backgroundImage).toContain('data:image/png')
  })

  it('draws each array element as its own line', () => {
    const fillText = vi.fn()
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
      measureText: () => ({ width: 60 }),
      fillText,
      scale: vi.fn(),
      translate: vi.fn(),
      rotate: vi.fn()
    } as unknown as CanvasRenderingContext2D)

    applyWatermark(['alice', '2026-11-28 12:00'])
    expect(fillText).toHaveBeenCalledTimes(2)
  })
})
