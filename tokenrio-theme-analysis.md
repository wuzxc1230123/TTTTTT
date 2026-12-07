# TokenRIO 主题设计规范深度解析

> 分析对象:https://tokenrio.com(React 18 + Ant Design 5 SPA,antd cssVar 运行时主题)
> 方法:产物逆向(index.html / 48KB CSS bundle / 1.3MB JS bundle 全量提取)+ 浏览器实测(工作台、渠道管理、消费快照三页截图,运行时 CSS 变量核验,主题切换实测)

---

## 一、设计哲学:一句话主题路

**「深海锚点 × 松石信号」——固定不动的深海军蓝品牌底座,加上一套可热切换的浅色交互色皮肤。**

整套设计走的是 **"重品牌、轻组件"** 路线:

1. **品牌色永远不动**:侧栏永远是 `#0B1F3A` 深海军蓝,Logo 永远是青→蓝渐变波浪。这是身份锚点。
2. **交互色全部走令牌**:主色/链接/选中态/悬停态通过 5 套预设(antd cssVar)运行时热切换,业务代码零改动。
3. **内容区永远浅色**:`#F4F6FA` 冷灰画布 + 白卡片 + 浅灰描边,典型的"暗框亮芯"后台范式。
4. **动效做品牌叙事**:波浪(waves)、气泡(bubbles)、流光(shine)、涟漪(ripple)全部围绕"Token 流动"这个隐喻展开,且全部带 `prefers-reduced-motion` 降级。

---

## 二、品牌色板(不可变层)

| 令牌 | 值 | 用途 |
|---|---|---|
| `primary` | `#1D4E89` | 主交互色:按钮、链接、选中菜单、Info 色 |
| `siderBg` | `#0B1F3A` | 侧栏/登录页主背景/加载屏底色 |
| `siderBgDeep` | `#071629` | 侧栏折叠触发器、子菜单、渐变深端 |
| `accent` | `#13A8A8` | 品牌点缀:Logo 渐变亮端、加载环、登录页光晕 |
| `bgLayout` | `#F4F6FA` | 内容画布底色 |

语义状态色(antd 默认体系微调):

```
success #52c41a │ warning #faad14 │ attention #fa8c16(独有档位)
error   #ff4d4f │ info = primary │ muted #bfbfbf │ disabled #8c8c8c
```

> 注意 `attention`(#fa8c16 橙)是独立于 warning 的第三档警示,用于"需关注"类业务状态——这是对账类系统常见的三级 severity 设计(正常/关注/危险)。

**Logo 规范**:32×32 SVG 圆角方块,`linearGradient` 从 accent(#13A8A8)45° 到 primary(#1D4E89),内部三条白色波浪线(path `M-11 y c3-2.4 6-2.4 9 0` 循环),分别以 3.2s/2.4s/4s 周期横向流动(`brand-wave-flow`)。波浪线是贯穿全站的品牌母题:空状态插画、登录页底部、仪表盘 Hero 横幅都是同一组波浪。

---

## 三、五套主题预设(可变层)

预设存 `localStorage`(key `supplier.themePreset`),只替换 **primary + primary 的浅色梯度**,不碰品牌底座:

| key | 名称 | primary | bg | bgHover | border | borderHover |
|---|---|---|---|---|---|---|
| `ocean`(默认) | 深海墨蓝 | `#1D4E89` | `#EBF2FA` | `#DCE8F5` | `#B8CDE6` | `#8FB0D6` |
| `teal` | 松石青 | `#0F7C7A` | `#E6F4F3` | `#D2ECEA` | `#9FD3CF` | `#6CB9B4` |
| `amber` | 琥珀金 | `#B7791F` | `#FBF3E6` | `#F5E6CC` | `#E8C995` | `#D9AB5C` |
| `aurora` | 极光紫 | `#5B47D6` | `#EFEDFC` | `#E1DCFA` | `#C3B9F3` | `#9C8CEA` |
| `graphite` | 炭黑 | `#2B3445` | `#EEF0F3` | `#E1E4EA` | `#BFC5D0` | `#949CAB` |

映射到 antd token(实测运行时值与代码一致):

```
colorPrimary / colorInfo / colorLink      ← preset.primary
colorPrimaryBg / BgHover / Border / BorderHover ← preset 四档梯度
colorBgLayout ← #F4F6FA(固定)
borderRadius 8 / borderRadiusLG 12(固定)
```

换肤实测:切到 teal 后选中菜单变 `rgb(15,124,122)`,侧栏仍为 `#0B1F3A`——**验证了"换色不换骨"**。五套色全部是"低饱和深色主色 + 极浅同色调背景"的手工梯度,不是 antd 自动派生,保证悬停/描边的手感一致。

---

## 四、布局骨架(暗框亮芯)

```
┌──────────┬──────────────────────────────┐
│ Sider    │ Header (sticky, 白底)         │
│ #0B1F3A  ├──────────────────────────────┤
│ 固定fixed │ Content (#F4F6FA)            │
│ 200px    │   页头(面包屑)               │
│ 折叠80px  │   Hero横幅(仅仪表盘)          │
│ z-20     │   卡片网格 gap 16~24          │
└──────────┴──────────────────────────────┘
```

- **Sider**:`position:fixed; height:100vh; z-index:20`,展开 200px / 折叠 80px,内容区 `margin-inline-start` 0.2s 过渡跟随。内置暗色 Menu 覆盖:`darkItemBg #0B1F3A`、子菜单/弹层 `#071629`、文字 `rgba(255,255,255,.68)`、悬停 `#fff` + `rgba(255,255,255,.06)` 底、选中项 `preset.primary` 实底白字、条目 `borderRadius:8 / itemHeight:38 / marginInline:10`,分组标题 12px `rgba(255,255,255,.38)`。滚动条 `#ffffff29` 细滚动条。
- **Header**:白色 sticky 顶栏,滚动后出现 `0 4px 16px rgba(15,30,55,.08)` 悬浮阴影(0.2s 过渡)。右侧动作区是统一模式:**36px 圆形描边图标钮**(默认:灰描边白底灰字;悬停:主色描边 + `colorPrimaryBg` 底 + 主色字),警告态(如公告)用 warning 同构变体。分隔用 1×20px 竖线。最右用户胶囊:32px 圆头像(带 `0 2px 6px rgba(15,30,55,.18)` 投影)+ 双行文字(姓名 14px/500 + 角色 12px tertiary)+ 圆角 999px,悬停 `fill-tertiary`。
- **内容页**:三种页型——
  1. **仪表盘型**:问候 Hero 深蓝渐变横幅(带波浪动画)+ 4 列统计带(竖线分隔,数字 clamp(26px→40px))+ 白卡片双栏;
  2. **表格管理型**:工具栏(主按钮 + 圆钮 + 圆角筛选器行)→ 白卡片包裹表格;
  3. **台账型**(bills/usage-logs):页级局部变量作用域 `--bills-*` / `--ul-*`,tab 下划线切换 + KPI stat 网格(7→4→2 列响应式)+ 工具条卡片 + 密表。

---

## 五、登录页(品牌沉浸式样板)

双栏 1040px 居中:左侧 Hero 叙事,右侧 420px 白卡。

- **背景**:`linear-gradient(160deg, #0B1F3A → #071629)` 打底,叠加两个径向光晕(18%,20% 处 accent 光、85%,75% 处 primary 光),再加**三层波浪**(160px 高,200% 宽无缝平移,周期 22s/34s 反向/46s,透明度 .18/.12/.22)+ **上升气泡**(径向高光圆,10s 级 CSS 上升动画,≤860px 隐藏)。
- **白卡**:圆角 18px,`box-shadow: 0 30px 80px rgba(0,0,0,.38)` 重投影;顶部 4px 流动渐变条(accent→primary→accent,6s 循环)是"品牌腰带";标题 `--login-title`(深蓝)24px/700/字距1px。
- **提交按钮**:`linear-gradient(135deg, primary → siderBg)`、高 48px(`controlHeightLG:48`)、字距 2px、投影 `0 8px 20px rgba(29,78,137,.32)`,悬停上浮 1px + 阴影加深。
- **Hero 排版**:标题 22px/500/字距 2px 白 85%,口号 15px 白 50%,下方 56×3px 渐变短线(带流光动画)。
- **入场编排**:全部 `cubic-bezier(.22,1,.36,1)`(标准 ease-out-back 轻量化):Hero 元素 50ms/250ms/400ms 阶梯滑入,卡片 200ms 延迟上浮入场(scale .98→1)。
- 细节:输入框 autofill 强制 `#0f1e37e0` 文字色防白底白字;Turnstile 人机验证居中 65px 预留位。

---

## 六、组件级设计规范

### 表格(信息密度核心)
- 表头:`#F5F7FB` 底、`rgba(15,30,55,.88)` 字、12px/600、无分隔线(`headerSplitColor:transparent`)、表头圆角 10px;
- 行:悬停 `#F5F7FA`、选中 `preset.bg`;边框 `#EDF0F5`;
- 台账页更密:11px/700 表头、13px 正文、行分隔 `#f0f3f7`;
- 行级语义染色:`.row-inconsistent #fff1f0`(红)/ `.supplier-sub-hit #fff7e6`(橙)/ `.naci-sgo-default #f0f5ff`(蓝)/ 锁定行 `opacity:.5`。

### 卡片
- 常规:白底、圆角 12~16px、`0 1px 2px rgba(15,23,42,.06)` 微投影或 `1px solid #EDF0F5` 描边二选一;
- 悬浮卡(hoverable):`translateY(-3px)` 上浮(0.2s),reduced-motion 取消。

### 按钮
- 主按钮:`fontWeight:500` + `primaryShadow: 0 2px 6px rgba(primary,.28)`(彩色投影,品牌感关键);默认按钮白底细投影 `0 1px 2px rgba(16,24,40,.05)`;
- 特色 **flow-btn 流体按钮**:悬停时从鼠标落点(`<--flow-x/y>` CSS 变量)放大圆形色块铺满(scale 0→40,.5s),文字双层上滑翻转,图标变色——高级微交互样板。

### 胶囊/徽章体系
- 圆角 999px 胶囊是通用语义载体:统计 chip(`#eef3fb` 蓝 / `#fdecea` 红)、金额 pill(主色实底白字)、14 色 pill 阶梯(usage-logs:每色 `低透明底 + 深色字`,如 `--teal: #0da67a26 / #0a5c44`);
- 标签 tag 去边框化:`background:colorPrimaryBg; border:none; border-radius:999px`。

### 弹窗/抽屉
- Modal 标题 17px;公告弹窗关闭钮 32px 圆形灰底;
- Drawer 无边框头(`border-bottom:none`,24px 内距),头标签胶囊化;
- 空状态:统一"波浪胶囊"品牌插画 + 灰字,居中 360px 预留。

### 数字排版(数据密集型产品的隐藏功力)
- 全局 `font-variant-numeric: tabular-nums`(表格/统计/描述列表三处强制),金额对齐不跳动;
- 大数字字重 **720**(可变字重式的特重呈现),标签 12px/500。

---

## 七、动效体系(全部可降级)

| 动画 | 位置 | 参数 |
|---|---|---|
| `login-wave-flow` / `dash-hero-flow` | 登录/仪表盘波浪 | translateX(-50%),16~46s 线性循环 |
| `login-bubble-rise` | 登录气泡 | 10s 上浮 100vh,中途左右摆动 |
| `brand-wave-flow` | Logo 波浪线 | 2.4/3.2/4s 三线异步 |
| `brand-shine` | 大字标流光 | 300% 背景 5s 扫过 |
| `brand-ripple` | 品牌标涟漪 | 双圈 1.7s 交错外扩 |
| `login-bar-flow` / `login-line-flow` | 顶条/短线流光 | 3s/6s |
| `flow-btn-circle` | 按钮流体悬停 | scale 0→40,.5s cubic-bezier(.26,.5,.48,1) |

统一缓动 `cubic-bezier(.22,1,.36,1)`,入场阶梯延迟(50/250/400ms);**所有装饰动画在 `prefers-reduced-motion: reduce` 下整体关闭**(波浪停、气泡隐藏、按钮流体禁用),这是无障碍合规的模范实现。

---

## 八、可访问性与工程细节

- `:focus-visible` 显式 2px 主色 outline(theme-swatch/lang-btn 均有);
- 语义 aria:主题按钮 `aria-label="主题色"`,Logo `aria-hidden`,语言钮带完整 `Language: 中文` accessible name;
- 移动端:≤860px 登录页转单列、Hero 居中、卡片 max-width 420;≤768px 表格 13px、单元格 padding 收缩、Modal `calc(100vw-24px)`;stat 网格 7→4→2 列;
- 无暗色模式(无 darkAlgorithm)——浅色单模式,靠侧栏深色承担品牌对比;
- 加载屏内联在 index.html(防白屏):`#0b1f3a` 底 + accent 转圈环。

---

## 九、可复用的「主题设计路」总结

把 TokenRIO 的做法抽象成可迁移的 8 条路线:

1. **双层令牌架构**:品牌固定层(sider/logo/bgLayout)与交互可变层(primary 梯度)物理隔离,换肤只动后者;
2. **手工五档主色梯度**(bg/bgHover/border/borderHover),不用算法派生,保证跨预设手感一致;
3. **暗框亮芯**:深色侧栏承担品牌识别,内容区永远是"冷灰画布 + 白卡 + 浅描边"三件套;
4. **圆形图标钮 + 胶囊用户区**的顶栏语言;彩色投影(`rgba(primary,.28)`)替代灰黑投影提升品牌感;
5. **一个几何母题贯穿全部表面**:波浪线 = Logo = 空状态 = 登录背景 = Hero 横幅,识别度极高且成本低;
6. **重投影只给关键面**(登录卡 `0 30px 80px`),普通卡一律 1px 微投影,层级克制;
7. **数字优先排版**:全局 tabular-nums + 720 字重大数字 + 11~12px 密表头,数据后台的专业感来源;
8. **动效讲品牌故事但全部可降级**:流体按钮、流光、波浪均有 reduced-motion 出口,装饰不越权。
