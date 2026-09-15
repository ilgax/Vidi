"""Authoritative allowlist, permissions, token snapshots and preview semantics."""

import plistlib
import uuid
from unittest.mock import AsyncMock

import pytest
from pydantic import ValidationError

from app.core.ios_dns import configuration_response, snapshot_ios_dns
from app.models.enrollment_token import EnrollmentToken
from app.models.system_setting import SystemSetting
from app.schemas.ios_dns import IOSDNSConfig
from tests.conftest import MockScalarResult, make_user
from tests.test_teacher import set_auth_override


@pytest.mark.parametrize(
    "override",
    [
        {"server_addresses": ["bad-ip"]},
        {"server_addresses": []},
        {"server_addresses": ["fe80::1%en0"]},
        {"supplemental_match_domains": ["https://example.com"]},
        {"supplemental_match_domains": ["bad..example"]},
        {"supplemental_match_domains": []},
        {"payload_scope": "User"},
        {"dns_protocol": "TLS"},
        {"on_demand_action": "Disconnect"},
        {"allow_failover": "false"},
        {"include_identity": 1},
        {"PayloadCertificateUUID": str(uuid.uuid4())},
        {"server_url": "https://attacker.test"},
        {"p12": "secret"},
        {"private_key": "secret"},
    ],
)
def test_invalid_config_rejected(override):
    with pytest.raises(ValidationError):
        IOSDNSConfig.model_validate(override)


def test_normalizes_lists_and_preview_omits_keys():
    config = IOSDNSConfig(
        server_addresses=[" 2001:db8::1 ", "2001:db8::1"],
        supplemental_match_domains=[" *.EXAMPLE.com. ", "*.example.com"],
    )
    assert config.server_addresses == ["2001:db8::1"]
    assert config.supplemental_match_domains == ["*.example.com"]
    config = IOSDNSConfig(
        server_addresses=None,
        on_demand_action=None,
        supplemental_match_domains=None,
        include_server_url=False,
        include_identity=False,
        allow_failover=False,
    )
    preview = configuration_response(config)["preview"]
    payload = plistlib.loads(
        ('<?xml version="1.0"?><plist version="1.0">' + preview + "</plist>").encode()
    )
    assert payload == {
        "PayloadType": "com.apple.dnsSettings.managed",
        "DNSSettings": {"DNSProtocol": "HTTPS", "AllowFailover": False},
    }
    assert snapshot_ios_dns(config).server_url is None


def prepare_issue(client, mock_session, teacher_id, student_id, config=None):
    set_auth_override(client, mock_session, make_user(teacher_id))
    student = make_user(student_id, "student", created_by=teacher_id)
    mock_session.execute = AsyncMock(
        side_effect=[
            MockScalarResult(student),
            MockScalarResult(
                SystemSetting(
                    key="ios_dns_payload", value=(config or IOSDNSConfig()).model_dump()
                )
            ),
        ]
    )

    async def refresh(token):
        token.id = uuid.uuid4()

    mock_session.refresh = AsyncMock(side_effect=refresh)


@pytest.mark.parametrize(
    "platform,custom", [("android", False), ("ios", False), ("ios", True)]
)
def test_token_snapshot(client, mock_session, teacher_id, student_id, platform, custom):
    config = IOSDNSConfig(server_addresses=None, on_demand_action=None)
    prepare_issue(client, mock_session, teacher_id, student_id, config)
    if custom:
        set_auth_override(client, mock_session, make_user(teacher_id, "dev"))
    body = {"student_id": str(student_id), "target_platform": platform}
    if custom:
        body["ios_dns_config"] = IOSDNSConfig(allow_failover=False).model_dump()
    response = client.post("/api/teacher/tokens", json=body)
    assert response.status_code == 201, response.text
    data = response.json()["data"]
    token = next(
        call.args[0]
        for call in mock_session.add.call_args_list
        if isinstance(call.args[0], EnrollmentToken)
    )
    assert token.target_platform == data["target_platform"] == platform
    if platform == "android":
        assert data["ios_dns_config"] is token.ios_dns_config is None
        assert token.ios_dns_source is None
        assert mock_session.execute.await_count == 1
    else:
        expected = snapshot_ios_dns(
            IOSDNSConfig(**body["ios_dns_config"]) if custom else config
        ).model_dump()
        assert data["ios_dns_config"] == token.ios_dns_config == expected
        assert token.ios_dns_source == ("custom" if custom else "default")
        config.server_addresses = ["1.1.1.1"]
        assert token.ios_dns_config == expected  # no mutable alias to the default


@pytest.mark.parametrize(
    "body",
    [
        {"target_platform": "android", "ios_dns_config": {}},
        {"target_platform": "ios", "ios_dns_config": {"server_addresses": ["invalid"]}},
        {"target_platform": "windows"},
        {},
    ],
)
def test_invalid_token_request_creates_nothing(
    client, mock_session, teacher_id, student_id, body
):
    set_auth_override(client, mock_session, make_user(teacher_id))
    response = client.post(
        "/api/teacher/tokens", json={"student_id": str(student_id), **body}
    )
    assert response.status_code == 422
    mock_session.add.assert_not_called()
    mock_session.commit.assert_not_awaited()


@pytest.mark.parametrize(
    "role,status", [("teacher", 403), ("student", 403), ("dev", 200)]
)
def test_default_write_uses_dev_permissions_and_audit(
    client, mock_session, teacher_id, role, status
):
    set_auth_override(client, mock_session, make_user(teacher_id, role))
    response = client.put("/api/dev/ios-dns-config", json=IOSDNSConfig().model_dump())
    assert response.status_code == status
    if status == 200:
        assert any(
            call.args[0].action == "ios_dns.default_updated"
            for call in mock_session.add.call_args_list
        )
    else:
        mock_session.execute.assert_not_awaited()


def test_malformed_global_default_is_never_saved(client, mock_session, teacher_id):
    set_auth_override(client, mock_session, make_user(teacher_id, "dev"))
    assert (
        client.put(
            "/api/dev/ios-dns-config", json={"on_demand_action": "bad"}
        ).status_code
        == 422
    )
    mock_session.execute.assert_not_awaited()


def test_default_read_and_corrupt_storage_fail_closed(client, mock_session, teacher_id):
    set_auth_override(client, mock_session, make_user(teacher_id, "dev"))
    config = IOSDNSConfig().model_dump()
    mock_session.execute = AsyncMock(
        return_value=MockScalarResult(
            SystemSetting(key="ios_dns_payload", value=config)
        )
    )
    response = client.get("/api/teacher/ios-dns-config")
    assert response.status_code == 200
    assert response.json()["data"]["config"] == config
    mock_session.execute = AsyncMock(
        return_value=MockScalarResult(
            SystemSetting(key="ios_dns_payload", value={"unknown": True})
        )
    )
    assert client.get("/api/teacher/ios-dns-config").status_code == 503
