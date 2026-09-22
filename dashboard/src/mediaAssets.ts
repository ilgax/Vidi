import api from './api'

export const MEDIA_ASSET_CONTEXT_EVENT = 'vidi:media-asset-context'
export function mediaAssetContext(): string {
  return JSON.stringify([localStorage.getItem('token'), localStorage.getItem('impersonate_id')])
}

interface AssetEntry { promise: Promise<string | null>; users: number; url: string | null }
const assets = new Map<string, AssetEntry>()

/** Authenticated, device-scoped immutable thumbnails with shared URL ownership. */
export function acquireMediaAsset(deviceId: string, sha256: string): {url: Promise<string | null>; release: () => void} {
  if (!/^[0-9a-f]{64}$/.test(sha256) || !deviceId) return {url: Promise.resolve(null), release: () => {}}
  const context = mediaAssetContext()
  const key = JSON.stringify([context, deviceId, sha256])
  let entry = assets.get(key)
  if (!entry) {
    entry = {users: 0, url: null, promise: Promise.resolve(null)}
    const current = entry
    current.promise = api.get(`/teacher/media-assets/${encodeURIComponent(deviceId)}/${sha256}`, {responseType: 'blob', timeout: 20_000})
      .then(response => {
        const blob = response.data
        if (mediaAssetContext() !== context || response.status !== 200 || !(blob instanceof Blob)
          || !blob.size || blob.size > 256 * 1024 || !['image/jpeg', 'image/png'].includes(blob.type) || !current.users) return null
        current.url = URL.createObjectURL(blob)
        return current.url
      }).catch(() => null)
    assets.set(key, current)
  }
  const current = entry
  current.users++
  let released = false
  return {url: current.promise, release: () => {
    if (released) return
    released = true
    if (--current.users === 0) {
      if (current.url) URL.revokeObjectURL(current.url)
      if (assets.get(key) === current) assets.delete(key)
    }
  }}
}
