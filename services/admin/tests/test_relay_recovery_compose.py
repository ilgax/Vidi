from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
COMPOSE = (ROOT / "docker-compose.yml").read_text(encoding="utf-8")


def test_relay_recovery_material_is_wired_into_base_compose() -> None:
    expected = (
        "RELAY_CA_CERT_FILE: ${RELAY_ISSUER_DIRECTORY:+/run/relay-issuer/ca.pem}",
        "RELAY_CA_KEY_FILE: ${RELAY_ISSUER_DIRECTORY:+/run/relay-issuer/key.pem}",
        "RELAY_STORAGE_KEYRING_FILE: ${RELAY_STORAGE_DIRECTORY:+/run/relay-storage/keys.json}",
        "BACKUP_RELAY_CA_CERT_FILE: ${RELAY_ISSUER_DIRECTORY:+/recovery/relay-issuer/ca.pem}",
        "BACKUP_RELAY_CA_KEY_FILE: ${RELAY_ISSUER_DIRECTORY:+/recovery/relay-issuer/key.pem}",
        "BACKUP_RELAY_KEYRING_FILE: ${RELAY_STORAGE_DIRECTORY:+/recovery/relay-storage/keys.json}",
        "${RELAY_ISSUER_DIRECTORY:-relay_unconfigured_issuer}:/recovery/relay-issuer:ro",
        "${RELAY_STORAGE_DIRECTORY:-relay_unconfigured_storage}:/recovery/relay-storage:ro",
    )
    for contract in expected:
        assert contract in COMPOSE

    # The backup container runs as uid/gid 1000, while production Relay
    # recovery material is root:65534 mode 0640.
    assert 'group_add:\n      - "65534"' in COMPOSE


def test_relay_control_plane_mounts_are_safe_when_unconfigured() -> None:
    assert "${RELAY_ISSUER_DIRECTORY:-relay_unconfigured_issuer}:/run/relay-issuer:ro" in COMPOSE
    assert "${RELAY_STORAGE_DIRECTORY:-relay_unconfigured_storage}:/run/relay-storage:ro" in COMPOSE
    assert "relay_unconfigured_issuer:" in COMPOSE
    assert "relay_unconfigured_storage:" in COMPOSE
