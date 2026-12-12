/**
 * 控制台：本地数据统计。2026-12 改版后数据全部来自本地库（密钥主表 +
 * 日志同步落库的请求日志），不再同步远方站点；文案覆盖标题与三张指标卡。
 */
export default {
  board: {
    title: '本地数据总览',
    desc: '统计平台本地的密钥与消耗：密钥数量实时计数，消耗来自日志同步落库的请求明细（保留约 30 天），卡片看近 24 小时与累计。',
    updatedAt: '数据更新于',
    refresh: '手动刷新（每 3 分钟自动检查）',
    keys: '密钥数量',
    keysSub: '启用 {on} · 停用 {off}',
    tokens24: '消耗 Token 数',
    tokensTotal: '累计消耗 Token',
    tokensTotalSub: '保留期内累计 · 约 30 天',
    requestsUnit: '次请求',
    last24: '近 24 小时',
    empty: '暂无数据',
    unavailable: '看板暂不可用',
    unitYi: '亿',
    unitWan: '万',
    unitB: 'B',
    unitM: 'M',
    unitK: 'K'
  }
}
