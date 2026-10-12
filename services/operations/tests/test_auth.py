from concurrent.futures import ThreadPoolExecutor
from threading import Event
from types import SimpleNamespace

import pytest
from vidi_ops.auth import Auth, encode
from vidi_ops.store import Store


def test_concurrent_first_registration_requires_authorization_after_owner_enrolls(
    tmp_path, monkeypatch
):
    auth = Auth(Store(tmp_path / "ops.sqlite"), "https://ops.test", "ops.test")
    auth.bootstrap("dev", "initial-password-long-enough")
    owner = auth.session(auth.login("dev", "initial-password-long-enough", "owner"))
    contender = auth.session(
        auth.login("dev", "initial-password-long-enough", "contender")
    )
    verifying, release = Event(), Event()

    def verify(credential, **_):
        if credential["id"] == "contender":
            verifying.set()
            assert release.wait(10), "Concurrent owner registration did not finish"
        return SimpleNamespace(
            credential_id=credential["id"].encode(),
            credential_public_key=b"test-public-key",
            sign_count=0,
        )

    monkeypatch.setattr("vidi_ops.auth.verify_registration_response", verify)
    challenge = auth.begin(contender, "register")
    with ThreadPoolExecutor(max_workers=1) as pool:
        finishing = pool.submit(
            auth.finish, contender, challenge["id"], {"id": "contender"}
        )
        try:
            assert verifying.wait(10), "First registration did not reach verification"
            owner_challenge = auth.begin(owner, "register")
            owner_token = auth.finish(owner, owner_challenge["id"], {"id": "owner"})
        finally:
            release.set()
        with pytest.raises(PermissionError, match="Passkey verification failed"):
            finishing.result(timeout=10)

    with auth.store.connect() as connection:
        assert [row[0] for row in connection.execute("SELECT id FROM passkeys")] == [
            encode(b"owner")
        ]
        assert connection.execute("SELECT count(*) FROM challenges").fetchone()[0] == 0
    with pytest.raises(PermissionError, match="Verify an existing passkey"):
        auth.begin(contender, "register")
    # A recently verified owner can still add a second credential normally.
    verified_owner = auth.session(owner_token, elevated=True)
    second = auth.begin(verified_owner, "register")
    token = auth.finish(verified_owner, second["id"], {"id": "second-owner-key"})
    assert auth.session(token, elevated=True)["id"] == owner["id"]
    with auth.store.connect() as connection:
        assert connection.execute("SELECT count(*) FROM passkeys").fetchone()[0] == 2


def test_passkey_verification_lasts_for_the_whole_session(tmp_path):
    clock = [1000.0]
    store = Store(tmp_path / "ops.sqlite")
    store.clock = lambda: clock[0]
    auth = Auth(store, "https://ops.test", "ops.test")
    auth.bootstrap("dev", "initial-password-long-enough")
    password_only = auth.login("dev", "initial-password-long-enough", "client")
    user = auth.session(password_only)
    verified = auth.new_session(user, verified=True)
    clock[0] += 3000
    assert auth.session(verified, elevated=True)["id"] == user["id"]
    with pytest.raises(PermissionError, match="Verify your Operations passkey"):
        auth.session(password_only, elevated=True)
    clock[0] += 601
    with pytest.raises(PermissionError, match="Sign in to Operations"):
        auth.session(verified, elevated=True)
