import { computed, ref } from 'vue'
import { describe, expect, it } from 'vitest'

import { useKeyCheck, type KeyValidator } from '@/composables/useKeyCheck'

/** Spreads the message key and its named values: a test asserts which sentence is said, with which line. */
const t = (key: string, named?: Record<string, unknown>) =>
  named ? `${key} ${JSON.stringify(named)}` : key

interface Mode {
  /** Batch upload: one key per line. */
  aggregated?: boolean
  /** Vertex service-account JSON: one whole object per line. */
  vertexJson?: boolean
  validator?: KeyValidator
  /** The batch cap; the default of 50 mirrors the server. */
  maxAggregated?: number
}

/** The check over a pasted text, under the given upload mode. */
function check(raw: string, mode: Mode = {}) {
  return useKeyCheck({
    raw: ref(raw),
    aggregated: computed(() => mode.aggregated ?? false),
    vertexJson: computed(() => mode.vertexJson ?? false),
    validator: computed(() => mode.validator),
    maxAggregated: mode.maxAggregated,
    t
  })
}

/** A valid three-part key per line, `n` of them. */
const keys = (n: number) => Array.from({ length: n }, (_, i) => `res|k${i + 1}|v`).join('\n')

/**
 * The in-place reading of the pasted keys: how many there are, whether the
 * form may go out, the per-line tally of the declared validator and the
 * message for the first bad line.
 */
describe('useKeyCheck', () => {
  it('counts a single upload as one key, whatever is pasted', () => {
    const single = check('res|k1|v\nres|k2|v')
    expect(single.count.value).toBe(1)
    expect(single.ok.value).toBe(true)

    const blank = check('  \n ')
    expect(blank.count.value).toBe(0)
    expect(blank.ok.value).toBe(false)
  })

  it('counts the non-empty lines of a batch and caps it at 50', () => {
    expect(check('res|k1|v\n\n  \nres|k2|v', { aggregated: true }).count.value).toBe(2)

    const fifty = check(keys(50), { aggregated: true })
    expect(fifty.count.value).toBe(50)
    expect(fifty.ok.value).toBe(true)

    const fiftyOne = check(keys(51), { aggregated: true })
    expect(fiftyOne.count.value).toBe(51)
    expect(fiftyOne.ok.value).toBe(false)
  })

  it('takes the cap the caller gives', () => {
    const three = check(keys(3), { aggregated: true, maxAggregated: 2 })
    expect(three.ok.value).toBe(false)

    // A single upload is not a batch: the cap does not apply to it.
    expect(check(keys(3), { maxAggregated: 2 }).count.value).toBe(1)
  })

  it('counts only whole JSON objects for a Vertex service account', () => {
    const vertex = check('{"a":1}\n{"b":\n  \n{"c":3}', { aggregated: true, vertexJson: true })
    expect(vertex.count.value).toBe(2)
    expect(vertex.ok.value).toBe(true)
    expect(vertex.stats.value).toBeNull()
  })

  it('names the first line that is out of shape for a three-part key', () => {
    const azure = check('res|k1|v\nres-only\nres|k3|v', { aggregated: true, validator: 'azure' })
    expect(azure.stats.value).toEqual({ ok: 2, bad: 1, total: 3, firstBad: 2 })
    expect(azure.hasFormat.value).toBe(true)
    expect(azure.errorText.value).toBe('nasub.upload.azureBadLine {"n":2}')
    expect(azure.ok.value).toBe(false)

    // All lines well formed: nothing to say, the form may go out.
    const clean = check(keys(2), { aggregated: true, validator: 'azure' })
    expect(clean.errorText.value).toBe('')
    expect(clean.ok.value).toBe(true)

    // A single upload is read through the same validator.
    expect(check('res-only', { validator: 'azure' }).ok.value).toBe(false)
  })

  it('tells a Claude proxy line that lacks its address from one off the whitelist', () => {
    const shape = check('sk-a', { validator: 'awsClaudeProxy' })
    expect(shape.errorText.value).toBe('nasub.upload.awsBadLineShape {"n":1}')
    expect(shape.stats.value).toMatchObject({ bad: 1, firstBad: 1, firstBadKind: 'shape' })

    const off = check('sk-a,https://evil.example', { validator: 'awsClaudeProxy' })
    expect(off.errorText.value).toBe('nasub.upload.awsBadLineWhitelist {"n":1}')
    expect(off.ok.value).toBe(false)

    const good = check('sk-a https://bedrock-mantle.us-east-1.api.aws', { validator: 'awsClaudeProxy' })
    expect(good.stats.value).toMatchObject({ ok: 1, bad: 0 })
    expect(good.errorText.value).toBe('')
    expect(good.ok.value).toBe(true)
  })

  it('only counts lines for a type that declares no format', () => {
    const openai = check('sk-aaa\nnot-a-key', { aggregated: true, validator: 'openai' })
    expect(openai.stats.value).toEqual({ ok: 2, bad: 0, total: 2, firstBad: 0 })
    expect(openai.hasFormat.value).toBe(false)
    expect(openai.errorText.value).toBe('')
    expect(openai.ok.value).toBe(true)
  })

  it('validates nothing when the type declares no validator', () => {
    const none = check('anything at all', { validator: undefined })
    expect(none.count.value).toBe(1)
    expect(none.stats.value).toBeNull()
    expect(none.hasFormat.value).toBe(true)
    expect(none.ok.value).toBe(true)
  })

  it('reads nothing into a blank text, even with a validator declared', () => {
    const blank = check('  ', { validator: 'azure' })
    expect(blank.stats.value).toBeNull()
    expect(blank.errorText.value).toBe('')
    expect(blank.ok.value).toBe(false)
  })

  it('follows the text as it is typed', async() => {
    const raw = ref('')
    const { count, ok, errorText } = useKeyCheck({
      raw,
      aggregated: computed(() => true),
      vertexJson: computed(() => false),
      validator: computed(() => 'azure' as const),
      t
    })
    expect(ok.value).toBe(false)

    raw.value = 'res|k1|v\nres|k2|v'
    await Promise.resolve()
    expect(count.value).toBe(2)
    expect(ok.value).toBe(true)

    raw.value = 'res|k1|v\nbroken'
    await Promise.resolve()
    expect(ok.value).toBe(false)
    expect(errorText.value).toBe('nasub.upload.azureBadLine {"n":2}')
  })
})
