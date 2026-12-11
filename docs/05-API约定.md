# 05 API 约定

## 1. 路由

- 统一前缀 `/api/v1`；业务路由在 `app/nasub/router/`，一律经 `newGroup` 开组：**先 JWT，后 casbin 守卫**。
- 两组注册：免登录（`routerNoCheckRole`）与鉴权（`routerCheckRole`）。
- 健康检查：`GET /api/v1/health`（compose healthcheck 同源）。

## 2. 响应与错误码

- 响应 JSON body 带 `code` / `msg`。
- 业务错误文案能反查出稳定错误码时，随响应头下发 **`X-Nasub-Error-Code`**；前端按 code 做英文映射——文案随后端演进改动时前端无需跟随，回退显示原文。
- 错误码注册表：`service/errcode.go` 的 `ErrCodes`（code → 默认中文文案，与各服务 ValidationError 原文逐字一致）。
  - 收录口径：**静态、用户可触发的业务/表单错误全收**；带 `%d`/`%s` 动态数字的文案无法反查，不收录。
  - `errcode_test` 对每条中文做源码存在性检查，防注册表陈旧。
  - 新增业务错误的正路：service 里写 ValidationError 文案 → 同步收录 `ErrCodes` → apis 出口自动反查下发（`apis/nasub_err.go`）。

## 3. 参数口径

- 时间筛选：`datetimerange` 精确到秒，**to 端 +1s 闭区间**（不要用 +86400 天补足）。
- 模糊查询字段：`channelName` / `siteName` / `owner`。
- 状态参数：`0=全部 / 1=启用 / 2=停用`，默认启用；前端提交前转 number。
- 渠道端点支持 `channelName`/`siteName`/`owner` 模糊 + `status` + `start`/`end`；日志端点支持 `channelName`/`siteName`。

## 4. 前后端契约检查

`pnpm check:api`（`scripts/check-api-contract.mjs`）把前端字段名对到产出它们的 Go 结构体，查三个方向：

1. fixture 行的键 → model json tags；
2. `row.x` / 列 prop → model json tags；
3. 查询键 → DTO `form:` tags（nasub 页面在调用处重命名键（`actor_name: q.actorName`），这类只跑前两方向）。

背景：曾有两个同形 bug 带绿上线（登录日志按 `infoId` 键行、部门页测 `row.p_id`，Go 结构体均未声明）——mock 按前端假设写、页面与 mock 自洽而与服务端相悖。检查脚本需要 go-admin 仓库在旁（`GO_ADMIN_PATH`；go-admin-core 依次找 `GO_ADMIN_CORE_PATH`、旁路 checkout、module cache），纯 UI checkout 缺席时跳过并提示。

## 5. 鉴权

登录签发 JWT（验证码登录）；接口联调手签 token 直打 `:8000` 的手法见 [06-认证与权限](06-认证与权限.md)。
