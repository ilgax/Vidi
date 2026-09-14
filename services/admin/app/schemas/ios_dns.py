"""Allowlisted DNS options. None means the corresponding plist key is absent."""

import ipaddress
import re
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field, StrictBool, field_validator


class IOSDNSConfig(BaseModel):
    model_config = ConfigDict(extra="forbid")

    payload_scope: Literal["System"] = "System"
    dns_protocol: Literal["HTTPS"] = "HTTPS"
    include_server_url: StrictBool = True
    server_addresses: list[str] | None = Field(
        default_factory=lambda: ["23.94.105.198"], max_length=32
    )
    include_identity: StrictBool = True
    on_demand_action: Literal["Connect"] | None = "Connect"
    supplemental_match_domains: list[str] | None = Field(default=None, max_length=64)
    allow_failover: StrictBool | None = None

    @field_validator("server_addresses")
    @classmethod
    def addresses(cls, values: list[str] | None) -> list[str] | None:
        if values is None:
            return None
        if not values:
            raise ValueError("Include at least one IP address or omit ServerAddresses")
        result = []
        for value in values:
            if "%" in value:
                raise ValueError("Scoped IP addresses are unsupported")
            result.append(str(ipaddress.ip_address(value.strip())))
        return list(dict.fromkeys(result))

    @field_validator("supplemental_match_domains")
    @classmethod
    def domains(cls, values: list[str] | None) -> list[str] | None:
        if values is None:
            return None
        if not values:
            raise ValueError(
                "Include at least one domain or omit SupplementalMatchDomains"
            )
        result = []
        for value in values:
            domain = value.strip().lower().removesuffix(".")
            prefix = "*." if domain.startswith("*.") else ""
            host = domain.removeprefix(prefix) if prefix else domain
            if len(host) > 253 or not all(
                re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", label)
                for label in host.split(".")
            ):
                raise ValueError(
                    "Use valid ASCII DNS names (or punycode), with an optional *. prefix"
                )
            result.append(prefix + host)
        return list(dict.fromkeys(result))


class IOSDNSSnapshot(IOSDNSConfig):
    # Filled only by the server; input APIs accept IOSDNSConfig, never this type.
    server_url: str | None
