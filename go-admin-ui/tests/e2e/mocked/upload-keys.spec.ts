import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { json } from './support/crud'

/**
 * 上传密钥页（供应商工作台「渠道 · 上传密钥」，v2 从简版，纯上传面）：
 * 菜单树给供应商挂「渠道 → 上传密钥」；单列表单 = 单个/批量 Tab + 分类
 * 卡片（扁平一级 = 目录行本身，候选来自工作台 GET /nasub/upload-options，
 * 服务端只回接得了单的分类）+ 标签（分组不展示——上游分组是推送规则的
 * 运营概念）+ 密钥框（类型格式说明 + 专属占位）+ 高级选项（模型范围默认
 * 全部、点此自定义出全选/搜索/已选清单）。批量提交走 POST /nasub/keys，
 * 回执弹窗按异步口径说话；提交的推进现状在密钥管理页。
 */

const supplierMenuTree = {
  code: 200,
  data: [
    {
      path: '/nasub-channel',
      component: 'Layout',
      visible: '0',
      menuName: 'NaSubChannelDir',
      title: '渠道',
      icon: 'swap',
      noCache: false,
      children: [
        {
          path: '/nasub/portal/upload-keys',
          component: '/nasub/portal/upload-keys/index',
          visible: '0',
          menuName: 'NaSubPortalUploadKeys',
          title: '上传密钥',
          icon: 'key',
          noCache: false,
          children: null
        }
      ]
    }
  ]
}

// 上号选项（工作台自己的门）：服务端只回接得了单的分类，前端不再过滤
const uploadOptions = [
  {
    value: 'anthropic', name: 'Anthropic', typeCode: 14,
    groups: ['vip'], models: ['claude-opus-4-5', 'claude-sonnet-4']
  },
  { value: 'openai', name: 'OpenAI', typeCode: 1, groups: [], models: [] }
]

test.describe('the upload keys page', () => {
  test('renders the form for the supplier menu, submits a batch, and shows the async receipt', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    // 具体路由后注册，压过 installApiMocks 的兜底（Playwright 逆序匹配）
    await page.route('**/api/v1/menurole*', async route => {
      await route.fulfill(json(supplierMenuTree))
    })
    await page.route('**/api/v1/nasub/upload-options*', async route => {
      await route.fulfill(json({ code: 200, msg: 'ok', data: uploadOptions }))
    })
    const uploads: string[] = []
    await page.route('**/api/v1/nasub/keys*', async route => {
      uploads.push(route.request().postData() ?? '')
      await route.fulfill(json({ code: 200, msg: 'ok', data: {
        label: 'auto-20261209-120000-ab12', replayed: false, keyCount: 2, tasks: 2,
        matches: [{ siteId: 1, siteName: '主站', group: 'vip', split: 1, models: 3, keys: 2 }],
        skipped: [{ siteId: 2, siteName: '备用站', reason: '推送规则未启用' }]
      }}))
    })

    await page.goto('/#/nasub/portal/upload-keys')
    await page.waitForSelector('.upload-keys-panel')

    // 侧边栏挂出「渠道 → 上传密钥」（menubar = 顶层；inline 是展开的子菜单）
    const menu = page.getByRole('menubar')
    await expect(menu).toContainText('渠道')
    await expect(menu).toContainText('上传密钥')

    // 表单：标签 + 分类卡片（候选来自 /upload-options，全部可用）+ 顶部 Tab
    const panel = page.locator('.upload-keys-panel')
    await expect(panel).toContainText('标签')
    await expect(panel.locator('.category-select')).toContainText('Anthropic')

    // 上传模板：选中分类（anthropic）给出类型格式说明框与 sk-ant 专属占位
    // （密钥框按可访问名定位）
    const keyBox = panel.getByRole('textbox', { name: '密钥' })
    await expect(panel.locator('.template-alert')).toContainText('sk-ant-')
    await expect(keyBox).toHaveAttribute('placeholder', 'sk-ant-xxx')

    // 高级选项直显不折叠，提交前显式选择模型。一屏口径：页面无纵向滚动
    // 条，提交按钮常驻视口内（不用下滑）。模型下拉点组件根（占位层盖在
    // 输入框上，点根元素才能开浮层）。
    const models = panel.locator('.models-select')
    await expect(models).toBeVisible()
    expect(await page.evaluate(() =>
      document.documentElement.scrollHeight <= document.documentElement.clientHeight)).toBe(true)
    await expect(panel.getByRole('button', { name: '单个提交' })).toBeInViewport()
    await models.click()
    await page.getByRole('option', { name: 'claude-opus-4-5' }).click()
    await page.getByRole('option', { name: 'claude-sonnet-4' }).click()
    await page.keyboard.press('Escape')

    // 分组不在页面展示（上游分组 = 推送规则的运营概念），表单只有标签
    await expect(panel).not.toContainText('全部接收分组')
    await expect(panel).not.toContainText('最近上传')

    // 批量提交：两行密钥（单个/批量分段控件在密钥栏头部——radio 输入被
    // label 内层盖住，点可见的 label 文本切档）
    await panel.locator('.mode-toggle').getByText('批量上传').click()
    await keyBox.fill('sk-aaa\nsk-bbb\n')
    await expect(panel).toContainText('已识别 2 把密钥')
    await panel.locator('button', { hasText: '批量提交' }).click()

    // 回执：受理口径 + 命中站点 + 被排除原因 + 异步说明
    const dialog = page.locator('.el-dialog', { hasText: '已受理' })
    await expect(dialog).toBeVisible()
    await expect(dialog).toContainText('auto-20261209-120000-ab12')
    await expect(dialog).toContainText('主站')
    await expect(dialog).toContainText('推送规则未启用')
    await expect(dialog).toContainText('推送异步进行')
    // el-button 会在两个汉字间插空格：「确 定」
    await dialog.getByRole('button', { name: /确\s*定/ }).click()
    await expect(dialog).not.toBeVisible()

    // 载荷：批量模式整段文本上送，自定义模型清单随行、不带分组，速率保护
    // 默认关（tpm/rpm 0 = 不限）；成功后输入框清空
    expect(uploads).toHaveLength(1)
    const payload = JSON.parse(uploads[0])
    expect(payload.channelType).toBe('anthropic')
    expect(payload.mode).toBe('batch')
    expect(payload.key).toBe('sk-aaa\nsk-bbb\n')
    expect(payload.group).toBeUndefined()
    expect(payload.models).toEqual(['claude-opus-4-5', 'claude-sonnet-4'])
    expect(payload.tpm).toBe(0)
    expect(payload.rpm).toBe(0)
    expect(payload.requestId).toBeTruthy()
    await expect(keyBox).toHaveValue('')
  })

  test('the vertex category also fits one screen: region dropdown defaults to global, no scrollbar anywhere', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    await page.route('**/api/v1/menurole*', async route => {
      await route.fulfill(json(supplierMenuTree))
    })
    await page.route('**/api/v1/nasub/upload-options*', async route => {
      await route.fulfill(json({ code: 200, msg: 'ok', data: [
        {
          value: 'vertexai', name: 'Vertex AI Gemini', typeCode: 41,
          groups: ['vip'], models: ['gemini-2.0-flash', 'gemini-2.5-pro']
        }
      ] }))
    })

    await page.goto('/#/nasub/portal/upload-keys')
    await page.waitForSelector('.upload-keys-panel')
    const panel = page.locator('.upload-keys-panel')

    // Vertex 分类是表单最高形态：格式说明 + 文件热区 + 部署地区全出
    await expect(panel.locator('.template-alert')).toContainText('Gemini')
    await expect(panel.locator('.dropzone')).toBeVisible()
    await expect(panel.locator('.region-edit')).toBeVisible()

    // 部署地区下拉：默认值 global
    await expect(panel.locator('.region-select')).toContainText('global')

    // 一屏口径（1280×720 也成立）：整页无纵向滚动条、两栏内容不溢出、
    // 提交按钮常驻视口内
    expect(await page.evaluate(() =>
      document.documentElement.scrollHeight <= document.documentElement.clientHeight)).toBe(true)
    expect(await page.evaluate(() =>
      [...document.querySelectorAll('.pane')].every(p => p.scrollHeight <= p.clientHeight + 1))).toBe(true)
    await expect(panel.getByRole('button', { name: '单个提交' })).toBeInViewport()
  })
})
