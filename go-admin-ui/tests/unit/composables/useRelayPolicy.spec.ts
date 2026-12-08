import { describe, expect, it } from 'vitest'

import { useRelayPolicy } from '@/composables/useRelayPolicy'

/**
 * The exit proxy and the RPM guard, shared by the upload panel and the channel
 * edit dialog: the limit and the ramp go out as 0 while the guard is off, and
 * the proxy is sent whole -- only its ends are trimmed, so the line-by-line
 * correspondence with the keys survives.
 */
describe('useRelayPolicy', () => {
  it('starts with the guard off and nothing to send', () => {
    const { relay, fields, proxyLines } = useRelayPolicy()

    expect(relay).toEqual({ proxy: '', rpmEnabled: false, rpmLimit: 0, rpmRamp: 0 })
    expect(fields.value).toEqual({ proxy: '', rpm_limit: 0, rpm_ramp_minutes: 0 })
    expect(proxyLines.value).toEqual([])
  })

  it('sends the limit and the ramp only while the guard is on', () => {
    const { relay, fields } = useRelayPolicy()
    relay.rpmLimit = 1000
    relay.rpmRamp = 5

    // The guard is off: the numbers stay in the form, but 0 goes out (0 = unlimited on the server).
    expect(fields.value).toEqual({ proxy: '', rpm_limit: 0, rpm_ramp_minutes: 0 })

    relay.rpmEnabled = true
    expect(fields.value).toEqual({ proxy: '', rpm_limit: 1000, rpm_ramp_minutes: 5 })
  })

  it('trims the ends of the proxy and keeps the lines inside it', () => {
    const { relay, fields, proxyLines } = useRelayPolicy()
    relay.proxy = '  socks5://u:p@proxy-a.example.com:1080  \n\n http://proxy-b.example.com:3128 '

    expect(fields.value.proxy).toBe('socks5://u:p@proxy-a.example.com:1080  \n\n http://proxy-b.example.com:3128')
    expect(proxyLines.value).toEqual(['socks5://u:p@proxy-a.example.com:1080', 'http://proxy-b.example.com:3128'])
  })

  it('fills the example and resets to the defaults the caller gives', () => {
    const { relay, fillProxyExample, reset } = useRelayPolicy()
    relay.rpmEnabled = true
    fillProxyExample()
    expect(relay.proxy).toBe('socks5://user:pass@proxy.example.com:1080')

    // The upload panel's defaults: guard off, limit 1000, ramp 5 minutes, proxy cleared.
    reset(1000, 5)
    expect(relay).toEqual({ proxy: '', rpmEnabled: false, rpmLimit: 1000, rpmRamp: 5 })
    reset()
    expect(relay).toEqual({ proxy: '', rpmEnabled: false, rpmLimit: 0, rpmRamp: 0 })
  })
})
