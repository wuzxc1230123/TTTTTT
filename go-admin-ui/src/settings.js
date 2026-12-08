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
   * Dark is the default: the navy rail (--ga-navy) is the brand anchor -- it
   * reads as chrome, so the content cards stay the brightest plane and the
   * tech-blue accent lands on the few interactive things rather than being
   * spread over the biggest block of screen. The light rail is one switch
   * away in the drawer, and both are covered by
   * tests/e2e/mocked/sidebar-rail.spec.ts.
   */
  themeStyle: 'dark'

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
