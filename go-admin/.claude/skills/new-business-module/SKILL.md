---
name: new-business-module
description: Scaffold a new single-table CRUD business module end to end — migration, Actions-mode model/dto/router, and the sys_menu/sys_api/casbin seed data that makes it show up in the UI with working permissions. Use when the user wants to add a new business table/module to the backend, not for cross-table or non-CRUD business logic.
---

# 新增业务模块

给一张新的业务表配齐"能跑、能看见、能授权"的完整闭环:迁移 → 后端代码 →
菜单与权限种子数据。只适用于单表增删改查;跨表事务、外部调用、复杂校验超出
范围(见"何时不适用")。

开始前先读 `AGENTS.md`(分层边界、通用 Action 使用前提、命名规则)。
泛型 Action 的用法与类型约束参照 `common/actions/generic_test.go` 与
`generic_compile_test.go`;手写 Api+Service 的参照是 `app/admin/`
(sys_user / sys_role)。

## 何时不适用

业务超出单表 CRUD 时不要硬套——改成手写 Handler + Service,参照
`app/admin/apis/sys_role.go` 及其 Service,遵守 `AGENTS.md` 的分层约束
(Api 不碰 Orm,Service 不碰 `gin.Context`,一律用 `e.Orm`)。

## 步骤

### 1. 确认表结构

表名需符合命名规范:框架表 `sys_` 前缀、业务表自定义前缀 + 下划线
(nasub 用 `nasub_`)。核对字段是否已有 `created_at` / `updated_at` /
`deleted_at` 这类约定字段(由 `models.ModelTime` 提供)。

### 2. 写数据库迁移

放 `cmd/migrate/migration/version/` 目录(**不是** `version-local/`——后者在
`.gitignore` 中,提交时被忽略,`git status` 也看不到)。

- 文件名前 13 位是毫秒时间戳版本号
- 已执行过的迁移文件不可修改;修正一律新增迁移
- 包名为 `version`

### 3. 生成 model / dto / router 三个文件(Actions 模式)

不要手写 Api 与 Service。用 `common/actions` 的泛型 Action
(`actions.Index[Model, Search]()` 等),一个模块只需 model、dto、router
三个文件,写法照 `common/actions/generic_test.go` 的示例。

**关键正确性要求**:

- `TableName()` 必须显式声明——GORM 配了 `SingularTable`,不会自动推导
- 增改 DTO 写 `ToModel() (*Model, error)`;模型与 DTO 配错编译不过
- **不要写 `Generate()`**,也不要用旧的 `IndexAction` 等五个(已 Deprecated):
  旧写法在并发请求间复用实例,依赖 `Generate()` 返回副本,漏了就并发串数据;
  泛型 Action 每请求新建自己的值
- 完成后确认 `cmd/api/` 中已用 `_` 导入新包,否则路由不会被注册

### 4. 写菜单、接口与权限种子数据

这一步最容易被漏——代码能编译、接口能测通,但界面上看不到菜单、点了按钮
说没权限,往往就是漏了它。结构参照
`cmd/migrate/migration/version/1786700001000_demo_menu.go`——可运行、幂等
(upsert,重复跑不报错)的真实例子。

:::danger
**但不要照抄它的 import。** 那个文件的版本号排在软删除语义转换
(`1786700003000`)之前,用 `cmd/migrate/migration/models` 是安全的。

**新写的迁移版本号在转换之后,必须改用 `app/` 下的运行时模型**
(`app/admin/models.SysApi`、`SysMenu`),否则第一条 insert 就
`NOT NULL constraint failed`。`TestPostConversionMigrationsAvoidFrozenSeedModels`
会拦住这个错误。
:::

一个模块要在界面上可用,需要四类数据,缺一样都不行:

| 表 | 作用 |
|---|---|
| `sys_api` | 后端路由登记,Casbin 据此判定权限 |
| `sys_menu` | 侧边栏菜单(目录 `M`、菜单 `C`、按钮 `F`) |
| `sys_menu_api_rule` | 菜单与接口的多对多关联,角色保存时据此生成策略 |
| `casbin_rule` | 实际生效的权限策略(**不是** `sys_casbin_rule`,那张表的唯一索引在 MySQL 下超长,不要迁移它) |

必须核对的两处一致性——**错了不报错,只在界面上"看不到/点不动"**:

- `sys_menu.menu_name` 必须与前端组件的 `defineOptions({ name: 'XxxManage' })`
  一致,否则 keep-alive 缓存静默失效
- 按钮级 `sys_menu.permission`(格式 `模块:资源:操作`)必须与前端
  `v-permisaction="['模块:资源:操作']"` 完全一致,否则按钮权限判断静默失效

### 5. 收尾检查

| 检查项 | 出错后果 |
| --- | --- |
| 路由是否用泛型 Action 而非旧 `IndexAction` 等 | 旧写法靠 `Generate()` 返回副本,漏了并发串数据 |
| 是否使用 `e.Orm` 而非全局 DB | 多租户下拿到错误的数据库连接 |
| `TableName()` 是否显式声明 | GORM 不会自动推导 |
| 迁移文件是否放 `version/` | 放 `version-local/` 会被忽略,别人拉代码看不到 |
| `sys_menu.menu_name` 是否与前端组件 `name` 一致 | keep-alive 缓存静默失效 |
| `sys_menu.permission` 是否与前端 `v-permisaction` 一致 | 按钮权限静默失效 |

跑 `go run . migrate -c config/settings.yml` 验证迁移可执行,再
`go run . server -c config/settings.yml` 启动服务(本地 sqlite 形态用
`-tags sqlite3` + `settings.sqlite.yml`),用 admin 账号登录确认新菜单和
按钮权限都出现了。菜单排序注意 `sort` 上界 127(MySQL tinyint)。

前端页面还没生成的话,下一步用 go-admin-ui 仓库里的 `new-list-page` skill
——两边靠 `sys_menu.permission` / `v-permisaction` 这个字符串对齐。

> 不要把 `config/settings.yml` 的真实内容贴给 AI 工具——`database.source`
> 含数据库账号密码,`jwt.secret` 泄露后可伪造任意用户 token。
