# AGENTS.md — NaSub 前端

> 给 AI 编码工具与新贡献者的约定。**只写"不遵守就会出错"的规则**;依赖版本以
> `package.json` 为准,命令以其 `scripts` 为准,此处不复述,避免与代码脱节。
>
> 列表页参照物:`src/views/nasub/pools/index.vue`(标准形态)与
> `src/views/admin/sys-user/index.vue`(复杂形态);面板类参照
> `src/components/nasub/ChannelsPanel.vue`。本文与代码冲突时,以代码为准。

## 页面结构

业务页面用 `PageContainer` 包裹,列表部分交给 `ProTable`:

```vue
<template>
  <PageContainer>
    <ProTable :table="table" selection row-key="id">
      <template #search><!-- el-form-item --></template>
      <template #toolbar><!-- 操作按钮 --></template>
      <!-- el-table-column,照常写 -->
    </ProTable>
  </PageContainer>
</template>
```

`ProTable` 只接管重复的管道:搜索表单外壳、搜索/重置按钮、`el-table` 的
loading/data/selection/sort 绑定、分页。**列仍然写 `<el-table-column>`**,
Element Plus 的插槽能力一个都没少;其余属性透传给内部 `el-table`
(`border`、`max-height`、`actions-width` 等照常可用)。

搜索框**不要再写 `@keyup.enter`**——搜索按钮是 `native-type="submit"`,
回车已统一走表单提交;自己再加一遍,单文本框搜索栏会发两次请求。

### 卡片由 ProTable 画,PageContainer 不再包一层

`PageContainer` 的 `card` **默认 `false`**,只管页面留白。列表页的两张卡片
(上:搜索;下:工具栏+表格+分页)由 `ProTable` 自己画(`panels` 默认 true)。
表单页、控制台这类"整页一个面"的才写 `<PageContainer card>`。
对话框里的列表传 `:panels="false"`,否则卡片套盒。

### 搜索栏是栅格,超出一行的默认收起

列数按**面板实测宽度**取(≥1280 四列、≥750 三列、≥480 两列),不是窗口宽度。
按钮固定占第一行最后一格,所以三列时收起状态显示 2 个搜索项,多出的藏在
「展开」后面。

**`#search` 里的声明顺序从此有含义**:收起时保留的是**前面**几个——按重要性排。
**不要再写 `style="width: 160px"`**,控件会填满自己那一格。
日期区间这类一格装不下的,在 `el-form-item` 上加 `class="is-wide"` 占两格。

### 列宽:文字列一律 min-width,不要用 width

`width` 是刚性的,列宽预算超出容器时表格横向溢出,`fixed="right"` 的操作列会
**盖住**相邻列而不是滚过去——1280px 笔记本宽度上就会发生。只有选择框列、
固定控件列(状态开关)、`fixed` 操作列才用 `width`。

### 操作列

用 ProTable 的 `#actions` 插槽,不要自己写 `<el-table-column fixed="right">`——
插槽带上固定列必须的 `class-name`(否则单元格换行,和滚动区的行对不齐)。
**每行最多两个直接按钮**,其余进溢出菜单。

### 工具栏按钮层级

- 新增:`type="primary"`(页面主操作)
- 依赖选中的批量操作:次级按钮,删除加 `type="danger" plain`

**禁用态不要用填充按钮**——Element Plus 的禁用填充按钮看起来像渲染坏了或像
启用,次级按钮的禁用态一眼可辨。

### 时间列用 `<DateCell :value="row.createdAt" />`

完整时间戳列头需要约 141px,占掉文字列预算的四分之一,自己格式化会导致换行。

### 移动端:窄屏自动换卡片

768px 以下 ProTable 把表格换成卡片列表(可用 `card="false"` 关掉;
`card-breakpoint` 默认 768)。卡片各部分取自列的声明顺序:标题=第一个非主键列、
副标题=其后两列、徽章=`prop` 是 status/state 且有自定义渲染的列、左滑按钮=
`#actions`。所以**调整列顺序会改变移动端信息层级**。

两条规则都**只看 `prop` 不看 label**——label 随 i18n 语言变,按 label 匹配的
规则会在英文下静默失效。默认不合适时在列上标 `card-role`
(`title`/`badge`/`hidden`),标了就要维护,非必要不标。列的 `#default` 会被
卡片原样复用,但**自定义渲染里不要写死像素宽度**。

**组件 `name` 必须与后端菜单 `menu_name` 一致**——keep-alive 的 include 按
组件名匹配,不一致时缓存静默失效。`<script setup>` 里用
`defineOptions({ name: 'NaSubPools' })` 声明。

## 列表页用 composables,不写 mixin

`@/mixins/crud` 已删除。分页查询、搜索重置、多选、新增/修改、提交防重收敛到
`@/composables`:

```ts
const table = useTable<Product, ProductQuery>({
  api: listProduct,
  idKey: 'id',
  defaultQuery: () => ({ name: undefined, status: undefined })
})

const form = useForm<Product, number>({
  defaultModel: () => ({ id: undefined, name: undefined }),
  idKey: 'id',
  api: { get: getProduct, add: addProduct, update: updateProduct },
  onSuccess: () => table.getList()
})

const { remove } = useRemove({ api: delProduct, onSuccess: () => table.getList() })
```

- `useTable` 选项:`paginated: false`(整集合端点,如树)、`defaultSort`
  (同一值也传给 ProTable,否则手动排序会与默认键叠加成矛盾参数)、
  `immediate: false`(首取要等别的就绪)
- 导出用 `useExport`(`exportExcel({ header, fields, rows, filename })`),
  写出器动态载入,导出的是传入的行(当前页),不要自己 import 写出器
- **提交有防重**:`submit()` 飞行中直接返回 false;`useRemove` 自带确认框与
  错误提示,别自己写 `ElMessageBox.confirm` + 删除的组合
- **拦截器已报过错**:`utils/request.ts` 对非 200 直接 reject 并弹消息,
  `res.code === 200 ? ... : ...` 的 else 分支是死代码;`onError` 只恢复状态,
  不要重复弹
- `resetQuery()` 用工厂重建,不是 `resetFields()`——后者还原不了从搜索表单
  之外设进来的过滤条件(点树、下钻)
- `useTable` / `useForm` 返回 `reactive()`,模板直接 `table.loading`、
  `form.model.name`,不用 `.value` 不解构;`useRemove` / `useExport` /
  `useDict` 返回裸 ref 供解构。**判据:调用方属性访问就 reactive,解构就裸 ref**
- el-form 绑定用 **`:ref="form.bindFormRef"`**(带冒号的表达式);
  `ref="form.formRef"` 匹配不到会让校验被静默跳过
- composable 内置文案从语言包取且**取值发生在每次用到时**;页面覆盖"取一次
  就固定"的选项收 `MaybeRef`,传 `computed(() => t(...))`
- 字典用 `useDict('sys_normal_disable', ...)`(模块级缓存,同一字典全站一次)

## API 层

按模块放 `src/api/`,统一走 `@/utils/request`,函数名
`list{Resource}` / `get{Resource}` / `add{Resource}` / `update{Resource}` /
`del{Resource}`。api 模块写成 `.ts` 并带类型参数——这是 `useTable` / `useForm`
能推导类型的前提:

```ts
export function listUser(query: SysUserQuery & PageQuery) {
  return request<ApiResponse<PageResult<SysUser>>>({ url: '/api/v1/sys-user', method: 'get', params: query })
}
```

类型参数描述**信封**(`{ code, data, msg }`),拦截器返回的就是这层。
nasub 的 api 集中在 `src/api/nasub/index.ts`。

**上传文件必须传 `FormData`**——拦截器据此跳过 Content-Type,交浏览器写
boundary;手工设头文件会被序列化成 JSON 丢失。
**下载带鉴权的文件**(CSV 导出)用裸 axios + Bearer 拿 Blob——`window.open`
带不了 Authorization 头,参照 `src/api/nasub/index.ts` 的 `downloadLogs`。

## 权限

```vue
<el-button v-permisaction="['nasub:channels:add']">上号</el-button>
```

标识 `模块:资源:操作`,与后端 `sys_menu.permission` 完全一致,错了不报错、
按钮判断静默失效。角色级控制用 `v-permission="['admin']"`。

## 路由

页面路由由后端菜单动态生成(`src/stores/permission.ts`),前端只维护
`router/index.js` 的固定路由。**承载子路由的位置一律用 `RouterViewKeepAlive`**,
裸 `<router-view />` 渲染的页面不受 keep-alive 管辖。

打包应用(`apps.config.mjs`)的菜单 `component` 必须以 `apps/` 开头——
`appPath()` 只认第一段是 `apps` 的路径,其余去 `src/views/` 下找,写错会摔到
占位组件且日志误导排查方向。

## 多语言

**新代码不写中文字面量**。组件内 `$t('common.add')` 或 `useI18n()`;无组件实例
的地方(`utils/`、`composables/`)用 `import { i18n } from '@/lang'` +
`i18n.global.t(...)`。

- 语言包在 `src/lang/{语言}/`,目录结构与 `src/views/` 一一对应;nasub 文案
  在 `nasub.ts`(pools/users/channels/logs/settlements/settlementLog/templates/proof)
- 高频公共词先查 `common.ts`,有就复用;`pnpm check:i18n` 会把只用一次的
  公共词报成死键
- key 分层命名(`nasub.pools.name`),不要拿中文原文当 key
- **菜单和字典的文案不走 `t()`**(来自数据库,查不到回退原值是正常状态);
  `zh-CN` 下没有也不要加 `menu.ts` / `dict.ts`——那是给同一批文案造第二个源头
- 加语言:复制 `src/lang/en-US/` 改译文,`locales.ts` 的 `LOCALES` 加一行;
  目录与 LOCALES 必须同时改,有断言盯着
- 固定整站语言:构建期 `VUE_APP_LOCALE`(拼错的值构建直接失败);
  固定模式下不写 localStorage;跑 e2e 时别设它

## 全局可用

- 指令:`v-permisaction` `v-permission`
- 组件:`<BasicLayout>` `<AppPagination>` `<SvgIcon>` `<CodeEditor>`
  (前两个是存量旧写法,新页面用 `PageContainer` / `ProTable` 显式 import)
- Element Plus 图标全局注册,`<el-icon><User /></el-icon>` 直接用
- `this.$msgSuccess` 等挂在 globalProperties 上的只在 Options API 可用,
  `<script setup>` 改 import(`@/utils/message` 等)

## Vue 3 注意事项

新代码一律 `<script setup lang="ts">` + Composition API。Vue 2 写法在当前版本
无效:`slot-scope` → `#default`、`:visible.sync` → `v-model:visible`、
`@keyup.enter.native` → `@keyup.enter`、`this.$set` → 直接赋值、指令
`bind/inserted/unbind` → `beforeMount/mounted/unmounted`。
`el-tag` 的 `type` 只接受 `primary/success/info/warning/danger`,空字符串非法。

## nasub 专区

改 nasub 页面/组件前必知:

- **proof 流**:所有敏感写操作(池/模板/渠道保存、启停、折扣、改密钥、结算、
  冲销)先弹密码框,`issueProof({ purpose, password })` 换 60 秒一次性令牌,
  随请求头 `X-NaSub-Proof` 发送。现有 purpose:`pool.save` `template.save`
  `channel.save` `settlement.save`。**新增敏感操作时前端弹框 + 后端挂
  `RequireProof`,两边都要**
- **后台/门户共享面板**:`ChannelsPanel` / `LogsPanel` 通过 `admin` prop 区分
  (归属列、数据范围、操作集不同);`views/nasub/admin/*` 与 `views/nasub/portal/*`
  是薄壳入口,别在壳里写业务。数据范围由后端 scope 决定,前端不做权限裁剪
- **上号是异步的**:`addChannel` 落库即返回 ids,推送状态看 `push_state`
  (pending/pushing/done/failed/partial);ChannelsPanel 30 秒自动刷新,
  **任一弹窗打开或操作进行中要跳过**,照抄现有判断
- **禁用失败警示**存 localStorage(`nasub-disable-failed`),远端平台拒绝禁用时
  给持久提示,别随手清掉
- **号池↔模板联动**规则在 `channel-filter-options.ts` 的三个纯函数里,
  规则钉死在 `tests/unit/components/channel-filter-options.spec.ts`——改联动
  先改测试
- 渠道类型目录在 `src/constants/nasubChannelTypes.ts`(含 deprecated 标记),
  上号表单按类型出的动态字段在 ChannelsPanel 的 `TYPE_FIELDS` 表
- **e2e 不覆盖 nasub 页面**(mock 的是框架页面);改完至少 `pnpm dev` 手过,
  跑 `pnpm test:ci`

## 图标

```vue
<svg-icon icon-class="add-db" />   <!-- src/icons/svg/ 下的文件名 -->
<i class="ri-home-line" />          <!-- Remix Icon 字体 -->
```

新增 SVG 后执行 `pnpm run svgo` 清理 `fill`,否则图标不跟随主题色。

## 提交规范

格式 `type(scope): 描述`(scope 是组件名/模块名/目录名,如 `feat(prot-table)`、
`fix(nasub)`)。一个提交只做一件事。

## 红线

- 不引入外部 CDN 资源——内网与离线部署是常见场景(唯一例外 Google Analytics,
  受 `VUE_APP_GA_ID` 开关控制且有单测守着)
- 不在业务代码写死后端地址,一律 `VUE_APP_BASE_API`
- 删除组件前确认零引用(文件路径、标签名、全局注册三处)
- 提交前跑 `pnpm run lint` 与 `pnpm run test:unit`;改 nasub 页面加跑手动回归
