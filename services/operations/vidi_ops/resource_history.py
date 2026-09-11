"""Capacity history with measurement-time identity and explicit hourly peaks."""

import math
import re


def number(value):
    return type(value) in (int, float) and math.isfinite(value) and value >= 0


def metrics(sample):
    at = sample.get("observed_at")
    if not number(at):
        return {}
    result = {}
    for resource, available, total, name in (
        ("disk", "free", "total", "disk_used_percent"),
        ("memory", "MemAvailable", "MemTotal", "memory_used_percent"),
        ("memory", "SwapFree", "SwapTotal", "swap_used_percent"),
        ("inodes", "free", "total", "inodes_used_percent"),
    ):
        data = sample.get(resource) or {}
        free, size = data.get(available), data.get(total)
        if number(free) and number(size) and 0 <= free <= size and size > 0:
            result[name] = (at, 100 * (size - free) / size)
    for name in ("busy_percent", "iowait_percent", "steal_percent"):
        value = (sample.get("cpu") or {}).get(name)
        if number(value) and value <= 100:
            result["cpu_" + name] = (at, value)
    disk = sample.get("docker_disk") or {}
    disk_at = disk.get("observed_at")
    if number(disk_at) and 0 <= at - disk_at <= 360:
        for row in disk.get("rows", []):
            category = {
                "Images": "images",
                "Containers": "containers",
                "Local Volumes": "volumes",
                "Build Cache": "build_cache",
            }.get(row.get("category"))
            size = row.get("size")
            match = (
                re.fullmatch(r"([0-9]+(?:\.[0-9]+)?)([kMGTPE]?)B", size)
                if isinstance(size, str)
                else None
            )
            if category and match:
                # Docker uses rounded decimal SI units. Keep that precision in UI.
                value = float(match[1]) * 1000 ** (
                    " kMGTPE".index(match[2]) if match[2] else 0
                )
                if number(value):
                    result["docker_" + category + "_bytes"] = (disk_at, value)
    return result


def accumulate(previous, at, value):
    if previous and at <= previous["last_at"]:
        return previous
    return {
        "min": min(previous["min"], value) if previous else value,
        "max": max(previous["max"], value) if previous else value,
        "samples": previous["samples"] + 1 if previous else 1,
        "first_at": previous["first_at"] if previous else at,
        "last_at": at,
    }
