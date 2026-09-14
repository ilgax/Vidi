import plistlib
from urllib.parse import urlsplit

from fastapi import HTTPException
from pydantic import ValidationError
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.models.system_setting import SystemSetting
from app.schemas.ios_dns import IOSDNSConfig, IOSDNSSnapshot

IOS_DNS_KEY = "ios_dns_payload"


def managed_server_url() -> str:
    base = settings.MDM_SERVER_URL.rstrip("/")
    parsed = urlsplit(base)
    if (
        parsed.scheme != "https"
        or not parsed.hostname
        or parsed.username
        or parsed.password
        or parsed.query
        or parsed.fragment
    ):
        raise HTTPException(503, "Managed DNS infrastructure URL is invalid")
    return base + "/dns-query"


async def current_ios_dns(session: AsyncSession) -> IOSDNSConfig:
    result = await session.execute(
        select(SystemSetting).where(SystemSetting.key == IOS_DNS_KEY)
    )
    setting = result.scalar_one_or_none()
    if setting is None:
        raise HTTPException(
            503, "iOS DNS configuration is unavailable; run database migrations"
        )
    try:
        return IOSDNSConfig.model_validate(setting.value)
    except ValidationError as exc:
        raise HTTPException(503, "Stored iOS DNS configuration is invalid") from exc


def snapshot_ios_dns(config: IOSDNSConfig) -> IOSDNSSnapshot:
    return IOSDNSSnapshot(
        **config.model_dump(),
        server_url=managed_server_url() if config.include_server_url else None,
    )


def dns_preview(config: IOSDNSConfig) -> str:
    snapshot = snapshot_ios_dns(config)
    dns: dict = {"DNSProtocol": snapshot.dns_protocol}
    if snapshot.include_server_url:
        dns["ServerURL"] = snapshot.server_url
    if snapshot.include_identity:
        dns["PayloadCertificateUUID"] = "GENERATED-VIDI-IDENTITY-UUID"
    for key, value in (
        ("ServerAddresses", snapshot.server_addresses),
        ("SupplementalMatchDomains", snapshot.supplemental_match_domains),
        ("AllowFailover", snapshot.allow_failover),
    ):
        if value is not None:
            dns[key] = value
    payload: dict = {"PayloadType": "com.apple.dnsSettings.managed", "DNSSettings": dns}
    if snapshot.on_demand_action is not None:
        payload["OnDemandRules"] = [{"Action": snapshot.on_demand_action}]
    # Scope belongs to the containing configuration profile, not DNSSettings.
    return (
        plistlib.dumps(payload, sort_keys=False)
        .decode()
        .split('<plist version="1.0">\n', 1)[1]
        .rsplit("</plist>", 1)[0]
        .strip()
    )


def configuration_response(config: IOSDNSConfig) -> dict:
    return {
        "config": config.model_dump(),
        "safe_default": IOSDNSConfig().model_dump(),
        "managed_server_url": managed_server_url(),
        "preview": dns_preview(config),
    }
