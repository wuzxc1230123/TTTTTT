# 安全审计 — 2026-11-29（线上部署实例）

对象：43.156.238.199 上的 NaSub 生产部署（8090/jero.asia），结合源码审计。
方法：黑盒探测（端口/认证/限流/传输）+ 白盒代码审查。全部为授权测试。

## 结论速览

| 级别 | 问题 | 状态 |
|---|---|---|
| 🔴 高 | admin 默认密码 123456 未改，公网可登录 | 实测确认，待运维处置 |
| 🔴 高 | settings 模式为 dev（登录验证码被跳过） | 配置问题 |
| 🟠 中 | 8000 端口对公网开放，可绕过前端反代层直连 API | 实测确认 |
| 🟠 中 | GetClientIP 无条件信任 X-Forwarded-For，按 IP 的登录限流可被伪造头绕过（按用户名维度仍有效：5 次/15 分钟锁 15 分钟） | 实测确认 |
| 🟠 中 | :8090 直连入口走明文 HTTP，登录凭据明文传输 | jero.asia HTTPS 已配但未强制 |
| 🟠 中 | JWT 无吊销（登出后旧 token 12h 内有效） | 已记录 field-issues.md |
| 🟡 低 | Admin-Token cookie 未设 httpOnly（XSS 窃取面，当前未发现注入点） | 纵深防御 |
| 🟡 低 | 宝塔面板（:26386）走 HTTP，面板凭据明文 | 建议开面板 SSL |
| 🟡 低 | 供应商测试账号 supplier1/test123456 弱口令 | 测试账号 |
| 🟡 低 | 前端响应缺 X-Frame-Options/CSP/X-Content-Type-Options（HSTS 已有） | nginx 加头即可 |

## 审计通过项（正面结论）

- **登录限流实际有效**：5 次失败（15 分钟窗口）锁用户名+IP 各 15 分钟；锁定
  与密码错误返回同一文案——防账户枚举。实测：12 次失败后正确密码也被拒。
- **SQL 注入**：全部 Raw/Exec 均参数化占位符；两处 Sprintf 均为 %d 整数，安全。
- **凭据加密**：AES-256-GCM，密钥 ID 轮换 + 每消息随机 nonce（crypto/rand）。
- **proof 二次验证**：服务端 bcrypt 比对，令牌哈希入库 + TTL 封顶（默认 300s）。
- **ptl_ 程序令牌**：SHA-256 哈希存储、过期校验、120 次/180s 限流。
- **XSS**：前端无 v-html 使用点。
- **SSRF**：服务端仅拉取管理员配置的站点地址；供应商提交的 base_url 只透传
  到远端站点、不由本服务请求。
- **暴露面**：3306 未对公网开放；swagger 未暴露（/swagger 返回 SPA 首页）；
  getinfo 未带 token 返回 401。
- **CORS**：未配置跨域（同源反代架构），无通配风险。

## 修复建议（按优先级）

1. **立即**：改掉 admin 密码（个人中心 → 修改密码）。
2. **立即**：`settings.docker.yml` 的 `mode: dev` → `prod`（启用登录验证码），
   重启 deploy-goadmin。
3. **尽快**：docker-compose.yml 的 `"8000:8000"` 改 `"127.0.0.1:8000:8000"`
   （程序 API 如需外部调用，经 nginx 或白名单放行）。
4. **代码修复（待做）**：`common/ip.go` GetClientIP 改为信任链判定——仅当
   RemoteIP 属于可信代理（compose 已知容器网段）时才读 XFF，否则用 RemoteIP；
   或直接用 gin 的 `SetTrustedProxies` + `c.ClientIP()`。
5. 宝塔面板开启「面板 SSL」；jero.asia 站点开启强制 HTTPS；
   supplier1 改强密码（或测完删除）。
6. 纵深：cookie 加 httpOnly（需前端改用 httpOnly cookie + CSRF 权衡，评估后做）；
   nginx 补安全响应头。
