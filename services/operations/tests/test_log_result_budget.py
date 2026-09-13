import time

from vidi_ops.contracts import RESULT_LIMIT, canonical
from vidi_ops.log_capture import capture
from vidi_ops.store import Store


def test_unicode_log_capture_can_complete_and_replay(tmp_path):
    class Runner:
        def run(self, *args, **kwargs):
            return 0, "\n".join(
                "INFO: " + "処理が完了しました。" * 12 for _ in range(300)
            )

    now = int(time.time())
    arguments = {"service": "core", "since": now - 60, "until": now}
    result = capture(Runner(), lambda *args: list(args), arguments, "production")
    assert len(canonical(result)) <= RESULT_LIMIT
    assert 0 < len(result["data"]["entries"]) < 300
    assert result["data"]["truncated"] is True
    store = Store(tmp_path / "ops.sqlite")
    host = store.register_host("dev", "Host", "production")["id"]
    store.observe(host, "revision", {}, ["search_logs"])
    operation = store.submit("dev", host, "search_logs", arguments, "request-001", None)
    claimed = store.claim(host)
    for _ in range(2):
        store.complete(host, operation["id"], claimed["receipt"], "succeeded", result)
    assert store.operations()[0]["status"] == "succeeded"


def test_executor_repairs_legacy_unicode_receipt_without_reexecuting(tmp_path):
    import json
    import sqlite3

    import httpx
    from vidi_ops.contracts import digest, validate
    from vidi_ops.executor import Executor

    class Adapter:
        state = tmp_path
        role = "production"

        def diagnostics(self):
            return {}

        def revision(self):
            return "revision"

        def capabilities(self):
            return ["search_logs"]

        def execute(self, *args):
            raise AssertionError("Completed log capture must not run again")

    arguments = validate(
        "search_logs", {"service": "core", "since": 100, "until": 200}, "production"
    )
    fingerprint = digest(["host", "search_logs", arguments, None])
    operation = {
        "id": "op",
        "host": "host",
        "action": "search_logs",
        "arguments": canonical(arguments),
        "expected_revision": None,
        "fingerprint": fingerprint,
        "receipt": "receipt",
    }
    received = []

    def transport(request):
        if request.url.path.endswith("/claim"):
            return httpx.Response(200, json={"operation": operation})
        if "/operations/" in request.url.path:
            received.append(json.loads(request.content))
            assert len(canonical(received[-1]["result"])) <= RESULT_LIMIT
        return httpx.Response(200, json={})

    executor = Executor(
        Adapter(),
        "https://ops.example.test",
        "host",
        "a" * 48,
        httpx.MockTransport(transport),
    )
    oversized = {"data": {"entries": [{"message": "処" * 120} for _ in range(300)]}}
    with sqlite3.connect(executor.ledger) as connection:
        connection.execute(
            "INSERT INTO receipts VALUES(?,?,?,?)",
            ("op", fingerprint, "succeeded", canonical(oversized)),
        )
    executor.once()
    executor.once()
    assert received[0] == received[1]
    assert received[0]["status"] == "succeeded"
    assert received[0]["result"]["data"]["truncated"] is True
    with sqlite3.connect(executor.ledger) as connection:
        assert (
            len(connection.execute("SELECT result FROM receipts").fetchone()[0])
            <= RESULT_LIMIT
        )
