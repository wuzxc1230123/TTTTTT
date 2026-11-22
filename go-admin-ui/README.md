# NaSub 前端(go-admin-ui)

号池渠道管理与结算系统的前端。框架层来自
[go-admin-ui](https://github.com/go-admin-team/go-admin-ui),
业务页面在 `src/views/nasub/` 与 `src/components/nasub/`。

## 技术栈

| 依赖 | 版本 |
|---|---|
| vue | ^3.5.41 |
| element-plus | ^2.14.4 |
| vue-router | ^4.6.4 |
| pinia | ^4.0.3 |
| vue-i18n | ^11.4.10 |
| vite | ^8.2.1 |
| typescript | ^6.0.3 |
| tailwindcss | ^4.3.3(无配置文件,经 @tailwindcss/vite) |
| vitest | ^4.1.11 |
| @playwright/test | ^1.62.1 |

包管理器 `pnpm@9.15.1`,要求 Node ≥22。版本以 `package.json` 为准。

## 页面

### 业务页(src/views/nasub/)

| 页面 | 组件名 | 内容 |
|---|---|---|
| `pools/` | NaSubPools | 号池管理:列表/新建/编辑/连通性分步测试/启停(proof) |
| `templates/` | NaSubTemplates | 模板管理:按渠道类型分组下拉、动态配置、折扣 |
| `users/` | NaSubUsers | 供应商管理:一步建号、两步登记结账(渠道多选→确认)、结账记录/冲销/对账单导出 |
| `settlement-log/` | NaSubSettlementLog | 跨供应商结账日志,行展开渠道明细,窗口净额合计 |
| `settlements/` | NaSubSettlements | 供应商工作台:自己的对账汇总卡 + 结账流水 |
| `admin/channels/` `portal/channels/` | NaSubAdminChannels / NaSubPortalChannels | 渠道管理后台/门户入口(薄壳,共享 ChannelsPanel) |
| `admin/logs/` `portal/logs/` | NaSubAdminLogs / NaSubPortalLogs | 使用日志后台/门户入口(薄壳,共享 LogsPanel) |

### 系统页(src/views/admin/ 等)

用户、角色、菜单、接口、字典、参数、操作/登录日志、仪表盘、个人中心——框架自带。

### nasub 组件(src/components/nasub/)

| 组件 | 用途 |
|---|---|
| `ChannelsPanel.vue` | 渠道面板(`admin` prop 区分后台/门户):消耗汇总、上号表单(按类型动态字段)、推送状态、折扣/改密钥/测试/看日志,30 秒自动刷新 |
| `LogsPanel.vue` | 使用日志面板:仿 new-api 日志表,双行单元格,降级号池警告 |
| `ChannelTestDialog.vue` | 按模型逐个/批量测试(并发 5,可停止) |
| `ChannelLogsDialog.vue` | 单渠道日志弹窗 + 整范围 CSV 导出 |
| `channel-filter-options.ts` | 号池↔模板联动纯函数(规则钉死在单测) |
| `logs-format.ts` | 日志单元格共享格式化 |
| `src/constants/nasubChannelTypes.ts` | new-api 渠道类型目录 |

API 层集中在 `src/api/nasub/index.ts`(约 40 个函数,全部带类型)。

## 开发

```bash
pnpm install
pnpm dev            # :9527,浏览器直连 VUE_APP_BASE_API(http://localhost:8000),无代理,依赖后端 CORS
pnpm build:prod     # 产出 dist/(同源相对路径)
pnpm preview
```

### 环境变量(.env.development / .env.production / .env.staging)

| 变量 | 说明 |
|---|---|
| `VUE_APP_BASE_API` | 后端地址;开发为绝对地址,生产为空(同源) |
| `VUE_APP_LOCALE` | 固定整站语言(空 = 跟随访客);拼错的值会让构建直接失败 |
| `VUE_APP_GA_ID` | Google Analytics,留空则产物中不出现任何引用 |
| `VUE_APP_ICP` | 备案号 |

## 校验与测试

```bash
pnpm lint          # eslint(src tests)
pnpm type-check    # vue-tsc --noEmit
pnpm test:unit     # vitest
pnpm check:api     # 对照 ../go-admin 校验前端字段/查询键(api 契约)
pnpm check:i18n    # 语言包键对照后端种子数据
pnpm test:ci       # 以上全量(lint + type-check + unit + check:api + check:i18n)
pnpm e2e           # Playwright(mocked 项目,网络层 mock)
```

`check:api` 通过环境变量 `GO_ADMIN_PATH`(默认 `../go-admin`)定位后端仓库。

注意:**nasub 页面目前没有 e2e 覆盖**(e2e mock 的是框架页面),nasub 相关单测
只有 `tests/unit/components/channel-filter-options.spec.ts`;改 nasub 页面后
至少手动过一遍 `pnpm dev` 流程。

## 多语言

语言包在 `src/lang/{zh-CN,en-US}/`,目录结构与 `src/views/` 对应;nasub 文案在
`nasub.ts`(顶层分组:pools/users/channels/logs/settlements/settlementLog/templates/proof)。
en-US 与 zh-CN 键一一镜像,由 `tests/unit/lang/parity.spec.ts` 守着。
菜单/字典文案来自数据库,不走 `t()`。详见 [AGENTS.md](AGENTS.md)。

## 约定

页面写法(`PageContainer` + `ProTable` + composables)、列宽、操作列、移动端卡片、
proof 流程等硬约定见 [AGENTS.md](AGENTS.md)——给人与 AI 编码工具,违反其中多数
条目不会报错,只会静默出问题。

## 许可

MIT(随上游 go-admin-ui),后端侧声明见 `../go-admin/LICENSE.md`。
