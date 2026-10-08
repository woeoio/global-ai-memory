const BASE = '/dashboard/api'

async function req(method, path, body) {
  const opt = { method, headers: {} }
  if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json'
    opt.body = JSON.stringify(body)
  }
  const res = await fetch(BASE + path, opt)
  if (!res.ok) {
    let msg = res.status + ''
    try { msg = (await res.json()).error || msg } catch { /* ignore */ }
    throw new Error(msg)
  }
  return res.json()
}

export const getStats = () => req('GET', '/stats')
export const getMemories = (limit = 5000) => req('GET', `/memories?limit=${limit}`)
export const createMemory = (data) => req('POST', '/memories', data)
export const updateMemory = (id, data) => req('PUT', `/memories/${id}`, data)
export const deleteMemory = (id) => req('DELETE', `/memories/${id}`)
export const doSnapshot = () => req('POST', '/snapshot')
export const getIndex = (limit = 20) => req('GET', `/index?limit=${limit}`)
export const getQueryStats = (days = 30, limit = 50) => req('GET', `/query-stats?days=${days}&limit=${limit}`)

export function notifyChanged() {
  window.dispatchEvent(new CustomEvent('mem-changed'))
}
