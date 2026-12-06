export default {
  roleName: 'Role Name',
  roleNamePlaceholder: 'Enter role name',
  // Not 'Permission Key', which is sys-menu's 权限标识: this one identifies the
  // role itself, and the two appear in the same product.
  roleKey: 'Role Key',
  roleKeyPlaceholder: 'Enter role key',
  status: 'Status',
  statusPlaceholder: 'Role status',

  roleId: 'ID',
  name: 'Name',
  sort: 'Order',

  addTitle: 'Add Role',
  editTitle: 'Edit Role',
  roleSort: 'Display Order',
  dataScope: 'Data Scope',
  dataScopePlaceholder: 'Select a data scope',
  /** The two scopes this product draws: every row, or only the holder's own. */
  dataScopes: {
    all: 'All data',
    self: 'Own records only'
  },
  menuPermission: 'Menu Permissions',
  remark: 'Remark',
  remarkPlaceholder: 'Enter content',
  treeLoading: 'Loading, please wait',
  adminNeedsNoMenus: 'The super administrator already holds every permission',

  enableConfirm: 'Enable role "{name}"?',
  disableConfirm: 'Disable role "{name}"?',
  enableOk: 'Enabled successfully',
  disableOk: 'Disabled successfully',

  exportFilename: 'Role Management',
  exportHeader: {
    roleId: 'Role ID',
    roleName: 'Role Name',
    roleKey: 'Role Key',
    roleSort: 'Display Order',
    status: 'Status',
    createdAt: 'Created At'
  },

  rules: {
    roleName: 'Role name is required',
    roleKey: 'Role key is required',
    roleSort: 'Display order is required',
    dataScope: 'Data scope is required'
  }
}
