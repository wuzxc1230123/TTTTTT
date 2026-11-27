import { describe, it, expect, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import UserAvatar from '@/components/UserAvatar.vue'
import { useUserStore } from '@/stores/user'

/**
 * 全站统一头像：有头像图显示图，没有或加载失败时回落到姓名首字母字标。
 * 这里钉住三件事——空头像不再渲染出指向空地址的 <img>（此前导航栏每页
 * 破图的根源）、加载出错回落首字母、src 覆盖（个人页本地预览）优先生效。
 */

const mountAvatar = (props?: Record<string, unknown>) =>
  mount(UserAvatar, {
    props,
    global: { plugins: [ElementPlus] }
  })

describe('UserAvatar', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('shows the name initial and renders no <img> when no avatar is set', () => {
    const store = useUserStore()
    store.name = '张三'
    store.avatar = ''

    const wrapper = mountAvatar()

    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.text()).toContain('张')
  })

  it('shows the image when the store has an avatar url', () => {
    const store = useUserStore()
    store.name = '张三'
    store.avatar = 'http://cdn/a.png'

    const wrapper = mountAvatar()

    expect(wrapper.find('img').exists()).toBe(true)
    expect(wrapper.find('img').attributes('src')).toBe('http://cdn/a.png')
  })

  it('falls back to the initial when the avatar url fails to load', async() => {
    const store = useUserStore()
    store.name = '张三'
    store.avatar = 'http://cdn/broken.png'

    const wrapper = mountAvatar()
    await wrapper.find('img').trigger('error')
    await wrapper.vm.$nextTick()

    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.text()).toContain('张')
  })

  it('prefers the src override over the store avatar', () => {
    useUserStore().avatar = 'http://cdn/a.png'

    const wrapper = mountAvatar({ src: 'data:image/png;base64,AA' })

    expect(wrapper.find('img').attributes('src')).toBe('data:image/png;base64,AA')
  })

  it('applies the size prop to the rendered avatar', () => {
    const wrapper = mountAvatar({ size: 56 })

    expect(wrapper.find('.el-avatar').attributes('style')).toContain('56px')
  })
})
