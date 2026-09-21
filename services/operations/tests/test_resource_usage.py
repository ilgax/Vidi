import json

import pytest
from vidi_ops.observations import clean_observation
from vidi_ops.resource_usage import CONTAINER_TEMPLATE, ResourceCollector


class Runner:
    def __init__(self, output="", code=0):
        self.output, self.code, self.calls = output, code, []

    def run(self, arguments, **options):
        self.calls.append((arguments, options))
        return self.code, self.output


def cpu_files(path, counters, *, boot="12345678-1234-1234-1234-123456789abc", cores=2):
    (path / "sys/kernel/random").mkdir(parents=True, exist_ok=True)
    (path / "sys/kernel/random/boot_id").write_text(boot)
    # Guest ticks are intentionally large: they must not be counted twice.
    (path / "stat").write_text(
        "cpu "
        + " ".join(map(str, counters))
        + " 10000 5000\n"
        + "\n".join(f"cpu{index} 1 0 0 1" for index in range(cores))
    )


def test_cpu_measures_interval_and_separates_idle_wait_and_stolen_time(tmp_path):
    clock = [10.0]
    collector = ResourceCollector(Runner(), proc=tmp_path, monotonic=lambda: clock[0])
    cpu_files(tmp_path, [100] * 8)
    assert collector.cpu() is None
    clock[0] += 10
    cpu_files(tmp_path, [120, 100, 110, 140, 110, 105, 105, 110])
    assert collector.cpu() == {
        "cores": 2,
        "interval_seconds": 10.0,
        "busy_percent": 40.0,
        "iowait_percent": 10.0,
        "steal_percent": 10.0,
    }


@pytest.mark.parametrize(
    "change",
    ["reboot", "hotplug", "regression", "missing", "old", "unchanged", "backward"],
)
def test_cpu_counter_discontinuity_is_a_gap_then_recovers(tmp_path, change):
    clock = [10.0]
    collector = ResourceCollector(Runner(), proc=tmp_path, monotonic=lambda: clock[0])
    cpu_files(tmp_path, [100] * 8)
    assert collector.cpu() is None
    clock[0] += 10
    if change == "missing":
        (tmp_path / "stat").unlink()
    else:
        cpu_files(
            tmp_path,
            [99 if change == "regression" else 100 if change == "unchanged" else 110]
            * 8,
            boot="abcdefab-1234-1234-1234-123456789abc"
            if change == "reboot"
            else "12345678-1234-1234-1234-123456789abc",
            cores=3 if change == "hotplug" else 2,
        )
    if change == "old":
        clock[0] += 121
    if change == "backward":
        clock[0] = 0
    assert collector.cpu() is None
    # One fresh baseline followed by a fresh sample is sufficient to recover.
    cpu_files(tmp_path, [200] * 8)
    clock[0] += 10
    collector.cpu()
    cpu_files(tmp_path, [210] * 8)
    clock[0] += 10
    assert collector.cpu()["busy_percent"] == 62.5


def disk_output():
    return "\n".join(
        json.dumps(
            {
                "Type": category,
                "TotalCount": "2",
                "Active": "1",
                "Size": "2.23kB",
                "Reclaimable": "1.114kB (49%)",
            }
        )
        for category in ("Images", "Containers", "Local Volumes", "Build Cache")
    )


def test_docker_disk_rate_limit_preserves_measurement_time_and_failure_is_unavailable():
    clock = [1000.0]
    runner = Runner(disk_output())
    collector = ResourceCollector(
        runner, clock=lambda: clock[0], monotonic=lambda: clock[0]
    )
    first = collector.docker_disk()
    assert first["observed_at"] == 1000.0 and len(first["rows"]) == 4
    clock[0] += 299
    assert collector.docker_disk() == first and len(runner.calls) == 1
    clock[0] += 1
    runner.code = 124
    assert collector.docker_disk() is None
    assert len(runner.calls) == 2
    clock[0] += 300
    runner.code = 0
    assert collector.docker_disk()["observed_at"] == clock[0]
    assert all(
        options == {"timeout": 5, "stdout_only": True} for _, options in runner.calls
    )


@pytest.mark.parametrize(
    "output",
    [
        "",
        "{}",
        "[]",
        "private-error-message",
        "x" * 4097,
        disk_output().replace('"Active": "1"', '"Active": "3"'),
        disk_output().replace("Local Volumes", "Images"),
        disk_output().replace("2.23kB", "private-secret"),
    ],
)
def test_invalid_docker_disk_never_becomes_zero_or_leaks_output(output):
    assert ResourceCollector(Runner(output)).docker_disk() is None


def container():
    return {
        "service": "core",
        "container_id": "a" * 64,
        "restart_count": 3,
        "oom_killed": True,
        "memory_limit_bytes": 1024,
        "memory_reservation_bytes": 512,
        "memory_swap_limit_bytes": -1,
        "nano_cpus": 500000000,
        "cpu_period": 0,
        "cpu_quota": 0,
        "cpu_shares": 0,
        "cpuset": "0-1",
        "pids_limit": 32,
    }


def test_container_projection_preserves_identity_without_private_docker_fields():
    runner = Runner(json.dumps(container()))
    collector = ResourceCollector(runner)
    result = collector.containers([{"Service": "core", "ID": "a" * 64}])
    assert result == [container()]
    command, options = runner.calls[0]
    assert command == [
        "docker",
        "inspect",
        "--type",
        "container",
        "--format",
        CONTAINER_TEMPLATE,
        "a" * 64,
    ]
    assert options == {"timeout": 5, "stdout_only": True}
    assert (
        ".Config.Env" not in CONTAINER_TEMPLATE and ".Mounts" not in CONTAINER_TEMPLATE
    )
    cleaned = clean_observation(
        {
            "executor_version": "1",
            "observed_at": 1000.0,
            "disk": {"total": 100, "free": 10, "used": 90},
            "container_resources": result,
        }
    )
    assert cleaned["container_resources"] == result


@pytest.mark.parametrize(
    "rows",
    [
        [{"Service": "core", "ID": "--format"}],
        [{"Service": "core", "ID": "a" * 64}] * 2,
        [{"Service": "core", "ID": "a" * 64}, {"Service": "admin", "ID": "a" * 64}],
    ],
)
def test_ambiguous_container_identity_never_reaches_inspection(rows):
    runner = Runner(json.dumps(container()))
    assert ResourceCollector(runner).containers(rows) == []
    assert not runner.calls


@pytest.mark.parametrize(
    "change",
    [
        {"service": "admin"},
        {"container_id": "b" * 64},
        {"restart_count": -1},
        {"oom_killed": "false"},
        {"Env": ["private-secret"]},
        {"nano_cpus": True},
    ],
)
def test_replacement_or_invalid_container_projection_is_unavailable(change):
    runner = Runner(json.dumps({**container(), **change}))
    assert (
        ResourceCollector(runner).containers([{"Service": "core", "ID": "a" * 64}])
        == []
    )


def test_resource_history_keeps_cpu_and_container_incarnation(tmp_path):
    from vidi_ops.store import Store

    clock = [1000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "production", "production")
    sample = {
        "observed_at": clock[0],
        "cpu": {
            "cores": 2,
            "interval_seconds": 30.0,
            "busy_percent": 90.0,
            "iowait_percent": 5.0,
            "steal_percent": 0.0,
        },
        "container_resources": [container()],
    }
    store.observe(host["id"], "revision", sample, [])
    assert store.samples(host["id"])[0]["cpu"] == sample["cpu"]
    clock[0] += 31
    sample["observed_at"] = clock[0]
    sample["container_resources"] = [
        {**container(), "container_id": "b" * 64, "restart_count": 0}
    ]
    store.observe(host["id"], "revision", sample, [])
    assert [
        item["container_resources"][0]["container_id"]
        for item in store.samples(host["id"])
    ] == ["a" * 64, "b" * 64]


def test_relay_container_resources_are_included():
    relay = {**container(), "service": "relay", "container_id": "b" * 64}
    runner = Runner(json.dumps(relay))
    result = ResourceCollector(runner).containers(
        [{"Service": "relay", "ID": "b" * 64}]
    )
    assert result == [relay]


def test_unobservable_service_row_does_not_drop_other_resource_evidence():
    runner = Runner(json.dumps(container()))
    result = ResourceCollector(runner).containers(
        [
            {"Service": "relay", "ID": None, "State": None},
            {"Service": "core", "ID": "a" * 64},
        ]
    )
    assert result == [container()]
    assert len(runner.calls) == 1
