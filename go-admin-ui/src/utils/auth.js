import Cookies from 'js-cookie'

const TokenKey = 'Admin-Token'

export function getToken() {
  return Cookies.get(TokenKey)
}

export function setToken(token) {
  // SameSite strict: the SPA is same-origin with the API (nginx proxies /api),
  // so no cross-site senders; Secure stays off for the plain-HTTP intranet.
  return Cookies.set(TokenKey, token, { sameSite: 'strict' })
}

export function removeToken() {
  return Cookies.remove(TokenKey)
}
