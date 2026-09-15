"""DNS v2 defaults, rollout, safe previews, and teacher privacy."""

import plistlib
from unittest.mock import AsyncMock

import pytest
from fastapi import HTTPException

from app.config import settings
from app.core.device_privacy import scrub
from app.core.ios_dns import current_ios_dns, dns_preview, snapshot_ios_dns
from app.models.system_setting import SystemSetting
from app.schemas.ios_dns import IOSDNSConfig
from tests.conftest import MockScalarResult


def test_v2_default_and_preview(monkeypatch):
    monkeypatch.setattr(settings, "DNS_PUBLIC_URL", "https://dns.example.test")
    config = IOSDNSConfig()
    snapshot = snapshot_ios_dns(config)
    assert snapshot.server_url == "https://dns.example.test/dns-query"
    xml = dns_preview(config)
    payload = plistlib.loads((f'<plist version="1.0">{xml}</plist>').encode())
    assert payload["DNSSettings"] == {
        "DNSProtocol": "HTTPS",
        "ServerURL": "https://dns.example.test/dns-query/{device_id}/[REDACTED]",
    }
    assert payload["OnDemandRules"] == [
        {
            "Action": "Connect",
            "URLStringProbe": "http://captive.apple.com/hotspot-detect.html",
        }
    ]
    assert "23.94.105.198" not in xml


@pytest.mark.parametrize(
    "url",
    [
        "",
        "http://dns.test",
        "https://user:pass@dns.test",
        "https://dns.test/path",
        "https://dns.test?secret",
    ],
)
def test_v2_missing_or_unsafe_infrastructure_fails_closed(monkeypatch, url):
    monkeypatch.setattr(settings, "DNS_PUBLIC_URL", url)
    with pytest.raises(HTTPException) as failure:
        snapshot_ios_dns(IOSDNSConfig())
    assert failure.value.status_code == 503
    assert "secret" not in failure.value.detail


async def test_rollout_keeps_legacy_until_activated(monkeypatch):
    legacy = {
        "payload_scope": "System",
        "dns_protocol": "HTTPS",
        "include_server_url": True,
        "server_addresses": ["23.94.105.198"],
        "include_identity": True,
        "on_demand_action": "Connect",
        "supplemental_match_domains": None,
        "allow_failover": None,
    }
    session = AsyncMock()
    session.execute.return_value = MockScalarResult(
        SystemSetting(key="ios_dns_payload", value=legacy)
    )
    monkeypatch.setattr(settings, "IOS_DNS_V2_ENABLED", False)
    old = await current_ios_dns(session)
    assert old.auth_mode == "mtls_legacy" and old.url_string_probe is None
    frozen = snapshot_ios_dns(old)
    monkeypatch.setattr(settings, "IOS_DNS_V2_ENABLED", True)
    assert (await current_ios_dns(session)) == IOSDNSConfig()
    assert frozen.auth_mode == "mtls_legacy"
    assert "auth_mode" not in legacy


def test_teacher_projection_strips_credential_internals():
    assert scrub(
        {
            "device": {
                "dns_credential_hash": "hash",
                "dns_credential_nonce": "nonce",
                "dns_credential_created_at": "date",
                "dns_credential_last_used_at": "date",
                "name": "iPad",
            }
        }
    ) == {"device": {"name": "iPad"}}


@pytest.mark.parametrize("mode", ["url_credential_v2", "mtls_legacy"])
async def test_blackbox_uses_evidence_for_correct_auth_mode(mode):
    import uuid
    from datetime import UTC, datetime

    from app.routers.dev_blackbox import diagnostic_chain
    from tests.test_blackbox import mapping_result

    now = datetime.now(UTC)
    session = AsyncMock()
    device = {
        "platform": "ios",
        "ios_dns_config": {"auth_mode": mode},
        "management_ready_at": now,
        "last_management_checkin": now,
        "dns_credential_created_at": now,
        "dns_credential_last_used_at": now,
    }
    event = {
        "id": 1,
        "event_type": "profile.generated",
        "occurred_at": now,
        "service": "core",
        "metadata": {"identity_linked": True},
        "severity": "info",
    }
    session.execute.side_effect = [
        mapping_result([device]),
        mapping_result([event]),
        mapping_result([]),
    ]
    data = (await diagnostic_chain(uuid.uuid4(), session))["data"]
    stages = {item["key"]: item for item in data["stages"]}
    assert data["dns_auth_mode"] == mode
    if mode == "url_credential_v2":
        assert "identity_link" not in stages
        assert stages["credential"]["status"] == stages["auth"]["status"] == "confirmed"
        assert stages["processed"]["status"] == "unknown"
    else:
        assert stages["identity_link"]["status"] == "confirmed"
        assert "credential" not in stages
    assert "dns_credential_hash" not in str(data)


def test_teacher_cannot_read_or_override_dns_diagnostics(
    client, mock_session, teacher_id, student_id
):
    from tests.conftest import make_user
    from tests.test_teacher import set_auth_override

    set_auth_override(client, mock_session, make_user(teacher_id, "teacher"))
    assert client.get("/api/teacher/ios-dns-config").status_code == 403
    assert (
        client.post(
            "/api/teacher/tokens",
            json={
                "student_id": str(student_id),
                "target_platform": "ios",
                "ios_dns_config": {},
            },
        ).status_code
        == 403
    )
    mock_session.add.assert_not_called()


def test_enrollment_key_is_core_only_despite_shared_env_file():
    from pathlib import Path

    import yaml

    compose = yaml.safe_load(
        (Path(__file__).resolve().parents[3] / "docker-compose.yml").read_text()
    )
    for name, service in compose["services"].items():
        if "env_file" in service and name != "core":
            assert service["environment"]["DNS_CREDENTIAL_KEY"] == ""
    assert (
        compose["services"]["core"]["environment"]["DNS_CREDENTIAL_KEY"]
        == "${DNS_CREDENTIAL_KEY:-}"
    )
