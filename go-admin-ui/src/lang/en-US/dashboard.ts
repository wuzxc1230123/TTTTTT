/**
 * Console: local statistics. Since the 2026-12 rework every number is read
 * from the local database (supply keys + request logs landed by the log
 * sync); nothing is synced from remote sites. The copy covers the title and
 * the three metric cards.
 */
export default {
  board: {
    title: 'Local Overview',
    desc: 'Local key and consumption statistics: keys are counted live, usage comes from request details landed by the log sync (kept ~30 days). Cards read the last 24 hours and the retained total.',
    updatedAt: 'Updated at',
    refresh: 'Refresh (auto-checks every 3 min)',
    keys: 'Keys',
    keysSub: '{on} enabled · {off} disabled',
    tokens24: 'Tokens used',
    tokensTotal: 'Total tokens used',
    tokensTotalSub: 'Retained total · ~30 days',
    requestsUnit: 'requests',
    last24: 'Last 24h',
    empty: 'No data yet',
    unavailable: 'Board is unavailable',
    unitYi: '亿',
    unitWan: '万',
    unitB: 'B',
    unitM: 'M',
    unitK: 'K'
  }
}
