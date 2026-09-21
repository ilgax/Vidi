import json

import pytest
from tests.test_log_capture import QUERY, Runner, read
from vidi_ops.contracts import CAPABILITIES, validate
from vidi_ops.log_capture import entry, timestamp_key

DEVICE = "12345678-1234-4234-8234-123456789abc"
COMMAND = "abcdefab-1234-4234-8234-123456789abc"


def test_cross_service_order_uses_instants_not_timezone_strings():
    rows = [
        {"timestamp": "2026-09-15T01:00:00+03:00"},
        {"timestamp": "2026-09-14T23:00:00Z"},
    ]
    assert sorted(rows, key=timestamp_key) == rows


def test_exact_device_message_command_and_text_filters():
    runner = Runner(
        f'2026-09-15T00:00:00Z level=error device_id={DEVICE} message_id=m1 command_uuid={COMMAND} msg="persistence failed"\n'
        f'2026-09-15T00:00:01Z level=info msg="device_id={DEVICE} message_id=m1"'
    )
    result = read(
        runner,
        {
            **QUERY,
            "device_id": DEVICE,
            "message_id": "m1",
            "command_uuid": COMMAND,
            "text": "PERSISTENCE",
            "severity": "error",
        },
    )
    assert len(result["data"]["entries"]) == 1
    assert result["data"]["entries"][0]["device_id"] == DEVICE
    assert runner.commands[0][-1] == "core"
    assert "logs" in runner.commands[0]
    assert DEVICE not in runner.commands[0]  # Filtering never interpolates shell input.


def test_only_structured_identity_is_used_never_ip_or_message_text():
    spoof = json.dumps({"device_id": DEVICE, "level": "error"})
    assert "device_id" not in entry("level=info msg=" + json.dumps(spoof))
    assert "device_id" not in entry(
        f'level=info msg="device_id={DEVICE}" remote_ip=192.0.2.1'
    )
    assert entry('{"device_id":"' + DEVICE + '","level":"warn"}')["device_id"] == DEVICE
    assert "device_id" not in entry(f"level=info device_id={DEVICE} device_id={DEVICE}")


@pytest.mark.parametrize(
    "patch",
    [
        {"device_id": "not-a-uuid"},
        {"command_uuid": "x;reboot"},
        {"message_id": "x\ny"},
        {"text": "x" * 201},
        {"text": []},
        {"service": "all;kill"},
    ],
)
def test_malformed_filters_do_not_reach_executor(patch):
    runner = Runner()
    with pytest.raises(ValueError):
        read(runner, {**QUERY, **patch})
    assert not runner.commands


def test_all_sources_are_bounded_read_only_and_failures_are_explicit():
    runner = Runner("2026-09-15T00:00:00Z level=info msg=ok")
    result = read(runner, {**QUERY, "service": "all"})
    assert len(result["data"]["entries"]) == 8
    # Six application services including Relay, plus the two Operations units.
    assert len(runner.commands) == 8
    assert all(
        "logs" in command or command[0] == "journalctl" for command in runner.commands
    )
    assert any(command[-1] == "relay" for command in runner.commands)
    assert not CAPABILITIES["search_logs"].disruptive
    assert read(Runner(code=1), {**QUERY, "service": "all"})["exit_code"] != 0
    with pytest.raises(ValueError):
        validate("search_logs", {**QUERY, "service": "all"}, "verifier")


def test_dns_v2_credential_path_redacted_before_log_export():
    from vidi_ops.contracts import redact

    secret = "a-test-credential-that-must-not-survive"
    device = "12345678-1234-4234-8234-123456789abc"
    for path in [
        f"/dns-query/{device}/{secret}",
        f"/dns-query/bad/{secret}/extra",
        f"/dns-query/{secret}",
    ]:
        raw = f'{{"device_id":"{device}","path":"{path}?dns=wire-data"}}'
        assert secret not in redact(raw)
        assert "wire-data" not in redact(raw)
        assert device in redact(raw)


def test_dns_claim_is_not_authenticated_device_activity():
    for event_type in ["dns.proxy_request", "dns.credential_rejected"]:
        line = json.dumps(
            {"event_type": event_type, "claimed_device_id": DEVICE, "level": "warn"}
        )
        assert "device_id" not in entry(line)
        result = read(Runner(line), {**QUERY, "device_id": DEVICE})
        assert result["data"]["entries"] == []
    assert (
        entry(json.dumps({"event_type": "dns.authenticated", "device_id": DEVICE}))[
            "device_id"
        ]
        == DEVICE
    )
