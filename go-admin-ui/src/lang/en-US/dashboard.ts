/**
 * The home page: the platform data board. A background worker aggregates the
 * sites into a cached package the page polls; the copy covers the board's
 * title, metric cards and chart toggles only.
 */
export default {
  board: {
    title: 'Platform Board',
    desc: 'Usage and spend aggregated across every site on the platform — not your own accounts. For your own usage, see your settlement records.',
    descPortal: 'Usage and spend of the sites your channels sit on — the numbers are site-wide totals, not your own accounts. For your own usage, see your settlement records.',
    allSites: 'All sites',
    offline: 'offline',
    syncedAt: 'Updated at',
    syncedQuiet: 'No change since',
    syncStale: 'Sync paused (writer heartbeat lost), data may be stale',
    refresh: 'Refresh (auto-checks every 3 min)',
    requests: 'Requests',
    spend: 'Spend',
    tokens: 'Tokens',
    rpm: 'Avg RPM',
    tpm: 'Avg TPM',
    online: 'Online accounts',
    last24: 'Last 24h',
    current: 'Now',
    rpmDesc: 'requests per minute',
    tpmDesc: 'tokens per minute',
    modelSpend: 'Spend by model',
    total: 'Total',
    byModel: 'By model',
    byVendor: 'By vendor',
    bar: 'Bars',
    area: 'Area',
    empty: 'No data yet — waiting for the first sync',
    chartEmpty: 'No usage in the selected range',
    unavailable: 'Board is unavailable',
    backendUnreachable: 'Backend unreachable, retrying',
    granularityHour: 'Hour',
    granularityDay: 'Day',
    granularityWeek: 'Week',
    rangeDays: 'Last {d} days',
    rangeHours: 'Last {h}h',
    unitYi: '亿',
    unitWan: '万',
    unitB: 'B',
    unitM: 'M',
    unitK: 'K',
    otherVendor: 'Others'
  }
}
