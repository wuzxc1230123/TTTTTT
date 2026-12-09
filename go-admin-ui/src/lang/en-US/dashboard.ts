/**
 * Console: the platform board. Data is aggregated by the backend worker on
 * a timer (one cached package); the page only polls that cache. The copy
 * covers the board's title, metric cards and chart toggles.
 */
export default {
  board: {
    title: 'Platform Board',
    desc: 'Usage and spend aggregated across every enabled site: the cards read the last 24 hours, the chart goes back by hour/day/week. Synced by the backend on a timer; disabled sites are no longer counted.',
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
    last24: 'Last 24h',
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
