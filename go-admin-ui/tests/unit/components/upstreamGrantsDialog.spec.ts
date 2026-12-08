import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import UpstreamGrantsDialog from '@/components/nasub/UpstreamGrantsDialog.vue'

/**
 * 特批上游域名弹窗（方案决策点 D5）：打开即拉清单，登记成功后清空输入并
 * 刷新，撤销经确认后刷新。特批的管理面；校验（裸域名/内网拒绝）在服务端，
 * 这里钉的是界面接得对。
 */

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  grant: vi.fn(),
  revoke: vi.fn()
}))

vi.mock('@/api/nasub', () => ({
  listUpstreamGrants: mocks.list,
  grantUpstreamHost: mocks.grant,
  revokeUpstreamHost: mocks.revoke
}))

const grantRow = (id: number, host: string, note = '') => ({ id, host, note, createdAt: 1700000000 })

async function mountDialog() {
  // 生产里 visible=false 挂载、父级置 true 打开：测试同款——先暗装再翻开，
  // 打开即触发的拉清单（watch visible）才会跑。
  const wrapper = mount(UpstreamGrantsDialog, {
    global: { plugins: [ElementPlus], stubs: { teleport: true }},
    props: { visible: false }
  })
  await flushPromises()
  await wrapper.setProps({ visible: true })
  await flushPromises()
  return wrapper
}

describe('UpstreamGrantsDialog', () => {
  beforeEach(() => {
    mocks.list.mockReset().mockResolvedValue({ data: [grantRow(1, 'gw.example.com', '企业网关')] })
    mocks.grant.mockReset().mockResolvedValue({ data: grantRow(2, 'api.corp.net') })
    mocks.revoke.mockReset().mockResolvedValue({ data: null })
  })

  it('打开即拉清单并渲染 host 与事由', async() => {
    const wrapper = await mountDialog()
    expect(mocks.list).toHaveBeenCalledTimes(1)
    const text = wrapper.text()
    expect(text).toContain('gw.example.com')
    expect(text).toContain('企业网关')
    wrapper.unmount()
  })

  it('登记：成功后清空输入并刷新清单', async() => {
    const wrapper = await mountDialog()
    // v-model 走输入框 setValue（组件实例上的 setup 绑定不可从测试侧直写）。
    await wrapper.find('.host-input input').setValue('api.corp.net')
    await wrapper.find('.note-input input').setValue('中转')
    const btn = wrapper.findAll('button').find(b => b.text().includes('新增'))
    await btn!.trigger('click')
    await flushPromises()
    expect(mocks.grant).toHaveBeenCalledWith('api.corp.net', '中转')
    expect((wrapper.find('.host-input input').element as HTMLInputElement).value).toBe('')
    expect((wrapper.find('.note-input input').element as HTMLInputElement).value).toBe('')
    expect(mocks.list).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('空 host 不可登记', async() => {
    const wrapper = await mountDialog()
    const btn = wrapper.findAll('button').find(b => b.text().includes('新增'))
    expect(btn!.attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })
})
