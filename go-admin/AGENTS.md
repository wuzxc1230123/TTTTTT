# AGENTS.md — NaSub 后端

> 给 AI 编码工具与新贡献者的约定。**只写"不遵守就会出错"的规则**;技术栈版本以
> `go.mod` 为准,命令以 `Makefile` 为准,此处不复述,避免与代码脱节。
>
> 手写 Api + Service 的完整参照是 **`app/admin/`**(sys_user / sys_role / sys_menu);
> 通用 CRUD Action 的用法与类型约束见 **`common/actions/`** 及其测试。
> 本文与代码冲突时,以代码为准。

## 分层

```
Router  →  Api      →  Service      →  Model
路由注册    参数绑定      业务逻辑         GORM 结构体
中间件链    调用 Service  操作数据库       TableName()
```

对应目录:`app/{模块}/router|apis|service|models`,DTO 位于 `service/dto`。

**不可跨层**:Api 不直接操作 `Orm`,Service 不接触 `gin.Context`。

## 单表 CRUD:优先通用 Action

单表增删改查**不要手写 Api 与 Service**。`common/actions` 的泛型 Action
覆盖参数绑定、数据权限过滤、操作人注入、分页与错误响应:

```go
r := v1.Group("/example-items").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole())
{
    r.GET("",     actions.PermissionAction(), actions.Index[models.ExampleItem, dto.ExampleItemSearch]())
    r.GET("/:id", actions.PermissionAction(), actions.View[models.ExampleItem, dto.ExampleItemById]())
    r.POST("",    actions.Create[models.ExampleItem, dto.ExampleItemControl]())
    r.PUT("/:id", actions.PermissionAction(), actions.Update[models.ExampleItem, dto.ExampleItemControl]())
    r.DELETE("",  actions.PermissionAction(), actions.Delete[models.ExampleItem, dto.ExampleItemById]())
}
```

这样一个模块只需 **model + dto + router** 三个文件。类型参数就是约束,写错了
编译不过:

- Model 需有 `TableName` / `GetId`,并内嵌 `models.ControlBy`(提供 `SetCreateBy` / `SetUpdateBy`)
- 列表 DTO:`Bind`、`GetNeedSearch`,内嵌 `dto.Pagination`
- 增改 DTO:`Bind` 与 `ToModel() (*Model, error)`——配错模型编译不过
- 详情/删除 DTO 内嵌 `dto.ObjectById` 即可继承 `Bind` 与 `GetId`
- 详情要返回与模型不同的结构时用 `ViewAs[Model, ById, Response]()`
- **不需要 `Generate()`**:每个请求都新建自己的值,不存在跨请求共享的实例

旧的 `IndexAction` 等五个仍可用,已标 Deprecated。它们在并发请求间复用注册时
传入的实例,依赖「所有 `Generate()` 必须返回副本」这条约定——仍在用旧写法的
模块要继续遵守它。

仅当业务超出单表 CRUD(跨表事务、外部调用、复杂校验)时才手写 Api 与
Service——本仓的 `app/nasub/` 全部是手写,照它的结构写。

## Api 层(手写时)

结构体嵌入 `api.Api`,链式初始化后**必须检查 `Errors`**:

```go
func (e SysRole) GetPage(c *gin.Context) {
    s := service.SysRole{}
    req := dto.SysRolePageReq{}
    err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Form).MakeService(&s.Service).Errors
    if err != nil {
        e.Logger.Error(err)
        e.Error(500, err, err.Error())
        return
    }
    // ... 调用 s.GetPage(...)
    e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "查询成功")
}
```

响应一律走 `e.OK` / `e.PageOK` / `e.Error`,不要自行 `c.JSON`。
nasub 的 handler 另有统一错误分类(ValidationError→400、UpstreamError→502、
其余→500),见 `app/nasub/apis/nasub_err.go`。

## Service 层(手写时)

结构体嵌入 `service.Service`(持有 `Orm` 与 `Log`)。查询通过 Scopes 组合:

```go
err = e.Orm.Model(&data).Scopes(
    cDto.MakeCondition(c.GetNeedSearch()),          // 由 search tag 生成 WHERE
    cDto.Paginate(c.GetPageSize(), c.GetPageIndex()),
    actions.Permission(data.TableName(), p),        // 数据权限,列表/详情必须带
).Find(list).Limit(-1).Offset(-1).Count(count).Error
```

**遗漏 `actions.Permission` 会使数据权限配置静默失效**——这是最容易出的错。

错误一律 `return err` 向上传递,日志用 `e.Log.Errorf`,不使用 `panic`。

## DTO

搜索条件由 tag 声明,`MakeCondition` 据此拼 SQL:

```go
type SysRolePageReq struct {
    dto.Pagination `search:"-"`
    RoleName string `form:"roleName" search:"type:contains;column:role_name;table:sys_role"`
}
func (m *SysRolePageReq) GetNeedSearch() interface{} { return *m }
```

`type` 可选:`exact` `iexact` `contains` `gt` `gte` `lt` `lte` `order` `left`(联表)。

## Model

```go
type SysRole struct {
    RoleId int `gorm:"primaryKey;autoIncrement" json:"roleId"`
    // ... 业务字段
    models.ControlBy   // CreateBy / UpdateBy
    models.ModelTime   // CreatedAt / UpdatedAt / DeletedAt
}
func (SysRole) TableName() string { return "sys_role" }
```

`TableName()` 必须显式声明(GORM 配置了 `SingularTable`,不会自动推导复数)。
`ModelTime` 的 `DeletedAt` 是毫秒时间戳(活行为 0),不是 `gorm.DeletedAt`——
两种混用会让整张表查不到数据,`modeltime-mix` 检查守着。

## 公共契约面

第三方应用可以依赖哪些包、路由与迁移怎么注册,见 `docs/contract.md`。两条与
本仓贡献者直接相关的硬规则:

- **`common/`、`core/` 不得 import `app/`** —— `make checksilent` 在 CI 里守着
- **从 core 契约包声明出来的类型必须写成别名**(`type X = pkg.Y`,不是 `type X pkg.Y`)
  —— defined type 会丢掉整个方法集,且不一定在本仓编译失败

## 路由注册

通过 `init()` 自注册,不在中心文件手工添加:

```go
func init() { routerCheckRole = append(routerCheckRole, registerSysRoleRouter) }

func registerSysRoleRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
    api := apis.SysRole{}
    r := v1.Group("/role").
        Use(authMiddleware.MiddlewareFunc()).
        Use(middleware.AuthCheckRole()).      // Casbin 鉴权
        Use(actions.PermissionAction())       // 注入数据权限
    { r.GET("", api.GetPage); r.POST("", api.Insert); /* ... */ }
}
```

新增路由文件后,需确认 `cmd/api/` 中已用 `_` 导入该包(现有 nasub.go / other.go)。

## 命名

| 对象 | 规则 | 示例 |
|---|---|---|
| 框架表 | `sys_` 前缀 + 下划线 | `sys_role` |
| nasub 表 | `nasub_` 前缀 + 下划线 | `nasub_channel` |
| API 路径 | `/api/v1/` + kebab-case | `/api/v1/nasub/settle-items` |
| DTO | `{Model}{Action}Req` | `SysRolePageReq` |
| 权限标识 | `模块:资源:操作` | `nasub:channels:add` |

权限标识需与前端 `v-permisaction` 一致,并写入 `sys_menu` 种子数据——完整可运行
的参照见 `cmd/migrate/migration/version/1796200000000_nasub_data_alert.go`(sys_api /
sys_menu / casbin_rule 如何配齐,幂等 upsert,可直接照抄结构)。

## Swagger

Api 必须带完整注解,`go generate` 据此生成文档:

```go
// @Summary 角色列表
// @Tags 角色
// @Success 200 {object} response.Response
// @Router /api/v1/role [get]
// @Security Bearer
```

## 本地运行

**配置 `driver: sqlite3` 时必须带构建标签**,否则启动即退出:

```bash
go run -tags sqlite3 . migrate -c config/settings.sqlite.yml
go run -tags sqlite3 . server  -c config/settings.sqlite.yml
```

原因:`common/database/open.go` 带 `//go:build !sqlite3`,不加标签时编进的版本
没有 sqlite3 驱动。MySQL / PostgreSQL 无此问题。对应 `Makefile` 的
`build-sqlite`。注意 sqlite 配置没有 nasub 节,跑不了完整业务。

## 数据库迁移

文件名前 13 位为毫秒时间戳版本号,不合规的名字会在启动时 panic 并报出该文件名。
**已执行过的迁移文件不可修改**——`sys_migration` 表按版本号去重,改动不会重跑,
只能新增一个迁移来修正。
**版本号必须全局唯一**:注册进 `migration.Migrate` 的是一张 map,两个文件取同
一个版本号时后注册的会**静默覆盖**先注册的——先注册的那个迁移从此永远不被
执行,数据库却一切正常(版本行照写)。新建迁移前 `ls cmd/migrate/migration/
version/ | grep <版本前缀>` 查重;字面量 id(如 sys_api 的 `Id: 9590`)同样要
查,它们不经过 `nasubApiP2Base + n` 的算术,grep 偏移量会漏。

| 目录 | 用途 | 是否入库 |
|---|---|---|
| `version/` | 随仓库分发给所有使用者 | 是 |
| `version-local/` | 使用者自己项目的迁移 | 否(已在 `.gitignore`) |

**向本仓库提交迁移必须放 `version/`**——放进 `version-local/` 会被忽略,
`git status` 看不到。两个目录的包名分别是 `version` 与 `version_local`。

### 写种子数据用哪个 models 包

`1786700003000`(软删除语义转换)之后新增的迁移,**种子数据要用 `app/` 下的
运行时模型**(如 `app/admin/models.SysApi`、`SysMenu`),**不要用
`cmd/migrate/migration/models`**。后者的 `ModelTime` 声明的是可空的
`gorm.DeletedAt`,对转换之后的表:写入报 `NOT NULL constraint failed`,读取
被 `WHERE deleted_at IS NULL` 静默过滤——照抄 `demo_menu.go` 的授权段落会
跳过授权,迁移仍记为成功。
`schema_coverage_test.go` 的 `TestPostConversionMigrationsAvoidFrozenSeedModels`
守着这条边界。

## nasub 专区

改 `app/nasub/` 前必知的机制,设计背景见 `docs/architecture.md`:

- **proof 二次确认**:敏感写操作(站点/模板/渠道保存、启停、改价、改密钥、结算)
  要挂 `middleware.RequireProof(purpose)`,purpose 白名单见 `middleware/proof.go`
  (pool.save / template.save / channel.save / pool.sync_reset / settlement.save…)。
  前端先 `POST /nasub/security/proof` 用登录密码换 60 秒一次性令牌,随
  `X-NaSub-Proof` 头发送。**新增敏感路由时:后端挂中间件 + 前端弹密码框,两边都要**。
- **SupplierGuard**:有供应商档案的调用者在一切后台管理 API 上被拒
  (`middleware/supplier_guard.go`),与角色/Casbin 配置无关。新加后台路由组时
  挂上它,不要靠角色名判断。
- **主密钥盒**(`service/secret/`):站点凭据、渠道密钥、TOTP 密文都经它
  AES-GCM 加密,密文绑定 AAD(如 `channel:<id>:key`)。**改字段名/格式等于
  作废对应密文**;masterkey 不可轮换。
- **worker 单写者**(`worker/`):渠道推送、站点重试只在拿到数据库
  锁(GET_LOCK / pg_try_advisory_lock)的副本上跑,拿不到锁的副本只读。
  改推送/同步逻辑要考虑"任意时刻可能有另一副本持有锁"。
- **渠道推送是异步的**:上号只落库 + 写 placement(`service/channels/store.go`
  的状态机 pending→pushing→created/failed),推送由 worker 按站点限速执行。
  不要在 Api 里同步调站点写接口。
- **站点类型只有 newapi,扩展走 PoolAPI**:业务层只面向 `newapi.PoolAPI`
  接口面。新增站点类型 = 实现 PoolAPI + 在 `connection/dialect.go` 的
  `dialectRegistry`/`buildPoolAPI` 注册(注册表同时决定该类型模板可选的
  渠道类型)+ 前端 `CHANNEL_TYPE_CATALOG` 补 schema。描述符框架与 sub2api
  方言已退役,不要再引入"改 JSON 加方言"的路径。
- **账单的粒度是上传批次**(`nasub_supply`,渠道主表):渠道必挂批次(无主表
  的存量渠道已由迁移 `1803400000000` 清理),主表的 `billed_quota`/`billed_at`
  是出账水位;worker 每天 UTC 00:05(`worker/daily.go`)调
  `service.FreezeDailyBills`,把「批次下全部渠道(含软删)快照合计 − 水位」
  记成一条账单,账单落库与水位推进同事务(带比较的 UPDATE)。台账
  `nasub_settle_run` 按账单日唯一、游标续跑——同一天不要给一个批次出两次
  账,也不要在别处推进水位。
- **结算 append-only**:`nasub_settlement` 只有插入,没有更新/删除路径;冲正
  写负数行(`ReversesId` 指向原行);登记结账勾选的是批次账单(`billIds`),
  全有或全无,消耗/面额由服务端从账单冻结值算出(前端不传)。不要给结算加
  "编辑"能力。
- **请求日志是只读副本**(`service/requestlog/`):只落**有归属的消费日志**
  (类型 2,且站点渠道 id 对得上本系统的投放),错误/退款/充值/管理日志与
  别人渠道的日志入库前就丢;不进任何金额口径(结算与对账的「已用」仍是
  渠道快照)。同步是 worker 里**独立的 10 分钟一轮**,实时消耗那一拍照旧走
  自己的消费导出——不要把同步并回十秒级的实时循环,也不要在实时循环里逐行
  拉流。
- **单模板上号已下线**:`POST /nasub/channels` 只接受按渠道分组匹配
  (`group_id`;`template_id` 须为 0,非 0 直接 400)。不要再给
  `channels.Create` 加无批次的落库路径——`createChannels` 对 nil 批次返回
  `ErrNoBatch`。
- **本地渠道 id 从 10000 起**(迁移设的 AUTO_INCREMENT 起点),防止与站点自身的
  new-api 渠道 id 混淆。任何 id 比较逻辑都要记得这两个 id 空间不同。
- **programapi 挂在引擎根**(不在 `/api/v1` 下),`ptl_` Bearer 自鉴权——
  这是为了兼容 new-api 生态的程序。别把它挪进鉴权路由组。

## 静默失败校验

`make checksilent` 逐条检查那些**不报错、不记日志、行为悄悄变得不对**的问题,
CI 会跑,命中 ERROR 即失败。清单以 `tools/checksilent/checks.go` 的 `runChecks`
为准(此处不写条数,写死的数字会悄悄过时),覆盖:两个 `ModelTime` 混用、
菜单 sort 超 tinyint 上界、`sys_config` 值截断、菜单 ID 碰撞、契约包 import
边界、契约别名写法、数据权限路由未挂中间件、关停预算放不进宽限期、
docker stop 截断关停、菜单名与前端组件名不一致(WARN,需指定
`UI_DIR=../go-admin-ui/src` 才跑,不影响退出码)。

## 提交规范

格式 `type(scope): 描述`,scope 写改动落在哪一块(nasub、migrate、ci…)。
常用 type:`feat` `fix` `docs` `style` `refactor` `perf` `test` `build` `ci`
`chore` `security`。一个提交只做一件事,跨越多个语义时拆分。

## 红线

- 不使用全局 DB 变量,一律用 `e.Orm`(来自请求上下文)
- 不在 Service 中引用 `gin.Context`
- 生产部署前确认 `mode: prod` 且 `jwt.secret` 已换(弱密钥在非 dev 模式拒绝启动)
- `NASUB_MASTER_KEY` 只经环境变量注入,不进文件、不进仓库、不进日志;不可轮换
- 不提交 `config/settings.yml` 中的真实凭据
- 不给结算表加更新/删除路径
- 不在 `database.databases` 配多租户(nasub 启动校验直接拒绝)
