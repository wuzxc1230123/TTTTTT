import { computed, reactive } from 'vue'

/** 渠道的 relay 出口：代理地址 + RPM 保护（开关、上限、爬坡分钟）。 */
export interface RelayPolicy {
  proxy: string
  rpmEnabled: boolean
  rpmLimit: number
  rpmRamp: number
}

/**
 * 出口代理与 RPM 保护的表单状态。上号面板与渠道编辑弹窗共用同一份口径：
 * 保护关着时上限与爬坡按 0 下发（服务端 0 = 不限），代理整行去空白后下发。
 * 两处此前各写一份状态与这三行换算。
 */
export function useRelayPolicy() {
  const relay = reactive<RelayPolicy>({ proxy: '', rpmEnabled: false, rpmLimit: 0, rpmRamp: 0 })

  /** 请求里的三个字段。 */
  const fields = computed(() => ({
    proxy: relay.proxy.trim(),
    rpm_limit: relay.rpmEnabled ? relay.rpmLimit : 0,
    rpm_ramp_minutes: relay.rpmEnabled ? relay.rpmRamp : 0
  }))

  /** 代理按行拆（去空白、去空行）：匹配口径的代理只收共用一行，多行由调用方拦。 */
  const proxyLines = computed(() =>
    relay.proxy.split(/\r?\n/).map(s => s.trim()).filter(Boolean))

  /** 代理示例（socks5 口径）：「填入示例」按钮带入，可改可清空。写公网地址——
   *  服务端拒收内网/回环代理（出口代理由站点去拨），127.0.0.1 填了也提交不了。 */
  const PROXY_EXAMPLE = 'socks5://user:pass@proxy.example.com:1080'
  function fillProxyExample() {
    relay.proxy = PROXY_EXAMPLE
  }

  /** 回到初始值：保护关闭、代理从零填写。上限与爬坡的初始值由调用方给
   *  （上号面板是 1000 / 5，编辑弹窗随后按主表预填）。 */
  function reset(rpmLimit = 0, rpmRamp = 0) {
    relay.proxy = ''
    relay.rpmEnabled = false
    relay.rpmLimit = rpmLimit
    relay.rpmRamp = rpmRamp
  }

  return { relay, fields, proxyLines, fillProxyExample, reset }
}
