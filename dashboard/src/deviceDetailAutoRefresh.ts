import api from './api'

export interface DeviceDetailRefreshClient {
  get(url: string): Promise<{ data: { data?: { platform?: string } } }>
  post(url: string): Promise<unknown>
}

export async function requestIOSInstalledAppsOnOpen(
  deviceId: string,
  client: DeviceDetailRefreshClient = api,
): Promise<boolean> {
  const id = deviceId.trim()
  if (!id) return false

  try {
    const response = await client.get(`/teacher/devices/${encodeURIComponent(id)}`)
    if (response.data?.data?.platform !== 'ios') return false

    await client.post(`/teacher/devices/${encodeURIComponent(id)}/ios/apps/refresh`)
    return true
  } catch {
    // Opening device detail must never fail because a background inventory
    // refresh could not be queued. The existing cached list remains visible.
    return false
  }
}

export function queueIOSInstalledAppsRefresh(deviceId: string): void {
  void requestIOSInstalledAppsOnOpen(deviceId)
}
