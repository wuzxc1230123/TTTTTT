/**
 * sys-config/set.vue -- the settings form, the only page left in this
 * directory since the parameter CRUD list was retired.
 */
export default {
  set: {
    // ── Sidebar ───────────────────────────────────────────────────
    sidebarTitle: '系统配置',
    sidebarSub: '基础信息与外观设置',
    basic: '基础信息',
    basicSub: '名称、Logo、密码',
    appearance: '外观设置',
    appearanceSub: '皮肤与主题风格',

    // ── Basic information ─────────────────────────────────────────
    basicTitle: '系统基础信息',
    basicDesc: '配置系统名称、Logo 及用户默认密码',
    logoEmpty: '暂无 Logo',
    logoName: '系统 Logo',
    logoHint: '推荐 200×200，支持 JPG / PNG，大小不超过 2MB',
    upload: '上传图片',
    appName: '系统名称',
    appNamePlaceholder: '请输入系统名称',
    initPassword: '用户初始密码',
    initPasswordPlaceholder: '请输入初始密码',

    // ── Appearance ────────────────────────────────────────────────
    appearanceDesc: '调整皮肤样式与侧栏主题风格',
    skin: '皮肤样式',
    skinPlaceholder: '请选择皮肤样式',
    skinBlue: '蓝色',
    sideTheme: '侧栏主题',
    sideThemePlaceholder: '请选择侧栏主题',
    themeHint: '点击快速切换主题',
    themeDark: '深色主题',
    themeLight: '浅色主题',

    // ── Saving ────────────────────────────────────────────────────
    save: '保存设置',
    /**
     * Only reached when the server answers without a message of its own -- the
     * page still prefers `response.msg`, which is what it shows today.
     */
    saveOk: '保存成功',
    logoTooLarge: '文件大小超过 2MB',

    rules: {
      appName: '请输入系统名称',
      initPassword: '请输入初始密码'
    }
  }
}
