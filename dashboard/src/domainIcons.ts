import api from './api'

interface IconEntry { promise: Promise<string | null>; users: number; url: string | null }
const icons = new Map<string, IconEntry>()

export function acquireDomainIcon(domain: string): {url: Promise<string | null>; release: () => void} {
  const normalized = domain.toLowerCase().replace(/\.$/, '')
  // Reuse requests only within the same session and impersonation context.
  const key = JSON.stringify([localStorage.getItem('token'), localStorage.getItem('impersonate_id'), normalized])
  let entry = icons.get(key)
  if (!entry) {
    entry = {users: 0, url: null, promise: Promise.resolve(null)}
    const current = entry
    current.promise = api.get('/teacher/domain-icon', {params: {domain: normalized}, responseType: 'blob', timeout: 20_000, headers: {'Cache-Control': 'no-cache'}})
      .then(response => {
        const blob = response.data
        if (response.status !== 200 || !(blob instanceof Blob) || !blob.size || blob.size > 256 * 1024
          || !['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/x-icon', 'image/vnd.microsoft.icon'].includes(blob.type)) return null
        if (!current.users) return null
        current.url = URL.createObjectURL(blob)
        return current.url
      }).catch(() => null)
    icons.set(key, current)
  }
  const current = entry
  current.users++
  let released = false
  return {url: current.promise, release: () => {
    if (released) return
    released = true
    if (--current.users === 0) {
      if (current.url) URL.revokeObjectURL(current.url)
      if (icons.get(key) === current) icons.delete(key)
    }
  }}
}
