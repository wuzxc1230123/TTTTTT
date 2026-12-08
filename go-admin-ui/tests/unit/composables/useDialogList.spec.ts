import { describe, expect, it } from 'vitest'

import { useDialogList } from '@/composables/useDialogList'
import { deferred } from '../support/async'

/**
 * The state machine of a list nested in a dialog (rows / loading / total /
 * page + load). What is worth pinning is its attitude to order: turning a page
 * or changing a filter twice quickly leaves two loads in flight, and the one
 * asked for last is the one the dialog shows — whichever answers first. A
 * failed load empties the rows instead of leaving the previous page's.
 */

interface Row { id: number }

/** Every load stays in the test's hands and is released one by one. */
function harness() {
  const pending: ReturnType<typeof deferred<Row[] | { list?: Row[]; count?: number }>>[] = []
  const list = useDialogList<Row>(() => {
    const d = deferred<Row[] | { list?: Row[]; count?: number }>()
    pending.push(d)
    return d.promise
  })
  return { list, pending }
}

const page = (ids: number[]) => ({ list: ids.map(id => ({ id })), count: ids.length * 3 })

describe('useDialogList', () => {
  it('takes the page envelope and the bare array alike, and turns loading with it', async() => {
    const { list, pending } = harness()

    const loading = list.load()
    expect(list.loading.value).toBe(true)
    pending[0].resolve(page([1, 2]))
    await loading
    expect(list.rows.value).toEqual([{ id: 1 }, { id: 2 }])
    expect(list.total.value).toBe(6)
    expect(list.loading.value).toBe(false)

    const bare = list.load()
    pending[1].resolve([{ id: 9 }])
    await bare
    expect(list.rows.value).toEqual([{ id: 9 }])
    expect(list.total.value).toBe(1)
  })

  it('drops the page asked for first but answered last', async() => {
    const { list, pending } = harness()

    const older = list.load()
    list.pageIndex.value = 2
    const newer = list.load()
    expect(pending).toHaveLength(2)

    pending[1].resolve(page([3]))
    await newer
    expect(list.rows.value).toEqual([{ id: 3 }])
    expect(list.loading.value).toBe(false)

    pending[0].resolve(page([1]))
    await older
    expect(list.rows.value).toEqual([{ id: 3 }])
  })

  it('empties the rows on a failure, without passing the error on', async() => {
    const { list, pending } = harness()
    const first = list.load()
    pending[0].resolve(page([1]))
    await first

    const second = list.load()
    pending[1].reject(new Error('network'))
    await second
    expect(list.rows.value).toEqual([])
    expect(list.total.value).toBe(0)
    expect(list.loading.value).toBe(false)
  })

  it('reset voids the load in flight: its page does not refill the cleared rows', async() => {
    const { list, pending } = harness()
    const inFlight = list.load()
    list.pageIndex.value = 3
    list.total.value = 9

    list.reset()
    expect(list.pageIndex.value).toBe(1)
    expect(list.loading.value).toBe(false)

    pending[0].resolve(page([7]))
    await inFlight
    expect(list.rows.value).toEqual([])
    expect(list.total.value).toBe(0)
  })
})
