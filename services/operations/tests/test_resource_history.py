from vidi_ops.resource_history import metrics
from vidi_ops.store import Store


def test_hourly_ratios_use_matching_capacity_and_keep_earlier_peak(tmp_path):
    clock = [7200.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")
    for size, free in ((100, 10), (1000, 900)):
        store.observe(
            host["id"],
            "1",
            {
                "observed_at": clock[0],
                "disk": {"total": size, "free": free, "used": size - free},
                "cpu": {"busy_percent": 80.0 if size == 100 else 5.0},
            },
            [],
        )
        clock[0] += 31
    values = store.samples(host["id"], True)[0]["metrics"]
    assert values["disk_used_percent"] == {
        "min": 10.0,
        "max": 90.0,
        "samples": 2,
        "first_at": 7200.0,
        "last_at": 7231.0,
    }
    assert values["cpu_busy_percent"]["max"] == 80.0
    # Missing counters cannot reset the peak, increment coverage or create zeros.
    store.observe(host["id"], "1", {"observed_at": clock[0]}, [])
    assert store.samples(host["id"], True)[0]["metrics"] == values


def test_cached_docker_scan_stays_in_original_hour_and_is_counted_once(tmp_path):
    clock = [7201.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Production", "production")
    docker = {"observed_at": 7199.0, "rows": [{"category": "Images", "size": "2.5GB"}]}
    for _ in range(3):
        store.observe(
            host["id"], "1", {"observed_at": clock[0], "docker_disk": docker}, []
        )
        clock[0] += 31
    hours = store.samples(host["id"], True)
    assert hours[0]["at"] == 3600
    assert hours[0]["metrics"]["docker_images_bytes"] == {
        "min": 2500000000.0,
        "max": 2500000000.0,
        "samples": 1,
        "first_at": 7199.0,
        "last_at": 7199.0,
    }
    assert "docker_images_bytes" not in hours[1].get("metrics", {})


def test_invalid_missing_zero_capacity_and_stale_metrics_have_no_value():
    assert (
        metrics(
            {
                "observed_at": 1000.0,
                "memory": {
                    "MemTotal": 0,
                    "MemAvailable": 0,
                    "SwapTotal": 0,
                    "SwapFree": 0,
                },
                "disk": {"total": 100, "free": 110},
                "cpu": {"busy_percent": float("nan"), "iowait_percent": True},
                "docker_disk": {
                    "observed_at": 600.0,
                    "rows": [{"category": "Images", "size": "1GB"}],
                },
            }
        )
        == {}
    )
