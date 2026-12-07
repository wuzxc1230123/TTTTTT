import common from './common'
import layout from './layout'
import profile from './profile'
import route from './route'
import components from './components'
import login from './login'
import dashboard from './dashboard'
import admin from './admin'
import composables from './composables'
import nasub from './nasub'
import menu from './menu'
import dict from './dict'

/**
 * The configured product name (sys_config.sys_app_name), keyed by the Chinese
 * it ships as. Same nature as menu/dict below: backend configuration text this
 * build knows, translated by exact match and left alone when it does not match
 * -- an operator who renamed the deployment sees their own name everywhere, in
 * every language. Read through translateAppName (lang/backend.ts).
 */
const brand = {
  'AI 供应商系统': 'AI Supplier System'
}

/**
 * English.
 *
 * Unlike zh-CN this does carry menu and dict: those are the translations of
 * text the backend only ever sends in Chinese.
 */
export default { common, profile, layout, route, components, login, dashboard, admin, composables, menu, dict, brand, nasub }
