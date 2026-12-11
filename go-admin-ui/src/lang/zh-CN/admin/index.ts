import sysUser from './sys-user'
import sysRole from './sys-role'
import sysMenu from './sys-menu'
import sysConfig from './sys-config'
import sysApi from './sys-api'
import operLog from './oper-log'

/**
 * The admin section, one module per page under src/views/admin.
 *
 * The file names match those directories -- sys-user.ts for sys-user/ -- so
 * where a page's text lives needs no decision. sys-config.ts carries the
 * settings form under `set`.
 */
export default {
  sysUser,
  sysRole,
  sysMenu,
  sysConfig,
  sysApi,
  operLog
}
