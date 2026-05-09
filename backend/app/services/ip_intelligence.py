"""
IP intelligence via ipapi.is.

Returns ASN, IP type (residential/datacenter/vpn/tor/unknown), country, and
the raw vpn flag. Results are cached in-process for 10 minutes to avoid
hammering the free tier during repeated checkins from the same IP.
"""

import asyncio
import logging
import time
from dataclasses import dataclass

import httpx

from app.config import settings

logger = logging.getLogger(__name__)

# Simple in-process TTL cache: {ip: (IPInfo, expiry_timestamp)}
_cache: dict[str, tuple["IPInfo", float]] = {}
_CACHE_TTL = 600  # seconds
_cache_lock = asyncio.Lock()


@dataclass
class IPInfo:
    ip: str
    country: str          # ISO 3166-1 alpha-2, e.g. "TR"
    asn: str              # e.g. "AS12345"
    ip_type: str          # 'residential' | 'datacenter' | 'vpn' | 'tor' | 'unknown'
    is_vpn: bool
    is_tor: bool
    is_datacenter: bool


def _classify(data: dict) -> str:
    """Derive a single ip_type string from the ipapi.is response fields."""
    if data.get("is_tor"):
        return "tor"
    if data.get("is_vpn"):
        return "vpn"
    if data.get("is_datacenter"):
        return "datacenter"
    # ipapi.is marks residential IPs by the absence of the above flags
    # and presence of a non-empty ASN that isn't a hosting ASN
    if data.get("asn"):
        return "residential"
    return "unknown"


def _parse_response(ip: str, data: dict) -> IPInfo:
    asn_obj = data.get("asn") or {}
    # ASN might be an int or a string (e.g. 13335 or "AS13335"). 
    # Always cast to string for the database.
    asn_raw = asn_obj.get("asn", "") if isinstance(asn_obj, dict) else ""
    asn = str(asn_raw) if asn_raw else ""

    location = data.get("location") or {}
    country = location.get("country_code", "") if isinstance(location, dict) else ""

    is_vpn = bool(data.get("is_vpn"))
    is_tor = bool(data.get("is_tor"))
    is_datacenter = bool(data.get("is_datacenter"))

    return IPInfo(
        ip=ip,
        country=country,
        asn=asn,
        ip_type=_classify(data),
        is_vpn=is_vpn,
        is_tor=is_tor,
        is_datacenter=is_datacenter,
    )


async def lookup(ip: str) -> IPInfo | None:
    """
    Lookup IP intelligence for the given IP address.

    Returns None if the lookup fails (network error, rate limit, etc.) so
    callers can degrade gracefully rather than crashing checkin.
    """
    # Skip private/loopback addresses that ipapi.is won't resolve
    if ip in ("127.0.0.1", "::1") or ip.startswith("192.168.") or ip.startswith("10."):
        logger.debug("Skipping IP intelligence for private address: %s", ip)
        return None

    async with _cache_lock:
        cached = _cache.get(ip)
        if cached is not None:
            info, expiry = cached
            if time.monotonic() < expiry:
                logger.debug("IP intelligence cache hit: %s", ip)
                return info
            del _cache[ip]

    url = f"https://api.ipapi.is/?q={ip}"
    if settings.IPAPI_KEY:
        url += f"&key={settings.IPAPI_KEY}"

    try:
        async with httpx.AsyncClient(timeout=5.0) as client:
            response = await client.get(url)
            response.raise_for_status()
            data = response.json()
    except Exception as exc:
        logger.warning("IP intelligence lookup failed for %s: %s", ip, exc)
        return None

    info = _parse_response(ip, data)
    logger.info(
        "IP intelligence: ip=%s country=%s asn=%s type=%s",
        ip, info.country, info.asn, info.ip_type,
    )

    async with _cache_lock:
        _cache[ip] = (info, time.monotonic() + _CACHE_TTL)

    return info
