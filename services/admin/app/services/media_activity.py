"""Pure interval arithmetic for Media Activity aggregation.

Overall Media Time is the union of PLAYING intervals, so simultaneous media
sessions are counted once. Per-app totals union each app's own intervals while
remaining independent from the overall union.
"""

from collections.abc import Iterable, Sequence
from datetime import datetime, timedelta

_MILLISECOND = timedelta(milliseconds=1)


def clip_interval(
    started_at: datetime, ended_at: datetime, since: datetime, until: datetime
) -> tuple[datetime, datetime] | None:
    """Clip one interval to the selected range, or None when fully outside."""
    start = max(started_at, since)
    end = min(ended_at, until)
    if end <= start:
        return None
    return start, end


def union_playing_ms(intervals: Iterable[tuple[datetime, datetime]]) -> int:
    """Total wall-clock milliseconds covered by the union of the intervals."""
    total_us = 0
    current_start: datetime | None = None
    current_end: datetime | None = None
    for start, end in sorted(intervals, key=lambda item: (item[0], item[1])):
        if end <= start:
            continue
        if current_end is None or start >= current_end:
            if current_end is not None and current_start is not None:
                total_us += (current_end - current_start) // _MILLISECOND
            current_start, current_end = start, end
        elif end > current_end:
            current_end = end
    if current_end is not None and current_start is not None:
        total_us += (current_end - current_start) // _MILLISECOND
    return int(total_us)


def clips_for_activity(
    intervals: Iterable[tuple[datetime, datetime]],
    since: datetime,
    until: datetime,
) -> int:
    """Union-playing milliseconds for one activity within the selected range."""
    clipped = [
        clipped_interval
        for interval in intervals
        if (clipped_interval := clip_interval(interval[0], interval[1], since, until))
        is not None
    ]
    return union_playing_ms(clipped)


def app_totals(
    rows: Sequence[tuple[str, str, datetime, datetime]],
) -> tuple[int, list[tuple[str, str, int]]]:
    """Return (overall union ms, per-app union totals sorted descending).

    The package name is the stable app identity: one package produces exactly
    one total even when its display label changes or temporarily falls back to
    the package name. The most recent non-package label is used for display.
    """
    overall: list[tuple[datetime, datetime]] = []
    per_app_intervals: dict[str, list[tuple[datetime, datetime]]] = {}
    per_app_labels: dict[str, tuple[datetime, str]] = {}
    for package_name, app_name, started_at, ended_at in rows:
        interval = (started_at, ended_at)
        overall.append(interval)
        per_app_intervals.setdefault(package_name, []).append(interval)
        if app_name and app_name != package_name:
            current = per_app_labels.get(package_name)
            if current is None or ended_at >= current[0]:
                per_app_labels[package_name] = (ended_at, app_name)

    totals = [
        (
            package_name,
            per_app_labels.get(package_name, (None, package_name))[1],
            union_playing_ms(intervals),
        )
        for package_name, intervals in per_app_intervals.items()
    ]
    totals.sort(key=lambda item: (-item[2], item[0], item[1]))
    return union_playing_ms(overall), totals