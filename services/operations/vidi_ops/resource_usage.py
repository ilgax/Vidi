"""Read-only, bounded resource projections. No environment, mounts or log bodies."""

import json
import re
import time
from pathlib import Path

from .contracts import SERVICES
from .observations import CPU, ContainerResources, DockerDisk

CONTAINER_TEMPLATE = (
    '{"service":{{json (index .Config.Labels "com.docker.compose.service")}},'
    '"container_id":{{json .Id}},'
    '"restart_count":{{json .RestartCount}},'
    '"oom_killed":{{json .State.OOMKilled}},'
    '"memory_limit_bytes":{{json .HostConfig.Memory}},'
    '"memory_reservation_bytes":{{json .HostConfig.MemoryReservation}},'
    '"memory_swap_limit_bytes":{{json .HostConfig.MemorySwap}},'
    '"nano_cpus":{{json .HostConfig.NanoCpus}},'
    '"cpu_period":{{json .HostConfig.CpuPeriod}},'
    '"cpu_quota":{{json .HostConfig.CpuQuota}},'
    '"cpu_shares":{{json .HostConfig.CpuShares}},'
    '"cpuset":{{json .HostConfig.CpusetCpus}},'
    '"pids_limit":{{json .HostConfig.PidsLimit}}}'
)


class ResourceCollector:
    def __init__(
        self, runner, *, proc=Path("/proc"), clock=time.time, monotonic=time.monotonic
    ):
        self.runner, self.proc = runner, proc
        self.clock, self.monotonic = clock, monotonic
        self.previous_cpu = None
        self.disk_checked = None
        self.disk_snapshot = None

    def cpu(self):
        """Measure deltas; first/reset/missing counters produce a gap, never zero."""
        try:
            with (self.proc / "stat").open() as handle:
                content = handle.read(1024 * 1024 + 1)
            if len(content) > 1024 * 1024:
                raise ValueError("Oversized CPU observation")
            lines = content.splitlines()
            fields = lines[0].split()
            # guest/guest_nice are already included in user/nice. Do not add twice.
            if fields[0] != "cpu" or len(fields) < 9:
                raise ValueError("Missing CPU counters")
            counters = tuple(int(value) for value in fields[1:9])
            cores = sum(bool(re.match(r"^cpu[0-9]+\s", line)) for line in lines)
            boot = (self.proc / "sys/kernel/random/boot_id").read_text().strip()
            if (
                min(counters) < 0
                or not re.fullmatch(r"[a-f0-9-]{36}", boot)
                or not cores
            ):
                raise ValueError("Invalid CPU observation")
            current = (self.monotonic(), boot, cores, counters)
        except (OSError, ValueError, IndexError):
            self.previous_cpu = None
            return None
        previous, self.previous_cpu = self.previous_cpu, current
        if previous is None or previous[1:3] != current[1:3]:
            return None
        interval = current[0] - previous[0]
        delta = tuple(after - before for before, after in zip(previous[3], counters))
        # Linux documents that iowait may decrease. A counter regression resets
        # the baseline rather than producing a fabricated utilization value.
        if not 0.1 <= interval <= 120 or min(delta) < 0 or sum(delta) == 0:
            return None
        total = sum(delta)
        return CPU(
            cores=cores,
            interval_seconds=interval,
            busy_percent=100 * (total - delta[3] - delta[4] - delta[7]) / total,
            iowait_percent=100 * delta[4] / total,
            steal_percent=100 * delta[7] / total,
        ).model_dump()

    def docker_disk(self):
        """Rate-limit daemon-wide accounting; retain its own measurement time."""
        now = self.monotonic()
        if self.disk_checked is not None and 0 <= now - self.disk_checked < 300:
            return self.disk_snapshot
        self.disk_checked, self.disk_snapshot = now, None
        observed = self.clock()
        try:
            code, output = self.runner.run(
                ["docker", "system", "df", "--format", "{{json .}}"],
                timeout=5,
                stdout_only=True,
            )
            if code != 0 or len(output) > 4096:
                return None
            rows = []
            for line in output.splitlines():
                row = json.loads(line)
                for field in ("TotalCount", "Active"):
                    if not isinstance(row[field], str) or not re.fullmatch(
                        r"[0-9]{1,12}", row[field]
                    ):
                        raise ValueError("Invalid Docker count")
                rows.append(
                    {
                        "category": row["Type"],
                        "total": int(row["TotalCount"]),
                        "active": int(row["Active"]),
                        "size": row["Size"],
                        "reclaimable": row["Reclaimable"],
                    }
                )
            self.disk_snapshot = DockerDisk(
                observed_at=observed, rows=rows
            ).model_dump()
        except (OSError, ValueError, KeyError, TypeError):
            pass
        return self.disk_snapshot

    def containers(self, rows):
        """Inspect only unambiguous Compose IDs, projecting fixed public fields."""
        expected = {}
        try:
            for row in rows:
                if row.get("Service") not in SERVICES:
                    continue
                service, identity = row["Service"], row.get("ID", "")
                if row.get("State") is None and not identity:
                    # A first-class service that could not be observed (for
                    # example a failed Relay project lookup) still appears in
                    # service evidence but has no container to inspect.
                    continue
                if (
                    service in expected.values()
                    or identity in expected
                    or not re.fullmatch(r"[a-f0-9]{64}", identity)
                ):
                    return []
                expected[identity] = service
            if not expected:
                return []
            code, output = self.runner.run(
                [
                    "docker",
                    "inspect",
                    "--type",
                    "container",
                    "--format",
                    CONTAINER_TEMPLATE,
                    *expected,
                ],
                timeout=5,
                stdout_only=True,
            )
            if code != 0 or len(output) > 32768:
                return []
            items = [
                ContainerResources.model_validate(json.loads(line))
                for line in output.splitlines()
            ]
            if len(items) != len(expected) or len(
                {item.container_id for item in items}
            ) != len(items):
                return []
            if any(expected.get(item.container_id) != item.service for item in items):
                return []
            return [item.model_dump(exclude_none=True) for item in items]
        except (OSError, ValueError, KeyError, TypeError):
            return []
