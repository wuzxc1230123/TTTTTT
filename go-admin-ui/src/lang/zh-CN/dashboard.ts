/**
 * 首页：平台数据看板。数据由后台 worker 定时汇总（缓存数据包），首页轮询
 * 读取；文案只覆盖看板本身的标题、指标卡与图表切换。
 */
export default {
  board: {
    title: '平台数据看板',
    desc: '这里是全平台所有供货账号汇总的调用和消耗，不是你名下账号的数据。你自己的账号和消耗请看结账记录。',
    descPortal: '这里是你渠道所在站点的调用和消耗——站点数字是全站口径，不是你名下账号的数据。你自己的消耗请看结账记录。',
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
    online: '在线账号',
    last24: '近 24 小时',
    current: '当前',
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
