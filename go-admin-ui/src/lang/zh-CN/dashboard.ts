/**
 * 控制台：平台数据看板。数据由后台 worker 定时汇总（缓存数据包），页面
 * 轮询读取；文案只覆盖看板本身的标题、指标卡与图表切换。
 */
export default {
  board: {
    title: '平台数据看板',
    desc: '这里汇总全部已启用站点的调用量与消耗：卡片看近 24 小时，图表按小时/天/周回看；数据由后台定时同步，已停用的站点不再计入。',
    allSites: '所有站点',
    offline: '离线',
    syncedAt: '数据更新于',
    syncedQuiet: '数据无变化 · 最后变动',
    syncStale: '同步已暂停（写入侧心跳超时），数据可能过期',
    refresh: '手动刷新（每 3 分钟自动检查）',
    requests: '请求数',
    spend: '消耗',
    tokens: 'Token 数',
    rpm: '平均 RPM',
    tpm: '平均 TPM',
    last24: '近 24 小时',
    rpmDesc: '每分钟请求数',
    tpmDesc: '每分钟 Token 数',
    modelSpend: '模型消耗分布',
    total: '总计',
    byModel: '按模型',
    byVendor: '按厂商',
    bar: '柱状图',
    area: '面积图',
    empty: '暂无数据，等待首次同步',
    chartEmpty: '所选范围内暂无消耗',
    unavailable: '看板暂不可用',
    backendUnreachable: '连接后端失败，正在重试',
    granularityHour: '小时',
    granularityDay: '天',
    granularityWeek: '周',
    rangeDays: '近 {d} 天',
    rangeHours: '近 {h} 小时',
    unitYi: '亿',
    unitWan: '万',
    unitB: 'B',
    unitM: 'M',
    unitK: 'K',
    otherVendor: '其他'
  }
}
