import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'

import { channelStatusView, statusReasonOf, isPushing } from '@/constants/channelStatus'
import StatusTag from '@/components/nasub/StatusTag.vue'
import ChannelStatusCell from '@/components/nasub/ChannelStatusCell.vue'

/**
 * 复合状态列的映射表：主状态优先级（推送失败 > 推送中 > 自动禁用 >
 * 已停用 > 已启用）、status_reason 解析、推送中的行判定，以及两个
 * 渲染组件的薄形态。
 */

const row = (over: Record<string, unknown>) => ({
  push_state: 'done', status: 1, status_pending: false, ...over
}) as Parameters<typeof channelStatusView>[0]

describe('channelStatusView 优先级', () => {
  it('推送失败最高', () => {
    expect(channelStatusView(row({ push_state: 'failed', status: 1 })).labelKey).toBe('nasub.channels.pushFailed')
  })
  it('推送中 / 部分完成 / 排队为 warning', () => {
    expect(channelStatusView(row({ push_state: 'pushing' })).tag).toBe('warning')
    expect(channelStatusView(row({ push_state: 'partial' })).labelKey).toBe('nasub.channels.pushPartial')
    expect(channelStatusView(row({ push_state: 'pending' })).labelKey).toBe('nasub.channels.pushPending')
  })
  it('自动禁用（status=3）在推送完成后可见', () => {
    expect(channelStatusView(row({ status: 3 })).labelKey).toBe('nasub.channels.autoDisabled')
  })
  it('已停用区分停用中', () => {
    expect(channelStatusView(row({ status: 2 })).labelKey).toBe('nasub.channels.disabled')
    expect(channelStatusView(row({ status: 2, status_pending: true })).labelKey).toBe('nasub.channels.disabling')
  })
  it('默认已启用', () => {
    expect(channelStatusView(row({})).labelKey).toBe('nasub.channels.enabled')
  })
})

describe('statusReasonOf', () => {
  it('读 other_info 的 status_reason；非法 JSON 与缺省得空串', () => {
    expect(statusReasonOf({ other_info: '{"status_reason":"上架失败"}' })).toBe('上架失败')
    expect(statusReasonOf({ other_info: 'not-json' })).toBe('')
    expect(statusReasonOf({})).toBe('')
  })
})

describe('isPushing', () => {
  it('pending / pushing / partial 为推送中', () => {
    expect(isPushing({ push_state: 'pending' })).toBe(true)
    expect(isPushing({ push_state: 'partial' })).toBe(true)
    expect(isPushing({ push_state: 'done' })).toBe(false)
    expect(isPushing({ push_state: 'failed' })).toBe(false)
  })
})

describe('渲染', () => {
  it('StatusTag 渲染翻译文案与语义色', () => {
    const wrapper = mount(StatusTag, { props: { labelKey: 'nasub.channels.enabled', tag: 'success' }})
    expect(wrapper.text()).toContain('已启用')
    // 语义色：类名携带 success（EP 版本间修饰符形态有差异，按片段断言）
    expect(wrapper.html()).toContain('success')
  })

  it('ChannelStatusCell：主标签 + 平台管控 + 禁用失败小标签', () => {
    // 状态列只消费状态/推送/警示相关字段，其余 ChannelItem 字段不参与
    const partialRow = {
      push_state: 'done', status: 3, status_pending: false,
      platform_managed: true, other_info: '{"status_reason":"上架失败"}'
    } as never
    const wrapper = mount(ChannelStatusCell, {
      props: {
        row: partialRow,
        disableFailed: true
      }
    })
    expect(wrapper.text()).toContain('自动禁用')
    expect(wrapper.text()).toContain('平台管控')
    expect(wrapper.text()).toContain('禁用失败')
    // 「!」悬浮内容为远端原因
    expect(wrapper.text()).toContain('!')
  })
})
