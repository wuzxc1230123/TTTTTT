# new-api 版本差异与本系统的读法

对照对象是两套 new-api：仓库里的参考快照 `new-api-main`（QuantumNous/new-api）
与真机部署的定制分支。本系统只走管理 API（方案 B：密钥不落库，用时现读），
站点版本不同，同一条路由的应答就不同。下面每条都标了参考版的源码位置，
结论分三类：**已对齐**、**有差异·已兜住**、**有差异·需运营知情**。

对应实现与单测：`app/nasub/service/newapi/builds.go`、`builds_test.go`。

## 1. 凭据与权限（已对齐）

站点的 PAT 字段两种填法：`账号:密码` 走面板登录，其余按访问令牌（PAT）走。

| 路由 | 参考版守卫 | 令牌需要的 scope |
| --- | --- | --- |
| `GET /api/status` | 公开 | — |
| `GET /api/channel/…`、`/api/channel/search` | AdminAuth + 权限 | `channel:read` |
| `PUT /api/channel/` | AdminAuth + 权限 | `channel:write` |
| `POST /api/channel/:id/status`、`/status/batch`、`/test/:id`、`/multi_key/manage` | AdminAuth + 权限 | `channel:operate` |
| `POST /api/channel/`、`DELETE /api/channel/:id` | AdminAuth + 权限 | `channel:sensitive_write` |
| `GET /api/log/stat`、`GET /api/log/export`、`GET /api/data/` | AdminAuth | `log:read` |
| `GET /api/group/` | AdminAuth | `group:read` |
| `GET /api/audit` | AdminAuth + 权限 | `audit:read` |
| `GET /api/user/self` | UserAuth | `profile:read` |

来源：`router/channel-router.go`、`router/api-router.go:212-376`、
`middleware/access_token_routes.go`。

- `nap_` 前缀的是带 scope 的访问令牌，scope 不齐即被拒；**无前缀的旧式令牌不受
  scope 限制**（`middleware/auth.go` 的 `lookupAccessToken`）。给站点配凭据时，
  管理员账号的面板登录最省事；用令牌就要把上表的 scope 配齐。
- 权限不足是 **HTTP 403 + `code`**（`AUTH_INSUFFICIENT_PRIVILEGE`、
  `ACCESS_TOKEN_SCOPE_DENIED`、`ACCESS_TOKEN_ROUTE_UNDECLARED`）。本系统按
  `*Rejected{Status: 403, Code}` 带出站点原话，不计入熔断（站点没坏，是凭据不够）。
- `GET /api/group/`（模板表单的分组下拉）在参考版里存在（`api-router.go:373`），
  需要管理员身份。

## 2. 登录口令加密（有差异·已兜住）

参考版站点可以开启「登录口令加密」（`controller/user.go` 的 `Login`）：开启后
明文口令登录一律回 `Invalid parameters`。本系统此前只发明文，这类站点登不上。

现在的读法：登录前先问 `GET /api/user/login/encryption-key`——

- 没有这条路由、`enabled:false`、公钥读不出、应答不成形、被重定向到别处的前端
  → 照旧发明文（与从前的行为逐字一致）；
- `enabled:true` → 用站点公钥封 v2 信封（RSA-OAEP/SHA-256 包一把 AES-256 key，
  AES-GCM 密封口令，AAD `password-v2:<kid>`），登录体带 `password_encrypted`
  与 `encryption_key_id`。

信封按参考版 `common/password_crypto.go` 的 `DecryptPassword` 对拍：测试里站点
一侧照搬它的解法，解不开即失败。

## 3. 开了两步验证的账号（有差异·已兜住）

账号开了两步验证时，`POST /api/user/login` 答 `success:true` 却不发 access token，
只回一个待验证的挑战（`data.require_verification=true`）。本系统替站点用户过不了
那一步，报错点名「该账号开启了两步验证」，而不是一句没有原因的「登录被拒绝」。
处置：换一个未开两步验证的管理员账号，或改用访问令牌。

## 4. 渠道密钥的读取（有差异·能力受限）

- 旧版本：`GET /api/channel/:id` 的渠道行里带着 `key`，本系统现读现用。
- 参考版：渠道行**不再带密钥**（`controller.GetChannel` → `GetChannelById(id, false)`），
  密钥只在 `POST /api/channel/:id/key` 上发，且要过两道闸（`router/channel-router.go:48`）：
  1. **root 账号**（`RootAuth`，普通管理员 403 `AUTH_INSUFFICIENT_PRIVILEGE`）；
  2. **二次安全验证**（`SecureVerificationRequired`）：请求头 `X-Security-Proof`
   带一次性证明，证明只能由该账号的两步验证码或 Passkey 在站点面板上换取
   （`service/security_verification.go`：`channel.key.read` 这个 scope 不接受
   密码证明）。

本系统的处置：渠道行里没有密钥时去问密钥路由——

- 站点直接给（未挂闸的分支）→ 用它；
- 403 → `ErrKeyGuarded`，「直接测官方」回
  「该站点的渠道密钥受二次安全验证保护（仅 root 账号过两步验证可读），无法直接测官方，
  请改用「经 New API 测试」」（错误码 `channel.test_key_guarded`）；
- 没有这条路由 → 与从前一致的「站点未返回渠道密钥」。

**不在本系统里做的事**：替站点账号保存两步验证的种子去自动换证明。那等于把站点
root 账号的第二因子交进来，是新的密钥类别，要做须单独立项（见决策点 D3）。

## 5. 渠道级 RPM 保护（有差异·需运营知情）

上号与模板里的「RPM 上限 / 爬坡时间」写进渠道的 `setting` JSON
（`rpm_limit`、`rpm_ramp_minutes`，`service/channels/create.go` 的 `composeSetting`）。
**参考版 new-api 没有这两个键**（`relaykit/dto/channel_settings.go` 的
`ChannelSettings` / `ChannelOtherSettings` 均无对应字段，全仓库检索无命中）——
存是存得下（站点按原文保存），但站点不会按它限流。

只有带「渠道级限流中间件」的 new-api 分支会读这两个键。界面的 RPM 提示已如实
说明（`nasub.upload.rpmCapHint`、`nasub.templates.rpmBaselineHint`）。

## 6. 多密钥渠道的逐密钥禁用原因（有差异·降级可接受）

参考版的列表与详情会把 `channel_info` 里的 `multi_key_disabled_reason` /
`multi_key_disabled_time` 抹掉（`controller/channel.go` 的 `clearChannelInfo`），
所以站点原生列表上的「为什么被禁」提示，在本系统页面里对这类站点读不到。
逐密钥状态本身仍可经 `POST /api/channel/multi_key/manage`（`get_key_status`）读到，
但那是一条渠道一次调用的点读，不值得为一条悬浮提示每轮去读；维持现状。

## 7. 应答契约（已对齐）

- 业务错误是 **HTTP 200 + `success:false`**（`common.ApiError`）；权限类错误才是
  403 + `code`。
- 限流是 **HTTP 429 + `Retry-After`**，本系统按站点给的时长冷却读槽。
- 建渠道可能**不回 id**（老版本），本系统按唯一的推送名读回确认。
- 批量启停只回「改了几条」，本系统拿自己的缓存行核对哪些没改成。
- 不认识的 `/api/…` 路由：主节点回 404 的 JSON 错误对象（`controller.RelayNotFound`），
  配了 `FRONTEND_BASE_URL` 的部署回 301 跳到前端——探路由时**不要跟随重定向**
  （见第 2 节的读法）。
