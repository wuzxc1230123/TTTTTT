export default {
  title: 'AI 供应商系统',

  /**
   * @type {boolean} true | false
   * @description Whether show the settings right-panel
   */
  showSettings: false,

  /**
   * 是否显示顶部导航
   * 注：Element Plus 2.14.0 水平 el-menu 有 calcSliceIndex/childNodes bug，暂关闭
   */
  topNav: false,

  /**
   * @type {boolean} true | false
   * @description Whether need tagsView
   *
   * 出厂关闭（与 showSettings 同口径）：多开页签是管理台老手的习惯，新用户
   * 看到的只是一条挤占首屏的横条。需要时在设置抽屉里打开——依赖标签栏的
   * e2e 用 fixtures.enableTagsView 走同款路由拦截翻回 true。
   */
  tagsView: false,

  /**
   * @type {boolean} true | false
   * @description Whether fix the header
   */
  fixedHeader: true,

  /**
   * @type {boolean} true | false
   * @description Whether show the logo in sidebar
   */
  sidebarLogo: true,

  /**
   * @type {string | array} 'production' | ['production', 'development']
   * @description Need show err logs component.
   * The default is only used in the production env
   * If you want to also use it in dev, you can pass ['production', 'development']
   */
  errorLog: 'production',

  /**
   * Sidebar surface: 'light' or 'dark', switched from the settings drawer.
   *
   * Light is the default (2026-12-11 全局去深色改版): the whole shell now
   * speaks the vibrant light palette -- the rail is a white surface with a
   * brand-tinted active item, matching the light login and dashboard hero.
   * The dark rail remains one switch away in the drawer for anyone who
   * wants the old navy chrome back.
   */
  themeStyle: 'light'

  /**
   * Light and dark are NOT set here.
   *
   * The colour scheme is seeded from localStorage by the store, because a
   * snippet in index.html has already painted the page from that same value
   * before any of this module loads -- a default here would only be able to
   * disagree with what is on screen. src/utils/color-scheme.ts owns it, and
   * its own default is 'system'.
   */
}
