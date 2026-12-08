import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'

import {
  channelStatusView, statusReasonOf, isPushing,
  autoDisabledReasonOf, multiKeyReasonOf,
  publicationOf, publicationView, publicationHint,
  syncHintText, elapsedText, staleKeyLine, keyMissedCount,
  supplySyncIssueText, supplySyncIssueDanger
} from '@/constants/channelStatus'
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

describe('多密钥按 key 报错（autoDisabledReasonOf / multiKeyReasonOf）', () => {
  const reasons = { '1': 'quota exceeded', '0': 'HTTP 429' }
  it('按 key 序拼句', () => {
    expect(multiKeyReasonOf({ channel_info: { multi_key_disabled_reason: reasons }}))
      .toBe('#1 HTTP 429；#2 quota exceeded')
  })
  it('缺渠道信息 / 空 map / 形状不对得空串', () => {
    expect(multiKeyReasonOf({})).toBe('')
    expect(multiKeyReasonOf({ channel_info: {}})).toBe('')
    expect(multiKeyReasonOf({ channel_info: { multi_key_disabled_reason: {}}})).toBe('')
  })
  it('按 key 报错优先，占位话术让位；具体 status_reason 前置', () => {
    expect(autoDisabledReasonOf({
      other_info: '{"status_reason":"All keys are disabled"}',
      channel_info: { multi_key_disabled_reason: reasons }
    })).toBe('#1 HTTP 429；#2 quota exceeded')
    expect(autoDisabledReasonOf({
      other_info: '{"status_reason":"上游 5xx"}',
      channel_info: { multi_key_disabled_reason: { '0': 'HTTP 429' }}
    })).toBe('上游 5xx；#1 HTTP 429')
    expect(autoDisabledReasonOf({ other_info: '{"status_reason":"仅 status_reason"}' })).toBe('仅 status_reason')
  })
  it('都没有得空串（调用方兜底通用文案）', () => {
    expect(autoDisabledReasonOf({})).toBe('')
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

describe('publicationOf', () => {
  it('解析 other_info 的 supplier_publication', () => {
    expect(publicationOf({ other_info: '{"supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}' }))
      .toMatchObject({ state: 'config_invalid', note_code: 'multi_key_publication_unsupported' })
  })
  it('缺字段 / 非法 JSON / 空 state 得 null', () => {
    expect(publicationOf({ other_info: '{"status_reason":"x"}' })).toBeNull()
    expect(publicationOf({ other_info: '{"supplier_publication":{"state":"  "}}' })).toBeNull()
    expect(publicationOf({ other_info: 'not-json' })).toBeNull()
    expect(publicationOf({})).toBeNull()
  })
})

describe('publicationView 状态映射', () => {
  it('四种已知状态', () => {
    expect(publicationView({ state: 'config_invalid' })).toEqual({ labelKey: 'nasub.channels.publicationInvalid', tag: 'warning' })
    expect(publicationView({ state: 'publication_failed' })).toEqual({ labelKey: 'nasub.channels.publicationFailed', tag: 'danger' })
    expect(publicationView({ state: 'publication_duplicate' })).toEqual({ labelKey: 'nasub.channels.publicationDuplicate', tag: 'danger' })
    expect(publicationView({ state: 'publication_processing' })).toEqual({ labelKey: 'nasub.channels.publicationProcessing', tag: 'info' })
  })
  it('published（成功）不产生视图', () => {
    expect(publicationView({ state: 'published' })).toBeNull()
  })
  it('未知状态兜底 warning', () => {
    expect(publicationView({ state: 'something_new' })).toEqual({ labelKey: 'nasub.channels.publicationFallback', tag: 'warning' })
  })
})

describe('publicationHint', () => {
  const t = (key: string, params?: Record<string, unknown>) =>
    params ? `${key}:${JSON.stringify(params)}` : key
  it('customer_message（远端已翻译文案）优先透传', () => {
    expect(publicationHint({ state: 'publication_failed', customer_message: 'HTTP 400：API Key 长度不能小于 20' }, t))
      .toBe('HTTP 400：API Key 长度不能小于 20')
  })
  it('已知 note_code 映射文案键；duplicate 携带 id 参数', () => {
    expect(publicationHint({ state: 'config_invalid', note_code: 'multi_key_publication_unsupported' }, t))
      .toBe('nasub.channels.publicationNoteMultiKey')
    expect(publicationHint({ state: 'publication_duplicate', note_code: 'duplicate_channel', duplicate_of: 15030 }, t))
      .toBe('nasub.channels.publicationNoteDuplicate:{"id":15030}')
  })
  it('duplicate 缺 duplicate_of 退回兜底，避免空洞占位', () => {
    expect(publicationHint({ state: 'publication_duplicate', note_code: 'duplicate_channel' }, t))
      .toBe('nasub.channels.publicationHintFallback:{"state":"publication_duplicate","note":"duplicate_channel"}')
  })
  it('未知 note_code 兜底拼原始 state/note', () => {
    expect(publicationHint({ state: 'weird', note_code: 'zzz' }, t))
      .toBe('nasub.channels.publicationHintFallback:{"state":"weird","note":"zzz"}')
  })
})

describe('处置提示与旧钥（换钥未送达）', () => {
  // 记录文案键与参数的替身翻译：断言用的是键，不随语言包文案变
  const tt = (key: string, params?: Record<string, unknown>) =>
    params ? key + ':' + JSON.stringify(params) : key

  it('处置提示按名字翻译；没有名字或名字不认识退回后端原文', () => {
    expect(syncHintText('resubmit_key', 'backend text', tt)).toBe('nasub.channels.hintResubmitKey')
    expect(syncHintText('stale_key', 'backend text', tt)).toBe('nasub.channels.staleKeyHint')
    expect(syncHintText(undefined, 'backend text', tt)).toBe('backend text')
    expect(syncHintText('something_new', 'backend text', tt)).toBe('backend text')
    expect(syncHintText(undefined, undefined, tt)).toBe('')
  })

  it('已持续多久只报最大的一档，取整', () => {
    expect(elapsedText(5, tt)).toBe('nasub.channels.elapsedNow')
    expect(elapsedText(59, tt)).toBe('nasub.channels.elapsedNow')
    expect(elapsedText(60, tt)).toBe('nasub.channels.elapsedMinutes:{"n":1}')
    expect(elapsedText(5 * 3600 + 1799, tt)).toBe('nasub.channels.elapsedHours:{"n":5}')
    expect(elapsedText(3 * 86400 + 40000, tt)).toBe('nasub.channels.elapsedDays:{"n":3}')
  })

  it('旧钥那一行 = 站点数 + 已持续多久；缺时刻只报站点数；时刻在未来不出负数', () => {
    const now = 10 * 3600 * 1000
    expect(staleKeyLine(2, 5 * 3600, tt, now)).toBe(
      'nasub.channels.staleKeyLine:{"sites":"nasub.channels.staleKeySites:{\\"count\\":2}","elapsed":"nasub.channels.elapsedHours:{\\"n\\":5}"}'
    )
    expect(staleKeyLine(1, undefined, tt, now))
      .toBe('nasub.channels.staleKeyLineNoSince:{"sites":"nasub.channels.staleKeySites:{\\"count\\":1}"}')
    expect(staleKeyLine(1, 0, tt, now))
      .toBe('nasub.channels.staleKeyLineNoSince:{"sites":"nasub.channels.staleKeySites:{\\"count\\":1}"}')
    expect(staleKeyLine(1, 11 * 3600, tt, now))
      .toBe('nasub.channels.staleKeyLine:{"sites":"nasub.channels.staleKeySites:{\\"count\\":1}","elapsed":"nasub.channels.elapsedNow"}')
  })

  it('同步错误：换钥未送达单列一行，旧钥的长提示不重复；推送态收敛了也报', () => {
    const now = 10 * 3600 * 1000
    // 推送态 + 旧钥：推送态那一截在前，旧钥那一行在后，提示原文不出现
    expect(supplySyncIssueText(
      { channel_id: 1, name: 'c', push_state: 'partial', hint: 'backend', hint_code: 'stale_key', stale_keys: 2, stale_keys_since: 5 * 3600 },
      tt, now
    )).toBe('nasub.channels.pushPartial；' + staleKeyLine(2, 5 * 3600, tt, now))
    // 其余全收敛：只剩旧钥那一行
    expect(supplySyncIssueText({ channel_id: 2, name: 'c', stale_keys: 1, stale_keys_since: 1 }, tt, now))
      .toBe(staleKeyLine(1, 1, tt, now))
    // 站点数没跟下来：退回提示原文
    expect(supplySyncIssueText({ channel_id: 3, name: 'c', hint: 'backend', hint_code: 'stale_key' }, tt, now))
      .toBe('nasub.channels.staleKeyHint')
    // 创建失败的提示照旧跟在推送态后面
    expect(supplySyncIssueText({ channel_id: 4, name: 'c', push_state: 'failed', error: 'HTTP 500', hint: 'backend', hint_code: 'resubmit_key' }, tt, now))
      .toBe('nasub.channels.pushFailed；nasub.channels.hintResubmitKey；HTTP 500')
    // 没有名字的旧后端：提示原文照用
    expect(supplySyncIssueText({ channel_id: 5, name: 'c', push_state: 'failed', hint: 'backend' }, tt, now))
      .toBe('nasub.channels.pushFailed；backend')
  })

  it('旧钥把批次标红；没有旧钥、没有报错的待补推不标红', () => {
    expect(supplySyncIssueDanger({ sync_errors: [{ channel_id: 1, name: 'c', stale_keys: 1 }] })).toBe(true)
    expect(supplySyncIssueDanger({ sync_errors: [{ channel_id: 2, name: 'c', push_state: 'pushing' }] })).toBe(false)
  })

  it('修改渠道的应答：没收到新密钥的站点数', () => {
    expect(keyMissedCount({ key_pending_pools: [901, 902] })).toBe(2)
    expect(keyMissedCount({ pending_pools: [901] })).toBe(0)
    expect(keyMissedCount({ key_pending_pools: [] })).toBe(0)
    expect(keyMissedCount(null)).toBe(0)
    expect(keyMissedCount(undefined)).toBe(0)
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

  it('ChannelStatusCell：远端上架状态小标签（多密钥不支持上架）', () => {
    const partialRow = {
      push_state: 'done', status: 1, status_pending: false,
      other_info: '{"supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}'
    } as never
    const wrapper = mount(ChannelStatusCell, { props: { row: partialRow }})
    expect(wrapper.text()).toContain('上架配置不完整')
  })

  it('ChannelStatusCell：published（上架成功）不渲染小标签', () => {
    const partialRow = {
      push_state: 'done', status: 1, status_pending: false,
      other_info: '{"supplier_publication":{"state":"published"}}'
    } as never
    const wrapper = mount(ChannelStatusCell, { props: { row: partialRow }})
    expect(wrapper.text()).not.toContain('上架配置不完整')
  })

  it('ChannelStatusCell：旧钥未换小标签（仍在跑上一把密钥的站点数 > 0）', () => {
    const staleRow = {
      push_state: 'done', status: 1, status_pending: false,
      stale_keys: 2, stale_keys_since: Math.floor(Date.now() / 1000) - 5 * 3600
    } as never
    const wrapper = mount(ChannelStatusCell, { props: { row: staleRow }})
    expect(wrapper.text()).toContain('旧钥未换')
  })

  it('ChannelStatusCell：没有旧钥不渲染小标签', () => {
    const cleanRow = {
      push_state: 'done', status: 1, status_pending: false
    } as never
    const wrapper = mount(ChannelStatusCell, { props: { row: cleanRow }})
    expect(wrapper.text()).not.toContain('旧钥未换')
  })
})
