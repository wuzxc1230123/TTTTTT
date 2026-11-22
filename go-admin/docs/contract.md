# 公共契约面

> 本文写给**第三方应用作者**:你写一个装进本系统的业务模块,可以依赖什么、
> 怎么接进来、哪些约定不遵守会**不报错地出错**。
>
> 本仓贡献者的编码约定见根目录 `AGENTS.md`,设计取舍见 `docs/architecture.md`,
> 一个可运行的完整应用见 `example/app-order/`。

---

## 契约面在 core,不在本仓

应用不要依赖 `go-admin/common/actions` 这类宿主包。本系统的使用方式是
clone / fork:每个使用者拿到一整份代码然后**改它**——你依赖的是一个每个
使用者都不一样、随时在变的东西,没法测试自己的应用在别人改过的 fork 上
能不能编译。

更硬的一条:`go-admin` 这个 module path 没有点号,按 Go 的规则**不是合法的
可解析模块路径**(`go get go-admin/common/models` 直接报 malformed module
path)。想 import 就得写 `replace`,而非主模块的 replace 对使用者不生效。

契约面因此落在 **go-admin-core**:唯一一个大家都一样、有版本号、不会被
使用者随手改的东西。

## 承诺稳定的包

全部在 `github.com/go-admin-team/go-admin-core/v2` 下:

| 包 | 用途 |
|---|---|
| `sdk/contract/models` | `Model` / `ControlBy` / `ModelTime` / `ActiveRecord` / `BaseUser` / `Migration`、`sys_menu.menu_type` 枚举值 |
| `sdk/contract/dto` | `Pagination` / `MakeCondition` / `Paginate` / `OrderDest` / `ObjectById`、`Index` 与 `Control` 接口 |
| `sdk/contract/actions` | 数据权限设施:`DataPermission` / `Permission` / `PermissionAction` / `GetPermissionFromContext`、五个 `DataScope*` 常量 |
| `sdk/contract/migration` | `Registry` / `AppRegistrar` / `ForApp` / `SetVersion` / `GetFilename` |
| `sdk/contract/seed` | `MenuSpec` / `ApiSpec` / `Seeder` / `SeedMenus`——登记侧边栏与接口表 |
| `sdk/pkg` | `GetOrm(c)`:从请求上下文取数据库连接 |
| `sdk/api`、`sdk/service` | 可选的 Api / Service 基类 |
| `response` | `OK` / `Error` / `PageOK`:响应格式 |
| `jwtauth/user` | 从 token 取当前用户身份 |
| `sdk/runtime` | 中间件 key 常量与 `GetHandlerFunc`:复用宿主鉴权链 |

`sdk/contract/` 前缀的含义就是"**承诺对应用稳定**的那一面"。core 里 `sdk/`
下其它包是框架基础设施,**不要因为"都在 core 里"就当契约面依赖**。
"稳定"= 在 core 的 `v2.x` 内不做破坏性变更;准确语义以 core 仓库的
`docs/contract.md` 为准,本文写宿主这一侧。

宿主自己的 `common/models` 等契约类型是指向 core 的**类型别名**
(`type X = corepkg.X`),存量代码不用改——但**新应用不要 import 它们**。

## 契约面是三层

| 层 | 内容 | 判据 |
|---|---|---|
| **一 · 必须遵守** | 路由注册、从 context 取库、响应 shape、`ControlBy`/`ModelTime`、鉴权、数据权限、事务范式 | 不遵守 → **不报错,行为悄悄不对** |
| **二 · 可选便利** | `api.Api`、`service.Service`、CRUD Action、`MakeCondition` | 用不用都对 |
| **三 · 今天空白** | 应用间调用、领域事件、缓存租户隔离 | **没有。别自己发明** |

框架不强制任何一层抽象,一个不用便利层的裸 handler 完全合法;第一层则是
不管用不用便利层都要遵守的,逐条附"不遵守会怎样"。

---

## 第一层:不遵守就静默出错

### 1. 路由注册

见下文「注册路由」。**不遵守会怎样**:注册表在启动钩子之后封闭,晚到的注册
被丢弃且只记一条 ERROR;包级 `AppRouters` 连这个都没有——append 永远"成功",
但永远不会执行,不出声。

### 2. 数据库连接从 context 取,不用全局变量

```go
db, err := pkg.GetOrm(c)          // 唯一正确的取法
```

连接按租户注册(`SetDbByTenant`)、按请求 host 挑选。把连接存进包级变量,
多租户部署下所有租户的读写落到一个库——不报错、数据串了才发现。
(注:本系统的 nasub 部署禁用多租户,但应用不该依赖"宿主恰好是单库"这一事实。)

### 3. 响应 shape

一律 `response.OK` / `response.Error` / `response.PageOK`,不要自己 `c.JSON`:

```jsonc
// 成功  {"requestId":"...","code":200,"data":{...}}
// 分页  data 里套 {"count":42,"pageIndex":1,"pageSize":10,"list":[...]}
// 失败  {"requestId":"...","code":500,"msg":"...","status":"error"}
```

**HTTP 状态码永远是 200**,业务码在 body 的 `code` 里。前端拦截器只读 body:
自己 `c.JSON` 的话 `code` 是 undefined,界面弹一条**空错误**,数据到不了页面;
列表更安静——形状对不上就是**一张空表,零报错**。

### 4. `ControlBy` 与 `ModelTime`

```go
type Order struct {
    models.Model      // Id
    models.ControlBy  // CreateBy / UpdateBy —— 数据权限的每条 SQL 都 join 在它上
    models.ModelTime  // CreatedAt / UpdatedAt / DeletedAt
}
func (Order) TableName() string { return "app_order" }   // 必须显式声明
```

- 嵌了 `ControlBy` 但忘了 `SetCreateBy(user.GetUserId(c))`:`create_by` 为 0,
  除"全部数据"外每档权限**查不到任何数据**,不报错
- `ModelTime` 的 `DeletedAt` 是毫秒时间戳(活行为 0)——用成可空的
  `gorm.DeletedAt`,gorm 按 `IS NULL` 过滤,**整张表一行查不出来**
- `TableName()` 忘写:GORM 配了 `SingularTable`,表名会是你没预料的那个

### 5. 鉴权:用宿主已注册的中间件

```go
jwtCheck, ok := sdk.Runtime.GetHandlerFunc(runtime.JwtTokenCheck)
if !ok { log.Fatal("JwtTokenCheck is not registered") }
roleCheck, _ := sdk.Runtime.GetHandlerFunc(runtime.RoleCheck)
permCheck, _ := sdk.Runtime.GetHandlerFunc(runtime.PermissionCheck)

g := v1.Group("/order").Use(jwtCheck).Use(roleCheck).Use(permCheck)
```

`GetHandlerFunc` 在"没注册"和"注册成了别的类型"两种情况下都返回 `ok=false`
而不 panic——**`ok` 必须自己判,判出来要大声失败**:一个跳过鉴权继续注册的
路由,就是一条静默的匿名可访问接口。宿主侧的 JWT 中间件是全局单例
(`common/middleware/auth.go` 的 `GetAuthMiddleware()`),三个 key 存的都是
绑定过的闭包,取回来即用。

**测鉴权别用 `admin` 账号**——`AuthCheckRole` 对 `rolekey == "admin"` 直接
放行,完全跳过 Casbin,拿 admin 压鉴权路径测不到东西。

### 6. 数据权限

两件事都要做:路由上挂中间件(上面的 `permCheck`),查询里组合 scope:

```go
p := actions.GetPermissionFromContext(c)
db.Scopes(actions.Permission(Order{}.TableName(), p)).Find(&list)
```

两种漏法方向相反,分清:

- **查询里忘了 `Permission()`** —— 全量可见,不报错不记日志。
  **本框架里最贵的一类静默失败**,那行 `Scopes(...)` 不是最佳实践,是契约
- **挂了中间件但查询没组合** 或上下文缺权限 —— 零值落到 fail-closed 分支,
  加 `1 = 0`,一行查不到。方向反了,至少看得见

五档之外的值 fail-closed;`3`/`4` 档在 `DeptId <= 0` 同样 fail-closed
(`dept_path` 一律 `/0/` 开头,`dept_id=0` 的 LIKE 会**命中全表**)。
往 `sys_role.data_scope` 写值先过 `IsValidDataScope`——非法值写入时不报错,
只在**每一次查询**里静默查空。

总开关 `application.enabledp` 默认 false:**默认配置下测不出数据权限的任何
行为**,验证前先打开。**不要自己重写那段 SQL**——20 行里埋着 JWT 私有键名、
三张表的 join、`dept_path` 编码、开关回落等 8 项内部知识,写错的方向是越权。

### 7. 事务范式

业务层事务一律闭包形式(GORM 处理提交/回滚/panic 回滚):

```go
err := db.Transaction(func(tx *gorm.DB) error {
    if err := tx.Create(&order).Error; err != nil { return err }
    return tx.Model(&stock).Where("qty >= ?", n).
        UpdateColumn("qty", gorm.Expr("qty - ?", n)).Error
})
```

**不要照抄手写 `Begin` / `defer` 的老写法**:panic 时 defer 只看 `err` 会
提交半截事务;sqlite 特判让事务整个不开;读全局驱动配置在多租户下是错的。
并发保护用**条件更新 + `RowsAffected`**,不要"先查后改":

```go
res := tx.Model(&Order{}).Where("id = ? AND status = ?", id, StatusPending).
    Update("status", StatusPaid)
if res.Error != nil { return res.Error }
if res.RowsAffected == 0 { return ErrAlreadyPaid }
```

---

## 第二层:可选便利

| 东西 | 在哪 | 是什么 |
|---|---|---|
| `api.Api` | core `sdk/api` | 链式糖:`MakeContext` / `Bind` / `MakeOrm` / `OK` / `PageOK` / `Error` |
| `service.Service` | core `sdk/service` | 装 `Orm` / `Log` / `Cache` 的结构体 |
| `MakeCondition` / `search` tag | core `sdk/contract/dto` | 把 DTO 上的 `search:"type:exact;column:name"` 翻成 WHERE |
| 通用 CRUD Action | 本仓 `common/actions` | 泛型 `Index` / `View` / `ViewAs` / `Create` / `Update` / `Delete`(旧五个已 Deprecated),**留在宿主,没有下沉** |

最后一行是有意的:CRUD Action 是最需要演进的东西,而 core 的每个导出都是
永久承诺。想用就把 `common/actions` 抄走改。`MakeCondition` 的方言从闭包里的
`db.Dialector.Name()` 读,必然是当前库的驱动,不需要设置任何东西。

## 第三层:今天没有的

| 能力 | 现状 |
|---|---|
| 应用间调用 | 零定义,只能 import 对方的包(循环依赖就回来了) |
| 领域事件 / EventBus | 无 |
| 缓存的租户隔离 | `service.Service` 有 `Cache` 字段,是否按租户隔离**未验证**,当没隔离写 |
| 生命周期钩子之外的时点 | 只有下文那四个 |

卡在这里的应用请在 issue 里说,那正是要的输入。

---

## 装一个应用要接两处线

后端**两处**,漏掉第二处是静默失败,两个都是空导入,作用只是让包的
`init()` 跑起来:

```go
// 1. 路由:cmd/api/<name>.go
import _ "github.com/acme/go-admin-app-order/router"

// 2. 迁移:cmd/migrate 的 import 块
import _ "github.com/acme/go-admin-app-order/migration"
```

**漏了迁移那处会怎样**:不报错,`migrate` 命令照常跑完打印成功,建表和种子
**就是不执行**,等第一个请求打过来才看到"表不存在"。`migrate --dry-run`
是确认接线的最快方式(只读,可对生产库跑)。

带界面的应用还有第三处,在前端仓库,见下一节。

## 前端:菜单 component 必须以 apps/ 开头

前端接线是 `go-admin-ui` 的 `apps.config.mjs` 加一条
`{ code, source }`,`scripts/sync-apps.mjs` 在 dev/build 前复制进
`src/apps/<code>/`。`stores/permission.ts` 的 `appPath()` **只认第一段是
`apps`** 的路径,其余一律去 `src/views/` 下找。

菜单种子里 `Component` 必须写 `apps/<code>/<相对路径>/index`,**不能**写
`/order/index`——后者会去找不存在的 `src/views/order/index.vue`,控制台报的
是 views 路径,和真实原因(漏 `apps/` 前缀)对不上,排查容易被带偏。
`source` 内容**原样**搬进 `src/apps/<code>/`,不自动插层——想要最短形式,
`source` 直接指到该页面模块的目录。

## 注册路由

写一个 `func()` 签名的 `InitRouter`,二选一接进来:

```go
// 方式一(历史写法,仍有效):宿主 cmd/api 里 append AppRouters —— 要求 import 宿主
AppRouters = append(AppRouters, router.InitRouter)

// 方式二(第三方应用只能走这条,推荐):不依赖宿主
sdk.Runtime.SetAppRouters(router.InitRouter)
```

方式二多拿两样:panic 护栏(你的 InitRouter panic 不掀桌,其余模块照常)、
失败分级(`SetAppRoutersWith(f, runtime.WithFatal())` 声明起不来就别启动)。
执行顺序:先包级 `AppRouters` 再 core 注册表,别依赖跨来源的相对顺序。

## 注册数据库迁移

框架迁移用 `SetVersion`;应用走 `ForApp`:

```go
func init() {
    _, fileName, _, _ := runtime.Caller(0)
    migration.ForApp("crm").SetVersion(migration.GetFilename(fileName), initCrmTables)
}

func initCrmTables(db *gorm.DB, version, appCode string) error {
    return db.Transaction(func(tx *gorm.DB) error {
        // ... schema / data changes ...
        return tx.Create(&models.Migration{Version: version, AppCode: appCode}).Error
    })
}
```

注册面(core `sdk/contract/migration`)是进程级包级注册表;执行面(读表、
排序、跑事务、`migrate` / `migrate status` 命令)留在宿主。五条必须知道:

1. **完成记录由迁移函数自己写**,且写在自己的事务里——"数据改完"和"标记
   完成"是同一个事务,不会改一半被记成成功
2. **`AppCode` 必须写进 `models.Migration`**——忘了写,你的迁移被记成框架的
3. **落库的 version 带前缀**:`ForApp("crm")` 注册 `1786800001000`,实际入库
   `crm-1786800001000`,函数收到的 `version` 参数已是带前缀值,照抄即可
4. **应用 code 一律小写**(`ForApp` 自己 lower);`core` 是保留字,传入即 panic
5. **文件名前 13 位必须是毫秒时间戳**(GetFilename 从这里取版本号)——不合规
   panic 并报出文件名,故意的:调用点全在 `init()` 里没有 error 可返回,
   另一条路是把文件名本身当版本号,那样这条迁移永远不会执行且无提示

顺序:同一应用内按版本号严格有序;跨应用不承诺,不要依赖。
`migrate status` / `--dry-run` / `--app crm` 三个命令随时可看,前两个纯只读。

## 菜单与接口种子

带界面的应用要往 `sys_api` / `sys_menu` / `sys_menu_api_rule` / casbin 四类
数据里写东西。**不需要知道表结构**,`sdk/contract/seed` 只描述"要什么":

```go
err := seed.SeedMenus(tx, "order", []seed.MenuSpec{
    {Code: "root", Kind: models.Directory, Title: "订单"},
    {Code: "list", Parent: "root", Kind: models.Menu, Title: "订单列表",
        Path: "/order", Component: "apps/order/index", ApiCodes: []string{"list"}},
}, []seed.ApiSpec{
    {Code: "list", Title: "订单列表", Path: "/api/v1/order", Method: "GET"},
})
```

`Component` 是最容易写错的字段(见上一节)。另两条:

- **`Sort` 上界 127**:`sys_menu.sort` 在 MySQL 建成 tinyint,越界值在 sqlite
  本地一路绿灯、真实安装 Error 1264 且**中断整场后续迁移**。仓库内的越界
  字面量 `menu-sort-overflow` 会扫,module cache 里的应用只有宿主 Seeder
  运行期校验兜底
- **菜单名由宿主合成**:前端 keep-alive 用菜单名做缓存键,两个应用都取
  `Code: "list"` 会撞缓存。Seeder 用 `PascalCase(appCode)+PascalCase(Code)`
  合成(`order`+`list` → `OrderList`)。菜单名不是你指定的;前端组件 `name`
  要对齐就按合成后的写

## 应用配置节

不要改宿主源码加配置。`sdk/config.RegisterExtend` 认领 `extend:` 下自己那节:

```go
var getOrderConfig = config.RegisterExtend[orderConfig]("order")   // init() 里调

func handler(c *gin.Context) {
    cfg := getOrderConfig()
}
```

每个 key 各自解码互不覆盖;**同一 key 注册两次立刻 panic**——注册期没有封闭
时刻可以拒绝迟到者,只能在注册那一刻大声报。配置热重载时解码进全新 `T` 再
原子换指针,请求路径读它不用加锁;唯一注意:**不要跨两次调用拼视图**——
同一个返回值上读两个字段是一致的,调两次各读一个、中间夹一次重载就不是。

## 硬约束:注册要赶在启动钩子之前

三个注册入口(`AppRouters` / `SetAppRouters` / `migration.ForApp`)都必须在
`cmd/api/server.go` 的 `runStartupHooks()` 之前调用完。`init()` 是最省事的
位置(Go 保证包级初始化单线程先于 `main()`),但**这条规则约束的是顺序,
不是写在哪个函数里**。判断注册窗口:

```go
if sdk.Runtime.AppRoutersSealed() { /* 已封闭 */ }
```

宿主侧三条补充:

1. core 注册表封闭后再调 `SetAppRouters` 被丢弃并记 ERROR;包级 `AppRouters`
   没有这个机制——这是继续推荐 `SetAppRouters` 的理由之一
2. **封闭是黏性的,而 `sdk.Runtime` 是包级单例**。测试触发启动钩子要换掉它
   再还原(`cmd/api/server_test.go` 的 `freshRuntime`),否则同二进制里后面
   的测试静默丢注册
3. 迁移调度循环是宿主的东西,迁移注册同样要赶在它跑起来之前(实践上 `init()`)

## 生命周期挂载点

四个时点,契约在 core(`docs/contract.md` 的 Life-cycle phases),这里只写
本仓落在哪:

| 阶段 | 位置 | 此时可用 |
|---|---|---|
| `AfterResource` | bootstrap 跑完 database/storage Setup 后 | 配置、库、缓存、队列 |
| `BeforeRouter` | `initRouter()` 之前 | 以上,引擎尚未构建 |
| `AfterListen` | `net.Listen` 返回后 | 全部,端口**已绑定**(≠ Serve 已进 accept 循环) |
| `BeforeExit` | `srv.Shutdown` 返回后 | 全部,正在被拆掉 |

`BeforeRouter` **不是** `SetBefore` 的注册表——后者由 `runStartupHooks()`
执行,在 `initRouter()` 之后,两个时点别混着写。

**`AfterResource` 会跑很多次**(每次配置热重载都重跑),回调要求"对同一资源
幂等"而不是"第二次什么都不做"。本仓队列消费者是样板
(`cmd/api/server.go` 的 `attachQueueConsumers`):热更新重建队列适配器后
必须重新注册消费者(否则日志停写且不出声),但同一适配器不能注册两次
(否则每条消息两个消费者)。**身份不能从访问器取**——`GetQueueAdapter()`
每次新造包装,比较两次返回永远不等;要在创建资源的地方记身份
(`common/storage.QueueGeneration()`)。

**注册消费者要赶在队列启动之前**,尤其配了 redis 的部署:legacy 适配器的
`Register` 无返回值,启动后再注册的错误只能进 slog,之后**每一次投递**都被
redis 以无 handler 拒绝——登录日志、操作日志一条不落库,同时每个请求刷错误。
默认 memory 后端不在乎顺序,所以这个缺陷只在 redis 部署上发作。

**`BeforeExit` 反序执行,预算约束的是等待不是工作**:预算用尽时停止等待并
返回,不检查取消的回调会一直跑到进程退出——Go 没法取消一个不检查取消的函数。

## 安全边界:装一个应用等于信任它

第三方应用在**宿主进程内**运行,与宿主同权限,持有裸 `*gorm.DB`——绕开
Seeder 直写 `sys_menu` / `casbin_rule` 永远做得到,类型系统和框架都拦不住。
不碰 casbin 也有间接路径:把菜单 `ApiCodes` 关联到别人的接口,等管理员授权。
所以:**装一个应用,等于信任它**(与 `import _` 一个 Go 库同一量级)。按信任
Go 依赖的标准审应用:看源码、钉版本、认作者。

## 边界由 CI 守着

`tools/checksilent` 两条盯契约面的检查,`make checksilent` 在 CI 跑:

| 检查 | 盯的是 |
|---|---|
| `contract-import-boundary` | `common/`、`core/` 不得 import `app/`——否则删掉 `app/admin` 的 fork 编译不了它被告知可依赖的那一面 |
| `contract-shim-alias` | 从 core 契约包声明出来的类型必须是**别名**(`type X = pkg.Y`)。`type X pkg.Y` 只拿走底层结构、**丢掉整个方法集**,且不一定在本仓编译失败——到第三方应用或 fork 里才炸,那里没人看着 |

测试文件同样算——删掉 `app/admin` 的 fork 也应能跑 `go test ./...`。
两条工具只扫仓库树,module cache 里的第三方应用看不到:它保的是这个仓库
和它的 fork,不是你的应用。
