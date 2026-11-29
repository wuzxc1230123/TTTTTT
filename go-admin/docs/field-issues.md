# 真机部署问题记录（field issues）

按发现时间倒序记录真机/生产环境暴露的缺陷与修复。同类问题（会话清理、构建
可移植性、环境前提）都应在此登记，避免二次踩坑。

## 2026-11-29 宝塔真机部署批次

### 1. 登出后 Admin-Token cookie 残留，会话实际未结束

- **现象**：调 `POST /api/v1/logout` 返回「退出成功」，但浏览器 `Admin-Token`
  cookie 仍在，刷新页面直接回到已登录态。
- **根因**（两层）：
  - 后端 `LogOut` 只写审计日志回 JSON，从不过期 cookie；
  - 前端 `stores/user.ts` 的 `LogOut()` 先 `await logout()` 再 `removeToken()`，
    API 一旦抛错（网络/5xx）整段本地清理被跳过。
- **修复**：
  - 后端 `common/middleware/handler/auth.go` `LogOut` 增加
    `c.SetCookie("Admin-Token", "", -1, "/", "", false, false)` 服务端过期兜底；
  - 前端 `LogOut()` 用 try/catch 包住 `logout()`，本地清理不再依赖 API 成功。
- **已知限制**：JWT 无状态、服务端不吊销，「登出」后旧 token 在 `jwt.timeout`
  （当前 12h）内仍可调用 API。彻底封死需 token 黑名单（单副本进程内 map 即可，
  多副本要走数据库/Redis——复用 worker 的 GET_LOCK 选主思路）。当前以 12h
  过期兜底，列为后续项。

### 2. 后端镜像夹带本地 SQLite 开发库

- **现象**：`nasub-goadmin` 镜像里含 `/go-admin-db.db`（本地开发库随构建进入）。
- **修复**：Dockerfile 删除 `COPY ./go-admin-db.db` 一行。
- **教训**：往镜像里 COPY 任何仓库内数据文件前先问一句它是不是构建产物。

### 3. Windows 宿主编译出 PE 二进制打进 Linux 镜像

- **现象**：容器秒崩，日志 `sh: /main: MZ...: not found`（MZ = PE 头），
  前端反代 502。
- **根因**：在 Windows 上执行 `CGO_ENABLED=0 go build` 产出本机平台二进制，
  Dockerfile 无条件 COPY 进 alpine。
- **修复**：Makefile `build` 目标固定 `GOOS=linux`（产物名同时对齐 Dockerfile
  的 `COPY ./main`，原来叫 go-admin）；跨架构显式传 `GOARCH=arm64`。
- **教训**：任何「宿主机编译 + COPY 进镜像」的流水线都必须钉死目标平台。

### 4. MySQL 5.7 缺 SKIP LOCKED，推送 worker 持续报错

- **现象**：`Error 1064 ... near 'SKIP LOCKED'`，每 5 秒一次；登录/页面正常，
  渠道推送与数据同步全部失效。
- **根因**：`app/nasub/service/channels/store.go` 的任务认领用
  `FOR UPDATE SKIP LOCKED`（MySQL 8.0+），宝塔默认装了 5.7.44。
- **处置**：环境升级——卸载 5.7 重装 8.0（宝塔切换版本 = 卸载重装，旧数据挪
  `/www/backup/oldData`），重建库表。README 与部署说明已标注 MySQL ≥ 8.0。

### 5. ufw 默认 deny 拦截容器→宿主 MySQL

- **现象**：容器日志 `dial tcp 172.17.0.1:3306: i/o timeout`（注意是 timeout
  不是 refused——丢包即防火墙 DROP 的典型特征）。
- **根因**：宝塔启用 ufw 且 default deny incoming，Docker 网桥流量到宿主 3306
  被丢弃。
- **处置**：`ufw allow from 172.16.0.0/12 to any port 3306`（仅 Docker 内网
  网段，公网 3306 不放行）。部署说明已收录。

### 6. 观察项（未改）：身份验证对话框 footer 在无障碍树外

- 「身份验证」proof 密码对话框的 取 消/验证并继续 按钮渲染于 `[role=dialog]`
  节点之外，DOM 自动化与读屏都拿不到完整结构。不影响人工使用，影响可达性
  与自动化测试稳定性，后续重构对话框时一并处理。

## 记录约定

新条目按「现象 → 根因 → 修复/处置 → 教训」四段写，日期倒序。环境类问题
（版本、防火墙）标「处置」，代码类标「修复」；修复后相关代码注释回链本文。
