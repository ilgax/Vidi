import json
import os
import time

import httpx
import pytest
from vidi_ops.contracts import digest
from vidi_ops.executor import Adapter, Executor


@pytest.mark.skipif(os.name != "posix", reason="Native host lock contention")
def test_busy_host_fails_before_mutation_and_completed_receipt_does_not_replay(
    tmp_path, monkeypatch
):
    import fcntl

    class NoCommands:
        def run(self, *args, **kwargs):
            pytest.fail("A request rejected by the host lock must never execute")

    adapter = Adapter(tmp_path, "production", tmp_path / "state", NoCommands())
    monkeypatch.setattr(adapter, "capabilities", lambda: ["reconcile"])
    monkeypatch.setattr(adapter, "diagnostics", dict)
    (tmp_path / ".deploy").mkdir()
    revision = adapter.revision()
    operation = {
        "id": "busy-host-request",
        "host": "production",
        "action": "reconcile",
        "arguments": "{}",
        "expected_revision": revision,
        "fingerprint": digest(["production", "reconcile", {}, revision]),
        "created": time.time(),
        "expires": time.time() + 300,
        "receipt": "claim",
    }
    results = []

    def transport(request):
        if request.url.path.endswith("/claim"):
            return httpx.Response(200, json={"operation": operation})
        if "/operations/" in request.url.path:
            results.append(json.loads(request.content))
        return httpx.Response(200, json={"ok": True})

    executor = Executor(
        adapter, "https://ops.example.test", "production", "a" * 48,
        httpx.MockTransport(transport),
    )
    with (tmp_path / ".deploy/operations.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        executor.once()
    executor.once()
    assert [result["status"] for result in results] == ["failed", "failed"]
    assert all("Another host operation is running" in result["result"]["message"] for result in results)
    assert adapter.revision() == revision
