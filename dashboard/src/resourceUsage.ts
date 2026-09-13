export interface ContainerResources {
  service: string; container_id: string; restart_count: number; oom_killed: boolean
  memory_limit_bytes: number; memory_reservation_bytes: number; memory_swap_limit_bytes: number
  nano_cpus: number; cpu_period: number; cpu_quota: number; cpu_shares: number; cpuset: string; pids_limit?: number
}
export interface ResourceObservation {
  observed_at?: number; executor_version?: string
  disk?: {total: number; free: number; used: number}
  memory?: {MemTotal: number; MemAvailable: number; SwapTotal?: number; SwapFree?: number}
  inodes?: {total: number; free: number}; load?: number[]
  cpu?: {cores: number; interval_seconds: number; busy_percent: number; iowait_percent: number; steal_percent: number}
  docker_disk?: {observed_at: number; rows: {category: string; total: number; active: number; size: string; reclaimable: string}[]}
  container_resources?: ContainerResources[]
}
export interface ResourceSample extends ResourceObservation {
  at: number
  metrics?: Record<string, {min: number; max: number; samples: number; first_at: number; last_at: number}>
}
export function freshResource(at: unknown, now: number, maxAge = 120): boolean {
  return typeof at === 'number' && Number.isFinite(at) && now - at >= 0 && now - at <= maxAge
}
export function usagePercent(free: unknown, total: unknown): number | null {
  return typeof free === 'number' && typeof total === 'number' && Number.isFinite(free) && Number.isFinite(total) && total > 0 && free >= 0 && free <= total
    ? 100 * (total - free) / total : null
}
export function resourceMetric(sample: ResourceObservation, metric: string): {at: number; value: number} | null {
  let at = sample.observed_at
  let value: number | null | undefined
  if (metric === 'disk_used_percent') value = usagePercent(sample.disk?.free, sample.disk?.total)
  else if (metric === 'memory_used_percent') value = usagePercent(sample.memory?.MemAvailable, sample.memory?.MemTotal)
  else if (metric === 'swap_used_percent') value = usagePercent(sample.memory?.SwapFree, sample.memory?.SwapTotal)
  else if (metric === 'inodes_used_percent') value = usagePercent(sample.inodes?.free, sample.inodes?.total)
  else if (metric.startsWith('cpu_')) value = sample.cpu?.[metric.slice(4) as 'busy_percent' | 'iowait_percent' | 'steal_percent']
  else if (metric.startsWith('docker_')) {
    const categories: Record<string, string> = {docker_images_bytes: 'Images', docker_containers_bytes: 'Containers', docker_volumes_bytes: 'Local Volumes', docker_build_cache_bytes: 'Build Cache'}
    const disk = sample.docker_disk
    if (!disk || !freshResource(disk.observed_at, sample.observed_at ?? NaN, 360)) return null
    const match = disk.rows.find(row => row.category === categories[metric])?.size.match(/^([0-9]+(?:\.[0-9]+)?)([kMGTPE]?)B$/)
    if (match) value = Number(match[1]) * 1000 ** (match[2] ? ' kMGTPE'.indexOf(match[2]) : 0)
    at = disk.observed_at
  }
  if (typeof at !== 'number' || !Number.isFinite(at) || typeof value !== 'number' || !Number.isFinite(value) || value < 0 || (metric.endsWith('_percent') && value > 100)) return null
  return {at, value}
}
export function resourceSeries(samples: ResourceSample[], metric: string, hourly: boolean, start: number, end: number) {
  const points = new Map<number, {at: number; value: number}>()
  const gaps = new Set<number>()
  for (const sample of samples) {
    const peak = sample.metrics?.[metric]
    const point = hourly ? peak && peak.samples > 0 && Number.isFinite(peak.max) && peak.max >= 0 &&
      peak.first_at >= sample.at && peak.last_at < sample.at + 3600 && peak.last_at >= peak.first_at && peak.last_at <= end
      ? {at: sample.at, value: peak.max} : null : resourceMetric(sample, metric)
    if (point && point.at >= start && point.at <= end && (!metric.endsWith('_percent') || point.value <= 100)) points.set(point.at, point)
    else {
      const at = hourly ? sample.at : sample.observed_at
      if (typeof at === 'number' && Number.isFinite(at) && at >= start && at <= end) gaps.add(at)
    }
  }
  const sorted = [...points.values()].sort((a, b) => a.at - b.at)
  const gap = hourly ? 3600 : metric.startsWith('docker_') ? 360 : 60
  const segments: {at: number; value: number}[][] = []
  const missing = [...gaps].filter(at => !points.has(at)).sort((a, b) => a - b)
  let missingIndex = 0
  for (const point of sorted) {
    const current = segments[segments.length - 1]
    const previousAt = current?.[current.length - 1]?.at ?? -Infinity
    while (missingIndex < missing.length && missing[missingIndex]! <= previousAt) missingIndex++
    const interrupted = missingIndex < missing.length && missing[missingIndex]! < point.at
    if (!current?.length || point.at - previousAt > gap || interrupted) segments.push([point])
    else current.push(point)
  }
  return {points: sorted, segments}
}
