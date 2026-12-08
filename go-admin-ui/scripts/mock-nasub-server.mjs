import http from 'node:http'

/**
 * 独立的 nasub UI mock 后端（无依赖，node scripts/mock-nasub-server.mjs）。
 *
 * 用途：本地没有 Go 后端时，把 go-admin-ui 的 dev 前端（.env.development 的
 * VUE_APP_BASE_API 直连 http://localhost:8000）跑起来给人看——登录、菜单、
 * 失联渠道页（批次列表 + 批次渠道明细 + 失联对账清单）都有数据，其中渠道行
 * 带齐 other_info（status_reason / supplier_publication 各形态），可以核对
 * 状态列的小标签与悬浮原因。
 *
 * 端点形状与 tests/e2e/mocked/fixtures.ts 同源：登录 admin / 123456 / 验证码
 * 1234；未列出的 /api/v1/* 一律回 {code:200,data:{}}（与 e2e 的 catch-all
 * 同口径）。仅用于本地查看，不进任何测试/CI。
 */

const PORT = Number(process.env.MOCK_PORT || 8010)

const CORS = {
  'Access-Control-Allow-Origin': '*',
  'Access-Control-Allow-Methods': 'GET,POST,PUT,DELETE,OPTIONS',
  'Access-Control-Allow-Headers': '*'
}

// 1x1 PNG（与 e2e fixtures 同一张），登录页 <img src> 需要真图。
const CAPTCHA_PNG =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=='

const menuTree = {
  code: 200,
  data: [
    {
      path: '/nasub',
      component: 'Layout',
      visible: '0',
      menuName: 'NasubAdminRoot',
      title: 'NaSub',
      icon: 'star',
      noCache: false,
      children: [
        {
          path: 'admin/lost-channels',
          component: '/nasub/admin/lost-channels/index',
          visible: '0',
          menuName: 'NaSubAdminLostChannels',
          title: '失联渠道',
          icon: 'link',
          noCache: false,
          children: null
        },
        {
          path: 'channel-groups',
          component: '/nasub/channel-groups/index',
          visible: '0',
          menuName: 'NaSubChannelGroups',
          title: '渠道分组',
          icon: 'tree-table',
          noCache: false,
          children: null
        }
      ]
    }
  ]
}

const userInfo = {
  code: 200,
  data: {
    roles: ['admin'],
    name: 'mock-admin',
    avatar: '',
    introduction: 'mock data viewer',
    // *:*:* 是按钮级权限指令的全通配（v-permisaction）：行内开关与操作列靠它
    permissions: ['admin:*', '*:*:*']
  }
}

const now = Math.floor(Date.now() / 1000)

// ---- 渠道分组（停用确认弹窗：影响面预览 + 可选的级联停用）----
const channelGroups = [
  { id: 3, name: '官方直连', channelType: 1, settleRate: 0.8, models: 'gpt-4o,gpt-4o-mini', enabled: true },
  { id: 4, name: '大厂中转', channelType: 1, settleRate: 0.9, models: 'gpt-4o', enabled: true },
  { id: 5, name: '停用样例', channelType: 1, settleRate: 1, models: '', enabled: false }
]

// ---- 失联批次（nasub_supply 的行）----
const lostBatches = [
  {
    id: 42,
    label: 'audit-20260101-0930-x7',
    type: 1,
    models: 'gpt-4o,gpt-4o-mini',
    names: ['ch601', 'ch602', 'ch603', 'ch604', 'ch605', 'ch606'],
    mode: 'single',
    group_id: 3,
    status: 1,
    key_count: 6,
    channels: 6,
    used: 1.25,
    settlement: 0.5,
    pending: 0.75,
    // 同步错误列：推送未送达 / 站点改动 / 换钥未送达（单列一行、标红）
    sync_errors: [
      { channel_id: 601, name: 'ch601', push_state: 'partial', hint_code: 'stale_key', stale_keys: 1, stale_keys_since: now - 7200 },
      { channel_id: 603, name: 'ch603', auto_disabled: true, reason: 'HTTP 429' },
      { channel_id: 606, name: 'ch606', hint_code: 'stale_key', stale_keys: 2, stale_keys_since: now - 5 * 3600 }
    ],
    sync_error_count: 3,
    created_time: 1700000000,
    owner: { user_id: 9, username: 'sup_a', admin_id: 9, admin_username: 'sup_a' }
  },
  {
    id: 43,
    label: 'xiaoqi-16-测试Key-20261206-0430',
    type: 1,
    models: 'gpt-6.2-sol,gpt-6.1-terra,gpt-6',
    names: ['ch701', 'ch702', 'ch703'],
    mode: 'multi_to_single',
    group_id: 3,
    status: 1,
    key_count: 4,
    channels: 3,
    used: 0,
    settlement: 0,
    pending: 0,
    created_time: now - 3600,
    owner: { user_id: 9, username: 'sup_8e12bd0fef6d', admin_id: 9, admin_username: 'sup_8e12bd0fef6d' }
  }
]

// ---- 批次渠道明细（ChannelItem 的行）：other_info 带上架状态各形态 ----
const channelRowsBySupply = {
  42: [
    {
      id: 601, label: 'audit-20260101-0930-x7', newapi_channel_id: 5501, pool_id: 100,
      pool_name: '本地测试站', template_name: '官方直连模板', name: 'ch601', type: 1,
      status: 2, push_state: 'partial', models: 'gpt-4o', group: 'default',
      used_quota: 625000, used_dollar: 1.25, priority: 1,
      other_info: '{"supplier_publication":{"state":"publication_processing"}}'
    },
    {
      id: 602, label: 'audit-20260101-0930-x7', newapi_channel_id: 5502, pool_id: 100,
      pool_name: '本地测试站', template_name: '官方直连模板', name: 'ch602', type: 1,
      status: 2, push_state: 'done', models: 'gpt-4o', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 0,
      other_info: '{"status_reason":"站点改动：HTTP 429","supplier_publication":{"state":"published","customer_channels":[9001]}}'
    },
    {
      id: 603, label: 'audit-20260101-0930-x7', newapi_channel_id: 5503, pool_id: 100,
      pool_name: '本地测试站', template_name: '官方直连模板', name: 'ch603', type: 1,
      status: 3, push_state: 'done', models: 'gpt-4o', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 0,
      other_info: '{"status_reason":"HTTP 429","supplier_publication":{"state":"publication_failed","customer_message":"HTTP 400：API Key 长度不能小于 20"}}'
    },
    {
      id: 604, label: 'audit-20260101-0930-x7', newapi_channel_id: 5504, pool_id: 100,
      pool_name: '本地测试站', template_name: '官方直连模板', name: 'ch604', type: 1,
      status: 2, push_state: 'done', models: 'gpt-4o', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 0, platform_managed: true,
      other_info: '{"supplier_publication":{"state":"publication_duplicate","note_code":"duplicate_channel","duplicate_of":5503}}'
    },
    {
      id: 605, label: 'audit-20260101-0930-x7', newapi_channel_id: 5505, pool_id: 100,
      pool_name: '本地测试站', template_name: '官方直连模板', name: 'ch605', type: 1,
      status: 1, push_state: 'done', models: 'gpt-4o', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 0,
      other_info: '{"supplier_publication":{"state":"publication_processing"}}'
    },
    {
      id: 606, label: 'audit-20260101-0930-x7', newapi_channel_id: 5506, pool_id: 100,
      pool_name: '本地测试站', template_name: '官方直连模板', name: 'ch606', type: 1,
      status: 1, push_state: 'done', models: 'gpt-4o', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 0,
      // 换钥未送达：推送态已收敛，仍有站点在跑上一把密钥（状态列的旧钥胶囊）
      stale_keys: 2, stale_keys_since: now - 5 * 3600,
      other_info: '{"supplier_publication":{"state":"published","customer_channels":[9002,9003]}}'
    }
  ],
  43: [
    {
      id: 701, label: 'xiaoqi-16-测试Key-20261206-0430', newapi_channel_id: 16932, pool_id: 100,
      pool_name: '本地测试站', template_name: 'A1', name: 'xiaoqi-16-测试Key-20261206-043055-vvyc', type: 1,
      status: 1, push_state: 'done', models: 'gpt-6.2-sol,gpt-6.1-terra,gpt-6', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 1,
      channel_info: { multi_key_size: 3 },
      other_info: '{"supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}'
    },
    {
      id: 702, label: 'xiaoqi-16-测试Key-20261206-0430', newapi_channel_id: 16953, pool_id: 100,
      pool_name: '本地测试站', template_name: 'A1', name: 'xiaoqi-16-OpenAI', type: 1,
      status: 3, push_state: 'done', models: 'gpt-6-astra,gpt-3.5-turbo', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 0,
      channel_info: { multi_key_size: 1 },
      other_info: '{"status_reason":"上游测试不通过","supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}'
    },
    {
      id: 703, label: 'xiaoqi-16-测试Key-20261206-0430', newapi_channel_id: 16957, pool_id: 100,
      pool_name: '本地测试站', template_name: 'A1', name: 'xiaoqi-16-单密钥对照', type: 1,
      status: 1, push_state: 'done', models: 'gpt-4o', group: 'default',
      used_quota: 0, used_dollar: 0, priority: 0,
      other_info: '{"supplier_publication":{"state":"publication_processing"}}'
    }
  ]
}

// ---- 失联对账（LostChannel 的行）：五类来源 + 来源不明 + 换钥未送达（606）；
// 701–703 是被站点删除的场景 ----
const lostRows = [
  { id: 601, name: 'ch601', supply_id: 42, supply_label: 'audit-20260101-0930-x7',
    supply_status: 1, want_status: 1, remote_status: 2, push_state: 'partial',
    pool_names: '本地测试站', attempts: 2, last_error: 'HTTP 429', updated_time: now - 500,
    // 推送未送达 + 同时还有一站没收到新密钥：来源分类不变，旧钥胶囊并列
    lost_source: 'push_pending', stale_keys: 1, stale_keys_since: now - 7200 },
  { id: 602, name: 'ch602', supply_id: 42, supply_status: 1, want_status: 1,
    remote_status: 2, push_state: 'done', pool_names: '本地测试站', attempts: 0,
    last_error: '', updated_time: now - 400,
    lost_source: 'external', external_by: 'ops-alice',
    external_what: 'channel.status_update', external_at: now - 400 },
  { id: 603, name: 'ch603', supply_id: 42, supply_status: 1, want_status: 1,
    remote_status: 3, push_state: 'done', pool_names: '本地测试站', attempts: 0,
    last_error: '', updated_time: now - 300, lost_source: 'auto_disabled' },
  { id: 604, name: 'ch604', supply_id: 42, supply_status: 1, want_status: 2,
    remote_status: 2, push_state: 'done', pool_names: '本地测试站', attempts: 0,
    last_error: '', updated_time: now - 200, lost_source: 'batch_diverged' },
  { id: 605, name: 'ch605', supply_id: 42, supply_status: 1, want_status: 1,
    remote_status: 1, push_state: 'done', pool_names: '本地测试站', attempts: 0,
    last_error: '', updated_time: now - 100, lost_source: 'unknown' },
  { id: 701, name: 'xiaoqi-16-测试Key-20261206-043055-vvyc', supply_id: 43,
    supply_label: 'xiaoqi-16-测试Key-20261206-0430', supply_status: 1, want_status: 1,
    remote_status: 0, push_state: 'done', pool_names: '本地测试站', attempts: 0,
    last_error: '', updated_time: now - 60, lost_source: 'unknown' },
  { id: 702, name: 'xiaoqi-16-OpenAI', supply_id: 43,
    supply_label: 'xiaoqi-16-测试Key-20261206-0430', supply_status: 1, want_status: 1,
    remote_status: 0, push_state: 'done', pool_names: '本地测试站', attempts: 0,
    last_error: '', updated_time: now - 60, lost_source: 'unknown' },
  // 换钥未送达：其余全收敛，只剩仍在跑上一把密钥的站点（没有可点的裁决动作）
  { id: 606, name: 'ch606', supply_id: 42, supply_status: 1, want_status: 1,
    remote_status: 1, push_state: 'done', pool_names: '本地测试站', attempts: 0,
    last_error: '', updated_time: now - 50, lost_source: 'key_stale',
    stale_keys: 2, stale_keys_since: now - 5 * 3600 }
]

const boardPackage = {
  code: 200,
  msg: 'ok',
  data: {
    generated_at: Math.floor(now / 60) * 60,
    unchanged: false,
    package: {
      generated_at: Math.floor(now / 60) * 60,
      window_hours: 48,
      sites: [{ pool_id: 100, name: '本地测试站', up: true, stale: false,
        requests: 1200, tokens: 3_400_000, quota_usd: 4.82, rpm: 3, tpm: 1200,
        online_accounts: 2, series: [], daily: [] }],
      totals: { requests: 1200, tokens: 3_400_000, quota_usd: 4.82, rpm: 3, tpm: 1200, online_accounts: 2 }
    }
  }
}

function send(res, body, status = 200) {
  const payload = typeof body === 'string' ? body : JSON.stringify(body)
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8', ...CORS })
  res.end(payload)
}

const server = http.createServer((req, res) => {
  const url = new URL(req.url, `http://localhost:${PORT}`)
  const path = url.pathname
  if (req.method === 'OPTIONS') {
    res.writeHead(204, CORS)
    res.end()
    return
  }
  console.log(`${req.method} ${path}`)

  if (path === '/api/v1/app-config') return send(res, { code: 200, data: { sys_app_name: 'AI 供应商系统（Mock）', sys_app_logo: '' }})
  if (path === '/api/v1/captcha') return send(res, { code: 200, id: `mock-${Date.now()}`, data: CAPTCHA_PNG })
  if (path === '/api/v1/login') {
    let body = ''
    req.on('data', chunk => (body += chunk))
    req.on('end', () => {
      const { username, password } = JSON.parse(body || '{}')
      // 验证码是前端本地画的（不走 /api/v1/captcha），这里不校验它。
      if (username === 'admin' && password === '123456') {
        return send(res, { code: 200, token: 'mock-token', data: null })
      }
      send(res, { code: 400, msg: 'mock 账号：admin / 123456（验证码随便填）', data: null })
    })
    return
  }
  if (path === '/api/v1/getinfo') return send(res, userInfo)
  if (path === '/api/v1/menurole') return send(res, menuTree)
  if (path === '/api/v1/configKey/') return send(res, { code: 200, data: { configValue: 'Init@123' }})
  if (path.startsWith('/api/v1/set-config')) {
    return send(res, req.method === 'PUT'
      ? { code: 200, msg: '更新成功', data: null }
      : { code: 200, data: { sys_app_name: 'AI 供应商系统（Mock）', sys_app_logo: '', sys_user_initPassword: 'Init@123', sys_index_skinName: 'skin-blue' }})
  }
  if (path.startsWith('/api/v1/nasub/board')) return send(res, boardPackage)
  if (path === '/api/v1/nasub/channel-groups') return send(res, { code: 200, data: channelGroups })
  if (/^\/api\/v1\/nasub\/channel-groups\/\d+\/status$/.test(path)) {
    return send(res, { code: 200, msg: 'mock：已启停', data: null })
  }
  if (path === '/api/v1/nasub/type-models') return send(res, { code: 200, data: [] })
  // 停用影响面：分组 4 名下没有在跑渠道（弹窗的「无需级联」形态），其余有
  if (/^\/api\/v1\/nasub\/disable-impact\/.+\/\d+$/.test(path)) {
    const id = Number(path.slice(path.lastIndexOf('/') + 1))
    return send(res, { code: 200, data: id === 4
      ? { channels: 0, pools: 0, supplies: 0, owners: 0, managed: 0 }
      : { channels: 12, pools: 3, supplies: 2, owners: 4, managed: 1 }})
  }
  if (/^\/api\/v1\/nasub\/disable-cascade\/.+\/\d+$/.test(path)) {
    return send(res, { code: 200, data: { channels: 12, pools: 3, supplies: 2 }})
  }
  if (path.startsWith('/api/v1/nasub/supplies')) {
    return send(res, { code: 200, data: { list: lostBatches, count: lostBatches.length }})
  }
  if (path === '/api/v1/nasub/channels/lost-sync') {
    return send(res, { code: 200, data: { list: lostRows, count: lostRows.length }})
  }
  if (path.startsWith('/api/v1/nasub/channels/') && /\/(reassert|adopt-remote)$/.test(path)) {
    return send(res, { code: 200, msg: 'mock：已执行', data: null })
  }
  if (path.startsWith('/api/v1/nasub/channels')) {
    const supply = Number(url.searchParams.get('supply_id') || 42)
    const rows = channelRowsBySupply[supply] ?? channelRowsBySupply[42]
    return send(res, { code: 200, data: { list: rows, count: rows.length }})
  }
  // 其余 /api/v1/*：与 e2e 的 catch-all 同口径，别让任何页面等网络。
  if (path.startsWith('/api/v1/')) return send(res, { code: 200, data: {}})
  send(res, { code: 200, data: {}})
})

server.listen(PORT, () => {
  console.log(`nasub mock backend on http://localhost:${PORT} — 登录 admin / 123456 / 验证码 1234`)
})
