export interface PieSlice {
  key: string
  count: number
  percentage: number
  path: string
  offsetX: number
  offsetY: number
  label: string
  tooltip: string
}

/** Add the shared Block Breakdown geometry to already normalized proportions. */
export function withPiePaths<T extends {percentage: number}>(items: readonly T[]) {
  let angle = -Math.PI / 2
  const center = 120, radius = 100
  const point = (value: number) => `${center + Math.cos(value) * radius} ${center + Math.sin(value) * radius}`
  return items.map(item => {
    const start = angle, end = start + item.percentage * Math.PI * 2
    const middle = (start + end) / 2
    angle = end
    // A complete circle needs two arcs; a single 360-degree SVG arc collapses.
    const path = item.percentage === 1
      ? 'M120 20 A100 100 0 1 1 120 220 A100 100 0 1 1 120 20 Z'
      : `M120 120 L${point(start)} A${radius} ${radius} 0 ${item.percentage > 0.5 ? 1 : 0} 1 ${point(end)} Z`
    return {...item, path, offsetX: Math.cos(middle) * 7, offsetY: Math.sin(middle) * 7}
  })
}
