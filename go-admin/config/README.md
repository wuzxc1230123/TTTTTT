# 配置参考

`settings.yml` 是主配置;启动时用 `-c` 指定,如
`go run . server -c config/settings.yml`。顶层只有一个 `settings:` 节。

配置值支持环境变量占位:在 yml 里写 `${ENV_NAME}`,加载时替换
(go-admin-core 的预处理)。敏感信息(数据库密码、主密钥)优先走这条路,
避免写进文件。

## settings.yml 逐节

### application —— 服务形态

```yml
application:
  mode: dev            # dev / test / prod;prod 不注册 Swagger,且 jwt 弱密钥拒绝启动
  host: 0.0.0.0
  name: go-admin
  port: 8000
  readtimeout: 1       # 读超时(单位随驱动,MySQL 配置里是秒级语义)
  writertimeout: 2
  enabledp: false      # 数据权限总开关,见 docs/architecture.md
```

### logger —— 日志

`path`(文件目录,默认 temp/logs)、`stdout`、`level`、`enableddb`(是否把日志写库)。

### jwt —— 登录令牌

```yml
jwt:
  secret: go-admin     # ⚠ 示例值。为空 / 等于 "go-admin" / 短于 32 字节:
  timeout: 3600        #    非 dev 模式直接拒绝启动(common/middleware/auth.go)
                       #    环境变量 NASUB_JWT_SECRET 优先于本值,生产建议密钥只走环境变量
```

### database —— 数据库

```yml
database:
  driver: mysql        # mysql / postgres / sqlite3 / sqlserver
  source: "user:pass@tcp(127.0.0.1:3306)/go-admin?charset=utf8mb4&parseTime=True&loc=Local"
  maxIdleConns: 20
  maxOpenConns: 100
  connMaxLifeTime: 3600
  # databases:         # 多租户按 host 注册多库 —— nasub 部署禁止,启动校验会拒绝
```

### gen —— 代码生成器

`dbname`、`frontpath`。

### extend —— 扩展配置

各业务模块认领自己的子节(`sdk/config.RegisterExtend`),互不覆盖:

```yml
extend:
  nasub:
    masterkey: ""            # 建议留空,用环境变量 NASUB_MASTER_KEY(env 优先于文件)
    trustedproxies: ""       # 逗号分隔 CIDR,审计日志取真实客户端 IP
    channelevery: 300        # 渠道快照同步间隔(秒),60-3600,默认 300
    siteevery: 300           # 站点巡检间隔(秒),60-3600,默认 300
    auditkeepdays: 90        # 审计保留期(天),7-1095,默认 90
    # 请求日志落库(「供货管理 · 请求日志」页):只落有归属的消费日志,不进任何金额口径;worker 每 10 分钟同步一轮
    requestlog:
      enabled: true          # 留空默认开启;false = 不再同步、不再汇总,页面仍可查已有数据
      keepdays: 15           # 保留天数,1-15,默认 15;过期按天分区直接丢弃。单次查询的时间跨度最多也是 15 天
      backfilldays: 0        # 某站点首次同步时回填的天数,0-keepdays,默认 0(从启用时刻起记)
  rateLimit:
    inboundQPS: 200          # 入站限速默认值
  shutdown:                  # 关停预算(秒):drain + server + cleanup 需放得进容器 stop timeout
    drain: 0
    server: 5
    cleanup: 3
```

**masterkey 规则**:

- ≥32 字节,`openssl rand -hex 32` 生成
- 派生 TOTP / NewAPI / ChannelKey 三个子密钥(HKDF),密文绑定 AAD
- **不可轮换**:换钥匙等于丢弃全部已加密的站点凭据与渠道密钥;务必备份
- **启动自检**:首次启动用主密钥把一句固定话封进 `nasub_master_check`;之后每次
  启动先解它,解不开(进程拿到的不是原来那一把)直接拒绝启动。库里已有密文却
  一条都解不开时,首次启动同样拒绝——不会把错的钥匙记成对的

### cache / queue / locker —— 可选基础设施

- `cache`: 不配走内存;配 `redis:` 走 Redis
- `queue`: 默认 `memory:`(poolSize);配 `redis:` 走 Redis(注意:redis 后端
  的消费者注册必须在队列启动前完成,详见 docs/contract.md)
- `locker`: redis

## settings.sqlite.yml

框架本地测试形态,仅五节(application/logger/jwt/database/gen):

- `driver: sqlite3`、`source: go-admin-db.db`(自带种子库)
- 读/写超时是毫秒级大值(3000/2000),适配 sqlite 语义
- **没有 extend 节,即没有 nasub 配置**——sqlite 下跑不了完整 nasub
  (启动校验会因缺 masterkey 退出,这是有意的)

使用时必须带构建标签:`go run -tags sqlite3 . server -c config/settings.sqlite.yml`
(不加标签的构建没有 sqlite3 驱动,启动报错并退出)。

## 安全清单

- [ ] `jwt.secret` 已换成 ≥32 字节随机值(或只配 `NASUB_JWT_SECRET`),且 `mode: prod`
- [ ] `NASUB_MASTER_KEY` 经环境变量注入,未出现在任何文件/仓库/截图里,并有备份
- [ ] 重新部署前确认执行 `docker-compose up` 的 shell 里 `NASUB_MASTER_KEY` 与 `deploy/.env`
      一致(Compose 里 shell 变量优先于 `.env`;不一致会换钥启动,库内凭据全部解不开)
- [ ] 反向代理场景下 `trustedproxies` 只含真实代理网段
- [ ] `config/settings.yml` 的真实凭据不提交(检查 `git status`)
