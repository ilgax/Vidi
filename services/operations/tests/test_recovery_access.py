import json
from concurrent.futures import ThreadPoolExecutor
from types import SimpleNamespace

import pytest
from vidi_ops.auth import Auth
from vidi_ops.recovery_access import RecoveryAccess
from vidi_ops.store import Store


@pytest.fixture
def access(tmp_path):
    clock = [100000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    auth = Auth(store, "https://ops.test", "ops.test")
    auth.bootstrap("dev", "initial-password-long-enough")
    with store.connect() as connection:
        user = dict(connection.execute("SELECT * FROM operators").fetchone())
    session = auth.new_session(user, True)
    return RecoveryAccess(auth), auth.session(session), session, clock


def test_codes_are_hashed_tested_and_one_use_before_restricted_recovery(access):
    recovery, user, old_session, _ = access
    draft = recovery.generate(user)
    assert len(set(draft["codes"])) == 8
    assert recovery.status(user)["ready"] is False
    with pytest.raises(PermissionError):
        recovery.login("dev", draft["codes"][1], "test")
    with recovery.store.connect() as connection:
        stored = json.dumps(
            [dict(row) for row in connection.execute("SELECT * FROM recovery_codes")]
        )
    assert all(
        code not in stored and code.replace("-", "")[2:] not in stored
        for code in draft["codes"]
    )
    assert recovery.activate(user, draft["batch"], draft["codes"][0])["remaining"] == 7
    assert recovery.activate(user, draft["batch"], draft["codes"][0])["remaining"] == 7
    with pytest.raises(PermissionError):
        recovery.login("dev", draft["codes"][0], "test")
    token = recovery.login("dev", draft["codes"][1].lower().replace("-", " "), "test")
    recovered = recovery.auth.session(token)
    assert recovered["recovery"] and recovery.status(recovered)["remaining"] == 6
    with pytest.raises(PermissionError):
        recovery.auth.session(token, elevated=True)
    with pytest.raises(PermissionError):
        recovery.auth.session(old_session)
    with pytest.raises(PermissionError):
        recovery.login("dev", draft["codes"][1], "test")


def test_abandoned_or_expired_replacement_never_invalidates_active_codes(access):
    recovery, user, _, clock = access
    previous = recovery.generate(user)
    recovery.activate(user, previous["batch"], previous["codes"][0])
    replacement = recovery.generate(user)
    clock[0] += 901
    with pytest.raises(PermissionError):
        recovery.activate(user, replacement["batch"], replacement["codes"][0])
    assert recovery.status(user)["remaining"] == 7
    token = recovery.login("dev", previous["codes"][1], "test")
    assert recovery.auth.session(token)["recovery"]


def test_activation_retires_previous_codes_and_concurrent_use_cannot_replay(access):
    recovery, user, _, _ = access
    old = recovery.generate(user)
    recovery.activate(user, old["batch"], old["codes"][0])
    new = recovery.generate(user)
    recovery.activate(user, new["batch"], new["codes"][0])
    with pytest.raises(PermissionError):
        recovery.login("dev", old["codes"][1], "test")

    def login(client):
        try:
            return recovery.login("dev", new["codes"][1], client)
        except PermissionError:
            return None

    with ThreadPoolExecutor(max_workers=2) as pool:
        results = list(pool.map(login, ["client-a", "client-b"]))
    assert sum(value is not None for value in results) == 1
    assert recovery.status(user)["remaining"] == 6


def test_recovery_can_reset_password_and_register_a_key_then_revokes_recovery_session(
    access, monkeypatch
):
    recovery, user, _, clock = access
    draft = recovery.generate(user)
    recovery.activate(user, draft["batch"], draft["codes"][0])
    token = recovery.login("dev", draft["codes"][1], "test")
    recovered = recovery.auth.session(token)
    with pytest.raises(PermissionError):
        recovery.reset_password(user, "unapproved-password-change")
    token2 = recovery.reset_password(recovered, "replacement-password-long-enough")
    with pytest.raises(PermissionError):
        recovery.auth.session(token)
    with pytest.raises(PermissionError):
        recovery.auth.login("dev", "initial-password-long-enough", "test")
    assert recovery.auth.login("dev", "replacement-password-long-enough", "test")
    recovered = recovery.auth.session(token2)
    with recovery.store.connect() as connection:
        connection.execute(
            "INSERT INTO passkeys VALUES(?,?,?,?,?)",
            ("bG9zdA", user["id"], "a2V5", 0, "Lost key"),
        )
    challenge = recovery.auth.begin(recovered, "register")
    monkeypatch.setattr(
        "vidi_ops.auth.verify_registration_response",
        lambda **_: SimpleNamespace(
            credential_id=b"replacement-key",
            credential_public_key=b"public-key",
            sign_count=0,
        ),
    )
    normal = recovery.auth.finish(recovered, challenge["id"], {})
    assert recovery.auth.session(normal, elevated=True)["recovery"] == 0
    with pytest.raises(PermissionError):
        recovery.auth.session(token2)
    clock[0] += 601
    token3 = recovery.login("dev", draft["codes"][2], "test")
    clock[0] += 601
    with pytest.raises(PermissionError):
        recovery.auth.session(token3)


def test_revoked_session_cannot_replace_codes(access):
    recovery, user, _, _ = access
    with recovery.store.connect() as connection:
        connection.execute("UPDATE operators SET version=version+1")
    with pytest.raises(PermissionError):
        recovery.generate(user)
