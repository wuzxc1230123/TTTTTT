import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import ResetPwdDialog from '@/components/ResetPwdDialog.vue'
import { useUserStore } from '@/stores/user'

/**
 * 修改密码弹窗（导航栏头像下拉发起）：亮出当前登录账号 + 旧/新/确认三条口令。
 * 个人中心页签还开着，但入口换成这枚弹窗后，这里就是大多数人的必经之路。
 */

const mocks = vi.hoisted(() => ({
  updateUserPwd: vi.fn()
}))

vi.mock('@/api/admin/sys-user', () => ({
  updateUserPwd: mocks.updateUserPwd,
  // 本弹窗只引用 updateUserPwd，同模块的其余导出给空实现占位
  updateUserProfile: vi.fn(),
  uploadAvatar: vi.fn(),
  getUserProfile: vi.fn()
}))

vi.mock('element-plus', async importOriginal => ({
  ...(await importOriginal<typeof import('element-plus')>()),
  ElMessage: { error: vi.fn(), success: vi.fn(), warning: vi.fn() }
}))

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
  const userStore = useUserStore()
  userStore.userName = 'admin'
  userStore.name = '本地演示管理员'
  userStore.roles = ['管理员']
  mocks.updateUserPwd.mockResolvedValue({ code: 200, msg: '密码修改成功', data: null })
})

/** 打开弹窗；passwords 里给哪条就填哪条，缺省三条一致 */
async function mountDialog(passwords: { old?: string, new?: string, confirm?: string } = {}) {
  const wrapper = mount(ResetPwdDialog, {
    global: {
      plugins: [ElementPlus],
      stubs: { teleport: true }
    }
  })
  await wrapper.setProps({ visible: true })
  await flushPromises()

  const inputs = wrapper.findAll('input[type="password"]')
  const values = [passwords.old ?? 'oldPass123', passwords.new ?? 'newPass123', passwords.confirm ?? 'newPass123']
  for (let i = 0; i < inputs.length; i++) {
    await inputs[i].setValue(values[i])
  }

  const confirmButton = wrapper.findAll('button').find(b => b.text().includes('确 定'))!
  return { wrapper, inputs, confirmButton }
}

describe('ResetPwdDialog 修改密码弹窗', () => {
  it('打开即亮出登录账号（用户名称一行），标题是修改密码', async() => {
    const { wrapper } = await mountDialog()

    expect(wrapper.find('.el-dialog__title').text()).toBe('修改密码')
    expect(wrapper.find('.reset-pwd-account').text()).toBe('admin')
    expect(wrapper.text()).toContain('用户名称')
  })

  it('没有登录账号时回落到昵称，展示位不空着', async() => {
    const userStore = useUserStore()
    userStore.userName = ''
    const { wrapper } = await mountDialog()

    expect(wrapper.find('.reset-pwd-account').text()).toBe('本地演示管理员')
  })

  it('三条口令填齐且一致：按（旧密码, 新密码）落接口，报成功并收起弹窗', async() => {
    const { wrapper, confirmButton } = await mountDialog({ old: 'oldPass123', new: 'newPass123', confirm: 'newPass123' })

    await confirmButton.trigger('click')
    await flushPromises()

    expect(mocks.updateUserPwd).toHaveBeenCalledTimes(1)
    expect(mocks.updateUserPwd).toHaveBeenCalledWith('oldPass123', 'newPass123')
    expect(ElMessage.success).toHaveBeenCalledWith('密码修改成功')
    expect(wrapper.emitted('update:visible')?.at(-1)).toEqual([false])
  })

  it('确认密码与新密码不一致：卡在校验上，接口一次都不落', async() => {
    const { confirmButton } = await mountDialog({ confirm: 'different456' })

    await confirmButton.trigger('click')
    await flushPromises()

    expect(mocks.updateUserPwd).not.toHaveBeenCalled()
    expect(ElMessage.success).not.toHaveBeenCalled()
  })

  it('必填没填：同样过不了校验', async() => {
    const { inputs, confirmButton } = await mountDialog({ old: '', new: '', confirm: '' })
    expect(inputs.length).toBe(3)

    await confirmButton.trigger('click')
    await flushPromises()

    expect(mocks.updateUserPwd).not.toHaveBeenCalled()
  })

  it('接口报错（request.ts 已弹过错）：弹窗留着好重试，不出成功提示', async() => {
    mocks.updateUserPwd.mockRejectedValue(new Error('密码修改失败'))
    const { wrapper, confirmButton } = await mountDialog()

    await confirmButton.trigger('click')
    await flushPromises()

    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(wrapper.emitted('update:visible')?.at(-1)).not.toEqual([false])
  })
})
