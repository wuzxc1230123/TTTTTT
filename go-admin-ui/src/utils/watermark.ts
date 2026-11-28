/**
 * Full-page tiled watermark bound to the signed-in account.
 *
 * Mirrors the reference portal at token.lk999.ai: once signed in, a diagonal
 * repeat of the account name covers every page, so a screenshot always carries
 * the identity of who took it. The tile is drawn once on a canvas and applied
 * as a repeating background on a fixed, click-through overlay, which keeps the
 * cost at one paint regardless of page size.
 *
 * The overlay is deliberately hostile to removal: a MutationObserver re-attaches
 * it when it is deleted from the DOM and restores the style when it is edited.
 * This is deterrence, not security -- devtools can always disconnect an
 * observer -- but it stops the casual "delete that div" before a screenshot.
 *
 * App.vue calls `applyWatermark(name)` when both token and profile name are
 * present and `removeWatermark()` otherwise; logout clears both, so the
 * watermark follows the session without knowing anything about routing.
 *
 * The dark-mode observer below is registered the same way as theme-color.ts:
 * at import time, because the overlay outlives whichever component happened to
 * request it and a scheme change must repaint it.
 */

const WATERMARK_ID = 'app-watermark-overlay'

/** Canvas text is drawn at device resolution; the tile is displayed at CSS size. */
const FONT_SIZE = 14
const FONT_FAMILY = 'sans-serif'
const LINE_HEIGHT = 20
/** Blank space around the text inside one tile; also keeps rotated corners inside. */
const TILE_GAP = 100
/** Arco's watermark default, and the angle every screenshot reviewer expects. */
const ROTATION = (-22 * Math.PI) / 180
/** Above Element Plus popups, which start near 2000 and climb from there. */
const Z_INDEX = 2147483
const LIGHT_FILL = 'rgba(0, 0, 0, 0.08)'
const DARK_FILL = 'rgba(255, 255, 255, 0.1)'

let expectedStyle = ''
let lines: string[] = []
let overlayObserver: MutationObserver | null = null
let bodyObserver: MutationObserver | null = null
let schemeObserver: MutationObserver | null = null

const buildTile = (): string | null => {
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d')
  // jsdom and pre-canvas browsers get no watermark rather than a crash.
  if (!ctx) return null

  const font = `${FONT_SIZE}px ${FONT_FAMILY}`
  ctx.font = font
  const textWidth = Math.max(...lines.map(line => ctx.measureText(line).width))

  const tileWidth = Math.ceil(textWidth + TILE_GAP)
  const tileHeight = LINE_HEIGHT * lines.length + TILE_GAP
  const dpr = window.devicePixelRatio || 1

  canvas.width = tileWidth * dpr
  canvas.height = tileHeight * dpr

  // Setting canvas.width resets the context state, so font comes after sizing.
  ctx.scale(dpr, dpr)
  ctx.font = font
  ctx.fillStyle = document.documentElement.classList.contains('dark')
    ? DARK_FILL
    : LIGHT_FILL
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.translate(tileWidth / 2, tileHeight / 2)
  ctx.rotate(ROTATION)

  const firstTop = -((lines.length - 1) * LINE_HEIGHT) / 2
  lines.forEach((line, i) => {
    ctx.fillText(line, 0, firstTop + i * LINE_HEIGHT)
  })

  return canvas.toDataURL('image/png')
}

const paint = (): void => {
  if (!lines.length) return

  let el = document.getElementById(WATERMARK_ID) as HTMLDivElement | null
  if (!el) {
    el = document.createElement('div')
    el.id = WATERMARK_ID
    el.setAttribute('aria-hidden', 'true')
    document.body.appendChild(el)
  }

  const tile = buildTile()
  if (!tile) return

  el.style.cssText = [
    'position: fixed',
    'top: 0',
    'left: 0',
    'width: 100%',
    'height: 100%',
    'pointer-events: none',
    `z-index: ${Z_INDEX}`,
    'background-repeat: repeat',
    `background-image: url(${tile})`
  ].join('; ')

  // Remember the serialized form rather than what we built: if the browser
  // normalizes the string, comparing against our own copy would re-paint on
  // every mutation forever.
  expectedStyle = el.getAttribute('style') || ''

  // Tamper watch: direct children only -- body's childList stays quiet while
  // the app renders inside #app, and fires exactly when the overlay is removed.
  // The attribute watch restores edits to the style itself. Re-painting fires
  // both observers again, but the comparisons below then find nothing to fix,
  // so the loop converges.
  if (!bodyObserver) {
    bodyObserver = new MutationObserver(() => {
      if (!document.getElementById(WATERMARK_ID)) paint()
    })
    bodyObserver.observe(document.body, { childList: true })
  }
  if (!overlayObserver && el) {
    overlayObserver = new MutationObserver(() => {
      const current = document.getElementById(WATERMARK_ID)
      if (current && current.getAttribute('style') !== expectedStyle) paint()
    })
    overlayObserver.observe(el, { attributes: true, attributeFilter: ['style'] })
  }
}

/**
 * Repaints on a light/dark switch so the fill stays visible in both schemes.
 *
 * The `dark` class is toggled on <html> by src/utils/color-scheme.ts; watching
 * it here (instead of the settings store) keeps the overlay correct even when
 * the class changes from somewhere else.
 */
if (typeof MutationObserver === 'function') {
  schemeObserver = new MutationObserver(() => paint())
  schemeObserver.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['class']
  })
}

/**
 * Shows the watermark. `content` is one line per element -- an account name
 * today, a name plus a timestamp tomorrow.
 *
 * Empty content removes the watermark: a half-configured overlay is worse than
 * none, and it gives callers a single entry point to reason about.
 */
export const applyWatermark = (content: string | string[]): void => {
  const next = (Array.isArray(content) ? content : [content])
    .map(line => line.trim())
    .filter(Boolean)

  if (!next.length) {
    removeWatermark()
    return
  }

  // Same content short-circuit: without it, every App.vue re-render on an
  // unrelated store field would redraw the tile for nothing.
  if (next.join('\n') === lines.join('\n')) return

  lines = next
  paint()
}

/** Tears the watermark down and stops watching for tampering. */
export const removeWatermark = (): void => {
  lines = []
  expectedStyle = ''
  overlayObserver?.disconnect()
  overlayObserver = null
  bodyObserver?.disconnect()
  bodyObserver = null
  document.getElementById(WATERMARK_ID)?.remove()
}
