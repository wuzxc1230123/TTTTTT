import { createApp } from 'vue'

import 'normalize.css/normalize.css' // a modern alternative to CSS resets

// Element Plus 按需引入:el-* 组件与样式由 vite.config 的 ElementPlusResolver
// 在编译期注入,这里只保留模板解析器看不见的三样全局物——
// 暗色变量(整站级)、v-loading 指令、以及 ElMessage/ElMessageBox 这类命令式
// API 的样式(它们在 request.ts/message.ts 里直接 import,不经任何模板)。
// Element Plus keys dark mode off a `dark` class on <html>; this file supplies
// the variable overrides. src/styles/tokens.css then points those variables at
// the design tokens, so both themes resolve from one source.
import 'element-plus/theme-chalk/dark/css-vars.css'
import { ElLoadingDirective } from 'element-plus'
import 'element-plus/es/components/loading/style/css'
import 'element-plus/es/components/message/style/css'
import 'element-plus/es/components/message-box/style/css'

// Loaded before the project's own styles so both can build on the tokens
import '@/styles/tokens.css'
import '@/styles/index.scss' // global css
import '@/styles/admin.scss'
// Loaded last so utility classes sit after the project's own styles.
// See the file header for why preflight is excluded.
import '@/styles/tailwind.css'

// remixicon 子集:仅打包模板里实际出现的 9 个类,全量 CSS(约 110KB raw/2000+
// 个类)不再进首屏。新增图标时在子集里补一行——见文件头说明。
import '@/styles/remixicon-subset.css'

import { i18n, setupI18n } from '@/lang'

import App from './App'
import pinia from './stores'
import router from './router'
import permission from './directive/permission'

import { getItems, setItems } from '@/api/table'
import { getConfigKey } from '@/api/admin/sys-config'
import { parseTime, resetForm, selectDictLabel, /* download,*/ selectItemsLabel } from '@/utils/costum'
import { msgSuccess, msgError, msgInfo } from '@/utils/message'
import { setupErrorHandler } from '@/utils/error-log' // error log

import SvgIcon from './icons' // icon
import './permission' // permission control

// import Viser from 'viser-vue'
// Note: viser-vue 不支持 Vue 3，需要后续处理

import * as filters from './filters' // global filters

import Pagination from '@/components/Pagination'
import BasicLayout from '@/layout/BasicLayout'

console.info('AI 供应商系统')

// 创建 Vue 应用实例
const app = createApp(App)

// 全局方法挂载（$前缀版本 + 无前缀版本同时注册，兼容历史代码）
// Message helpers now live in @/utils/message; this only registers them.
// New code should import them directly instead.
const globalMethods = {
  getItems, setItems, getConfigKey,
  parseTime, resetForm, selectDictLabel, selectItemsLabel,
  msgSuccess, msgError, msgInfo
}

Object.entries(globalMethods).forEach(([key, fn]) => {
  app.config.globalProperties[key] = fn // this.getItems(...)
  app.config.globalProperties['$' + key] = fn // this.$getItems(...)
})

// 全局过滤器改为全局方法
app.config.globalProperties.$filters = filters

// 全局组件注册（Pagination 同时注册两个名称兼容历史模板）
app.component('AppPagination', Pagination)
app.component('Pagination', Pagination)
app.component('BasicLayout', BasicLayout)
app.component('SvgIcon', SvgIcon)

// v-loading 指令:按需引入后不再随 app.use(ElementPlus) 全量注册,手工补上。
// 除此之外项目没有用别的 EP 指令(v-infinite-scroll / v-popover)。
app.directive('loading', ElLoadingDirective)

// 注册插件
app.use(pinia)
app.use(router)
app.use(permission)
app.use(i18n)
// Element Plus 的 locale 与 size 都由 App.vue 的 <el-config-provider> 反应式
// 下发——插件方式只读一次选项,语言切换与尺寸调整都会被钉死在启动那一刻。
// size 的兜底归一化在 App.vue:历史 cookie 里可能存着 ElementUI 时代的
// 'medium',EP v2 只认 large/default/small。

// 设置错误处理器
setupErrorHandler(app)

// 挂载应用
// Mounting waits for the language pack so the first paint is already in the
// right language. For zh-CN -- bundled into the entry -- this resolves on the
// next microtask; only a visitor whose language has to be fetched waits on a
// request, and they would otherwise see a frame of Chinese.
setupI18n().finally(() => {
  app.mount('#app')

  // 应用挂载完成后淡出首屏加载层，动画结束再从 DOM 移除
  const loader = document.getElementById('loader-wrapper')
  if (loader) {
    document.body.classList.add('loaded')
    setTimeout(() => loader.remove(), 500)
  }
})
