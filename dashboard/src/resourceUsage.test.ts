import {describe, expect, it} from 'vitest'
import {freshResource, resourceMetric, resourceSeries, usagePercent, type ResourceSample} from './resourceUsage'

describe('resource evidence', () => {
  it('rejects missing, future and stale measurements without inventing zero', () => {
    for (const time of [undefined, NaN, 0, 1001]) expect(freshResource(time, 1000)).toBe(false)
    expect(freshResource(999, 1000)).toBe(true)
    expect(usagePercent(0, 0)).toBeNull()
    expect(usagePercent(110, 100)).toBeNull()
    expect(usagePercent(0, 100)).toBe(100)
    expect(resourceMetric({observed_at: 1000}, 'cpu_busy_percent')).toBeNull()
  })
  it('deduplicates cached Docker scans and uses their own time and decimal units', () => {
    const disk = {observed_at: 700, rows: [{category: 'Images', total: 1, active: 0, size: '2.5GB', reclaimable: '0B'}]}
    const samples = [800, 900, 1000].map(at => ({at, observed_at: at, docker_disk: disk}))
    expect(resourceSeries(samples, 'docker_images_bytes', false, 0, 1000).points).toEqual([{at: 700, value: 2500000000}])
    expect(resourceMetric({observed_at: 1100, docker_disk: disk}, 'docker_images_bytes')).toBeNull()
  })
  it('leaves a gap when observations stop and excludes readings outside the selected period', () => {
    const samples: ResourceSample[] = [100, 130, 400, 430, 1200].map(at => ({at, observed_at: at, disk: {total: 100, free: 20, used: 80}}))
    const result = resourceSeries(samples, 'disk_used_percent', false, 0, 1000)
    expect(result.segments.map(segment => segment.length)).toEqual([2, 2])
    expect(result.points.length).toBe(4)
  })
  it('uses explicit hourly peaks and does not derive percentages from legacy capacity minima', () => {
    const samples: ResourceSample[] = [
      {at: 0, disk: {free: 10, used: 90, total: 100}},
      {at: 3600, metrics: {disk_used_percent: {min: 10, max: 90, samples: 2, first_at: 3601, last_at: 3690}}},
      {at: 7200, metrics: {disk_used_percent: {min: 10, max: 90, samples: 2, first_at: 7100, last_at: 7290}}},
    ]
    expect(resourceSeries(samples, 'disk_used_percent', true, 0, 10000).points).toEqual([{at: 3600, value: 90}])
  })
  it('breaks the line for an explicitly missing counter even between nearby readings', () => {
    const samples: ResourceSample[] = [
      {at: 100, observed_at: 100, disk: {total: 100, free: 20, used: 80}},
      {at: 120, observed_at: 120},
      {at: 140, observed_at: 140, disk: {total: 100, free: 30, used: 70}},
    ]
    expect(resourceSeries(samples, 'disk_used_percent', false, 0, 1000).segments.map(segment => segment.length)).toEqual([1, 1])
  })
})
