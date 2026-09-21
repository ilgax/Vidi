import pytest
from vidi_ops.contracts import canonical, sanitize, validate
from vidi_ops.log_capture import capture, entry

QUERY = {
    "service": "core",
    "since": 100,
    "until": 200,
    "severity": "all",
    "request_id": "",
}


class Runner:
    def __init__(self, output="", code=0):
        self.output, self.code, self.commands = output, code, []

    def run(self, command):
        self.commands.append(command)
        return self.code, self.output


def read(runner, query=None, role="production"):
    return capture(
        runner,
        lambda *args: ["docker", "compose", *args],
        query or QUERY,
        role,
        clock=lambda: 200.5,
    )


@pytest.mark.parametrize(
    "patch",
    [
        {"service": "core; reboot"},
        {"service": "/var/log/auth.log"},
        {"since": True},
        {"since": 0},
        {"until": 100},
        {"until": 86501},
        {"severity": []},
        {"severity": "emergency"},
        {"request_id": "foo\nbar"},
        {"request_id": "a" * 129},
        {"request_id": None},
        {"shell": "anything"},
    ],
)
def test_invalid_search_cannot_reach_a_host_command(patch):
    runner = Runner()
    with pytest.raises(ValueError):
        read(runner, {**QUERY, **patch})
    assert not runner.commands


def test_log_sources_are_role_scoped_and_search_is_a_separate_capability():
    for role, source in [
        ("verifier", "core"),
        ("verifier", "vidi-backup.timer"),
        ("production", "vidi-backup-verify.timer"),
    ]:
        with pytest.raises(ValueError):
            validate("search_logs", {**QUERY, "service": source}, role)
    runner = Runner()
    read(runner)
    assert runner.commands == [
        [
            "docker",
            "compose",
            "logs",
            "--no-color",
            "--no-log-prefix",
            "--timestamps",
            "--tail",
            "500",
            "--since",
            "100",
            "--until",
            "200",
            "core",
        ]
    ]
    runner = Runner()
    read(runner, {**QUERY, "service": "vidi-backup-verify.timer"}, "verifier")
    assert runner.commands[0][-2:] == ["--unit", "vidi-backup-verify.service"]
    assert "@100" in runner.commands[0] and "--quiet" in runner.commands[0]
    with pytest.raises(ValueError, match="future"):
        read(Runner(), {**QUERY, "until": 300})


def test_filters_use_recognized_levels_and_complete_request_identity():
    runner = Runner(
        '2026-09-12T17:00:00.123456789Z {"level":"error","request_id":"req-1","message":"failed"}\n'
        "2026-09-12T17:00:01Z level=warn request_id=req-1 slow\n"
        "2026-09-12T17:00:02Z level=error request_id=req-10 different request\n"
        "2026-09-12T17:00:03Z ordinary text mentioning error and req-1"
    )
    result = read(runner, {**QUERY, "severity": "error", "request_id": "req-1"})["data"]
    assert result["scanned"] == 4 and not result["truncated"]
    assert len(result["entries"]) == 1 and result["entries"][0]["request_id"] == "req-1"
    assert result["entries"][0]["timestamp"].endswith("123456789Z")
    assert (
        entry(
            '2026-09-12T17:00:00.123456+0000 host app[7]: level=warn request_id="req-1" slow'
        )["severity"]
        == "warning"
    )
    assert entry("ordinary message mentions error")["severity"] == "unknown"


@pytest.mark.parametrize(
    "line",
    [
        '{"message":"level=error request_id=req-1 diagnostic text"}',
        'message="level=error request_id=req-1 diagnostic text"',
        "error rates increased",
        "level=info level=error request_id=req-1 request_id=req-2 ambiguous",
    ],
)
def test_message_text_and_ambiguous_fields_do_not_supply_filter_identity(line):
    parsed = entry(line)
    assert parsed["severity"] == "unknown" and parsed["request_id"] is None


def test_redaction_precedes_filtering_and_exportable_output_has_no_secret_canaries():
    runner = Runner(
        "INFO: -----BEGIN PRIVATE KEY-----\n"
        "ERROR: short-key-canary\n"
        "INFO: -----END PRIVATE KEY-----\n"
        '{"level":"error","request_id":"req-1","password":"credential-canary"}\n'
        "level=error request_id=req-1 safe failure"
    )
    result = read(runner)
    assert "canary" not in canonical(sanitize(result))
    assert "[redacted key material]" in canonical(result)
    selected = read(runner, {**QUERY, "severity": "error"})["data"]["entries"]
    assert len(selected) == 1 and selected[0]["message"].endswith("safe failure")


def test_failed_command_never_looks_like_an_empty_success_and_capture_limits_are_explicit():
    failed = read(Runner("password=private-canary", 124))
    assert (
        failed["exit_code"] == 124
        and "data" not in failed
        and "canary" not in canonical(failed)
    )
    assert read(Runner())["data"]["entries"] == []
    assert read(Runner("\n".join("line" for _ in range(500))))["data"]["truncated"]
    assert read(Runner("[oversized log line omitted]"))["data"]["truncated"]
    assert read(Runner("long message " * 150))["data"]["truncated"]


def test_adapter_can_capture_logs_during_interrupted_maintenance_without_mutations(
    tmp_path,
):
    import time

    from vidi_ops.executor import Adapter

    (tmp_path / ".deploy").mkdir()
    (tmp_path / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2\n")
    runner = Runner("level=info recovered diagnostics")
    adapter = Adapter(tmp_path, "production", tmp_path / "state", runner)
    adapter.maintenance.owner.write_text("pending-maintenance\n")
    now = int(time.time())
    result = adapter.execute(
        "search_logs", {**QUERY, "since": now - 60, "until": now}, None
    )
    assert result["exit_code"] == 0
    assert result["data"]["entries"][0]["severity"] == "info"
    assert len(runner.commands) == 1 and "logs" in runner.commands[0]
    assert adapter.maintenance.owner.read_text() == "pending-maintenance\n"


def test_relay_is_a_first_class_production_log_source():
    from vidi_ops.contracts import ALL_LOG_SERVICES, SERVICES
    from vidi_ops.log_capture import validate_query

    assert "relay" in SERVICES and "relay" in ALL_LOG_SERVICES
    query = validate_query(
        {"service": "relay", "since": 100, "until": 200}, "production"
    )
    assert query["service"] == "relay"


def test_relay_log_capture_uses_its_normal_production_compose_project(tmp_path):
    import time

    from vidi_ops.executor import Adapter

    (tmp_path / ".deploy").mkdir()
    (tmp_path / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2\n")
    runner = Runner("level=info relay diagnostics")
    adapter = Adapter(tmp_path, "production", tmp_path / "state", runner)
    now = int(time.time())
    result = adapter.execute(
        "search_logs",
        {**QUERY, "service": "relay", "since": now - 60, "until": now},
        None,
    )
    assert result["exit_code"] == 0
    assert len(runner.commands) == 1
    command = runner.commands[0]
    assert "deploy/relay.compose.yml" in command
    assert command[-1] == "relay"
    assert "docker-compose.yml" not in command
