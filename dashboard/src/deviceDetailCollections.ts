export function visibleOverviewItems<T>(
  items: readonly T[],
  limit: number,
  expanded: boolean,
): T[] {
  return expanded ? [...items] : items.slice(0, Math.max(0, limit))
}
