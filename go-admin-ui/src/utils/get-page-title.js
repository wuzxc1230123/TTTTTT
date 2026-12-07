import storage from '@/utils/storage'
import { translateAppName } from '@/lang/backend'
import { i18n } from '@/lang'

export default function getPageTitle(pageTitle) {
  // 配置名按当前语言映射(已知默认名出映射表,运营改名则原样保留);
  // 无配置时退回 common.appName 这个消息,而不是硬编码的产品名。
  const app_info = storage.get('app_info')
  const title = translateAppName(app_info && app_info.sys_app_name) || i18n.global.t('common.appName')
  if (pageTitle) {
    return `${pageTitle} - ${title}`
  }
  return `${title}`
}
