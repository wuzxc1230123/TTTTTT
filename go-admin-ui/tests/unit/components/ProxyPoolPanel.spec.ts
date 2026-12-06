import { describe, it, expect, vi, beforeAll } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import ElementPlus, { ElMessage } from 'element-plus'
import { i18n } from '@/lang'
import ProxyPoolPanel from '@/components/nasub/ProxyPoolPanel.vue'

/**
 * 代理池面板：备注单独一个输入框（对整批复用）+ 多行地址的逐行解析
 * （纯地址 / 非法行拦下带行号）、验证通过后按解析结果批量入库并把跳过
 * 明细留在弹窗里。表格行渲染走 ProTable（useTable），这里照本目录惯例
 * 只桩它（面板布局与站点页同构：搜索面板 + 工具栏都在 ProTable 插槽里）。
 */

const mocks = vi.hoisted(() => ({
  listProxyPool: vi.fn(async() => ({ code: 200, data: { list: [], count: 0 }})),
  addProxyPool: vi.fn(async() => ({ code: 200, data: { added: 2, skipped: [
    { url: 'socks5://1.1.1.1:1080', reason: '已在池中' }
  ] }})),
  deleteProxyPool: vi.fn(async() => ({ code: 200, data: { migrated: 0, cleared: 0 }}))
}))

vi.mock('@/api/nasub', () => mocks)

// 只把 ElMessage / ElMessageBox 换成桩便于断言（confirm 直接放行）；其余
// element-plus 原样
vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn() },
  ElMessageBox: { confirm: vi.fn(async() => {}) }
}))

const t = (key: string, named?: Record<string, string | number>) =>
  (named ? i18n.global.t(key, named) : i18n.global.t(key))

beforeAll(() => {
  // jsdom 没有 ResizeObserver（el-alert / el-dialog 挂载要用）
  if (!('ResizeObserver' in globalThis)) {
    globalThis.ResizeObserver = class {
      observe() { /* noop */ }
      unobserve() { /* noop */ }
      disconnect() { /* noop */ }
    }
  }
})

async function mountPanel() {
  const wrapper = mount(ProxyPoolPanel, {
    global: {
      plugins: [ElementPlus],
      stubs: {
        teleport: true,
        // 默认插槽是 el-table-column（离开真 el-table 会炸），只渲染
        // search/toolbar/actions（actions 塞一行假数据，删除流程要用）
        ProTable: { template: '<div class="protable-stub"><slot name="search" /><slot name="toolbar" /><slot name="actions" :row="{ id: 5, scheme: \'socks5\', host: \'1.2.3.4:1080\' }" /></div>' },
        'el-select': {
          props: ['modelValue', 'placeholder', 'clearable', 'filterable', 'multiple', 'disabled', 'loading'],
          emits: ['update:modelValue', 'change'],
          template: `<div class="select-stub">
            <input class="select-stub-input" :value="modelValue" :placeholder="placeholder" />
            <slot />
          </div>`
        },
        'el-option': { props: ['label', 'value'], template: '<div class="option-stub">{{ label }}</div>' }
      }
    }
  })
  await flushPromises()
  await nextTick()
  return wrapper
}

/** 打开「添加代理」弹窗。 */
async function openAdd(wrapper: Awaited<ReturnType<typeof mountPanel>>) {
  const add = wrapper.findAll('button').find(b => b.text() === t('nasub.proxyPool.addTitle'))
  await add!.trigger('click')
  await flushPromises()
  await nextTick()
  await nextTick()
}

const textarea = (wrapper: Awaited<ReturnType<typeof mountPanel>>) =>
  wrapper.find('.el-dialog textarea')

// 备注独立输入框：弹窗里唯一的文本 input（地址是 textarea）
const labelInput = (wrapper: Awaited<ReturnType<typeof mountPanel>>) =>
  wrapper.find('.el-dialog input')

const submit = async(wrapper: Awaited<ReturnType<typeof mountPanel>>) => {
  const ok = wrapper.findAll('.el-dialog button').find(b => b.text() === t('common.dialogConfirm'))
  await ok!.trigger('click')
  await flushPromises()
  await nextTick()
}

describe('ProxyPoolPanel 代理池', () => {
  it('页面骨架：说明条 / 搜索面板（关键字 + 三态状态）/ 工具按钮，首载带默认查询', async() => {
    const wrapper = await mountPanel()
    expect(wrapper.get('.hint').text()).toBe(t('nasub.proxyPool.hint'))
    expect(wrapper.find(`input[placeholder="${t('nasub.proxyPool.labelPh')}"]`).exists()).toBe(true)
    const options = wrapper.findAll('.option-stub').map(o => o.text())
    expect(options).toEqual([
      t('nasub.proxyPool.statusAlive'), t('nasub.proxyPool.statusDead'), t('nasub.proxyPool.statusUnknown')
    ])
    const buttons = wrapper.findAll('.protable-stub button').map(b => b.text())
    expect(buttons).toContain(t('nasub.proxyPool.addTitle'))
    expect(buttons).toContain(t('nasub.proxyPool.batchDelete'))
    expect(mocks.listProxyPool).toHaveBeenCalledWith(
      expect.objectContaining({ label: undefined, status: undefined, pageIndex: 1 }))
    wrapper.unmount()
  })

  it('空文本提交被拦：提示先粘贴至少一条，不发请求', async() => {
    const wrapper = await mountPanel()
    await openAdd(wrapper)
    await submit(wrapper)
    expect(ElMessage.error).toHaveBeenCalledWith(t('nasub.proxyPool.noLines'))
    expect(mocks.addProxyPool).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('逐行解析：非法行（ftp 协议）带行号拦下，修掉后各协议入库且备注对整批复用', async() => {
    const wrapper = await mountPanel()
    await openAdd(wrapper)
    await textarea(wrapper).setValue(
      'socks5://1.1.1.1:1080\n\nftp://2.2.2.2:21\nsocks5h://3.3.3.3:1080')
    await submit(wrapper)
    // 第 3 行是 ftp：报行号（空行不占错），不发请求
    expect(ElMessage.error).toHaveBeenCalledWith(t('nasub.proxyPool.badLines', { lines: '3' }))
    expect(mocks.addProxyPool).not.toHaveBeenCalled()
    // 修掉后放行：http/https 与 socks 系都收，备注填一次整批复用，逐行入库
    await labelInput(wrapper).setValue('hkg01')
    await textarea(wrapper).setValue(
      'socks5://1.1.1.1:1080\nhttps://2.2.2.2:3128\nhttp://u:p@3.3.3.3:8080')
    await submit(wrapper)
    expect(mocks.addProxyPool).toHaveBeenCalledWith([
      { label: 'hkg01', url: 'socks5://1.1.1.1:1080' },
      { label: 'hkg01', url: 'https://2.2.2.2:3128' },
      { label: 'hkg01', url: 'http://u:p@3.3.3.3:8080' }
    ])
    wrapper.unmount()
  })

  it('入库成功：备注留空不带 label，跳过明细留在弹窗里（可修后重交）', async() => {
    const wrapper = await mountPanel()
    await openAdd(wrapper)
    await textarea(wrapper).setValue(
      'socks5://u:p@1.1.1.1:1080\nsocks5h://3.3.3.3:1080')
    await submit(wrapper)
    expect(mocks.addProxyPool).toHaveBeenCalledWith([
      { url: 'socks5://u:p@1.1.1.1:1080' },
      { url: 'socks5h://3.3.3.3:1080' }
    ])
    // 结果留在弹窗：入库成功摘要 + 跳过明细
    const alert = wrapper.get('.el-dialog .el-alert')
    expect(alert.text()).toContain(t('nasub.proxyPool.addOk', { n: 2 }))
    expect(alert.text()).toContain('socks5://1.1.1.1:1080 — 已在池中')
    expect(ElMessage.success).toHaveBeenCalledWith(t('nasub.proxyPool.addOk', { n: 2 }))
    // 列表已随入库刷新
    expect(mocks.listProxyPool.mock.calls.length).toBeGreaterThanOrEqual(2)
    wrapper.unmount()
  })

  // 轮询只在页面看得见时进行：后台标签页里一整夜不问一次，回来立即补上。
  // 只接管 interval（flushPromises 靠 setTimeout/setImmediate，保持真表）。
  it('30s 轮询：页面可见时按拍请求，隐藏时不请求，回到可见立即补一次', async() => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    try {
      Object.defineProperty(document, 'hidden', { value: false, configurable: true })
      const wrapper = await mountPanel()
      const firstLoad = mocks.listProxyPool.mock.calls.length

      vi.advanceTimersByTime(30_000)
      await flushPromises()
      expect(mocks.listProxyPool.mock.calls.length).toBe(firstLoad + 1)

      Object.defineProperty(document, 'hidden', { value: true, configurable: true })
      vi.advanceTimersByTime(30_000 * 600)
      await flushPromises()
      expect(mocks.listProxyPool.mock.calls.length).toBe(firstLoad + 1)

      Object.defineProperty(document, 'hidden', { value: false, configurable: true })
      document.dispatchEvent(new Event('visibilitychange'))
      await flushPromises()
      expect(mocks.listProxyPool.mock.calls.length).toBe(firstLoad + 2)
      wrapper.unmount()
    } finally {
      Object.defineProperty(document, 'hidden', { value: false, configurable: true })
      vi.useRealTimers()
    }
  })

  // 删除提示按响应分支：迁移 / 清空（无可用替补，代理重置为空改为直连）/
  // 两者都有 / 都没有。行删除按钮由 ProTable 桩的 actions 插槽渲染。
  const removeRow = async(wrapper: Awaited<ReturnType<typeof mountPanel>>) => {
    const del = wrapper.findAll('button').find(b => b.text() === t('common.delete'))
    await del!.trigger('click')
    await flushPromises()
    await nextTick()
  }

  it('删除：无迁移无清空只报删除条数', async() => {
    const wrapper = await mountPanel()
    await removeRow(wrapper)
    expect(mocks.deleteProxyPool).toHaveBeenCalledWith(5)
    expect(ElMessage.success).toHaveBeenCalledWith(t('nasub.proxyPool.deleteOk', { n: 1 }))
    wrapper.unmount()
  })

  it('删除：引用渠道迁到可用代理时按条数提示', async() => {
    mocks.deleteProxyPool.mockResolvedValueOnce({ code: 200, data: { migrated: 2, cleared: 0 }})
    const wrapper = await mountPanel()
    await removeRow(wrapper)
    expect(ElMessage.success).toHaveBeenCalledWith(t('nasub.proxyPool.deleteOkMigrated', { n: 1, m: 2 }))
    wrapper.unmount()
  })

  it('删除：没有可用代理时引用渠道改为直连，按清空条数提示', async() => {
    mocks.deleteProxyPool.mockResolvedValueOnce({ code: 200, data: { migrated: 0, cleared: 2 }})
    const wrapper = await mountPanel()
    await removeRow(wrapper)
    expect(ElMessage.success).toHaveBeenCalledWith(t('nasub.proxyPool.deleteOkCleared', { n: 1, c: 2 }))
    wrapper.unmount()
  })

  it('删除：既有迁移又有清空时合并提示', async() => {
    mocks.deleteProxyPool.mockResolvedValueOnce({ code: 200, data: { migrated: 1, cleared: 1 }})
    const wrapper = await mountPanel()
    await removeRow(wrapper)
    expect(ElMessage.success).toHaveBeenCalledWith(
      t('nasub.proxyPool.deleteOkMixed', { n: 1, m: 1, c: 1 }))
    wrapper.unmount()
  })
})
