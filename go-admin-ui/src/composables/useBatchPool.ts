/**
 * 有界并发的批量调用池——批量测试/批量启停这类「逐条调接口、汇总成败」
 * 的唯一实现。此前两套并发语义各自为政：游标型并发池（ChannelsPanel 的
 * runPool）与波浪型切片（ChannelTestDialog 的 runBatch），错误口径也不一致；
 * 这里统一收口，调用方只选择派发节奏。
 */

export interface BatchPoolOptions {
  /** 同时在途的上限（默认 5）。 */
  concurrency?: number

  /**
   * 派发节奏：
   * - `'cursor'`（默认）：恒定 N 路在途，一条落地立刻补位——整批最快。
   * - `'wave'`：每波 N 条整体落地后再起下一波，波间可歇 beatMs——模拟
   *   new-api 批量测试的既有节奏，给站点留喘息。
   */
  mode?: 'cursor' | 'wave'

  /** wave 模式相邻两波之间的间隔 ms（默认 0 = 不歇）。 */
  beatMs?: number

  /** 每次派发前检查：返回 true 即停止派发后续项（已在途的照常跑完）。 */
  shouldStop?: () => boolean
}

/** 单项调用：resolve true 计成功，false 或 throw 计失败（throw 不中断整批）。 */
export type BatchItemFn<T> = (item: T) => Promise<boolean>

/**
 * 逐项调用 fn，返回 [成功数, 失败数]。单条失败（throw 或 false）只计一根
 * 失败，不影响其余项——整批结果由调用方汇总成文案。
 */
export async function runBatchPool<T>(
  items: T[],
  fn: BatchItemFn<T>,
  options: BatchPoolOptions = {}
): Promise<[number, number]> {
  const concurrency = Math.max(1, options.concurrency ?? 5)
  const shouldStop = options.shouldStop ?? (() => false)
  if (items.length === 0) return [0, 0]

  let ok = 0
  let fail = 0
  const runOne = async(item: T) => {
    try {
      if (await fn(item)) ok++
      else fail++
    } catch {
      fail++
    }
  }

  if ((options.mode ?? 'cursor') === 'cursor') {
    let cursor = 0
    const worker = async() => {
      while (cursor < items.length && !shouldStop()) {
        await runOne(items[cursor++])
      }
    }
    await Promise.all(Array.from({ length: Math.min(concurrency, items.length) }, worker))
    return [ok, fail]
  }

  for (let i = 0; i < items.length; i += concurrency) {
    if (shouldStop()) break
    await Promise.allSettled(items.slice(i, i + concurrency).map(runOne))
    if (i + concurrency < items.length && !shouldStop() && options.beatMs) {
      await new Promise(resolve => setTimeout(resolve, options.beatMs))
    }
  }
  return [ok, fail]
}
