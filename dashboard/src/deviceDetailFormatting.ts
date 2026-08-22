export function formatDeviceDate(iso: string): string {
  return new Date(iso).toLocaleDateString()
}

export function formatDeviceTime(iso: string): string {
  return new Date(iso).toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}
