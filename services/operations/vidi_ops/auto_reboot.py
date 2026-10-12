"""Provider-side reboot of a frozen production VPS (RackNerd client API).

A guest that hangs cannot reboot itself, and the provider panel keeps
reporting it online, so this management host asks the provider to reboot it.
Every guard errs toward not rebooting: the executor heartbeat AND every public
probe must have failed for TRIP seconds, this host must itself reach the
internet, the provider must report the VM as online (a VM someone shut down is
left alone), and reboots are spaced and capped per day.
"""

import json

import httpx

from .contracts import digest

API_URL = "https://ctrl.racknerd.com/api/client/command.php"
# Independent of the production host; proves our own uplink works before we
# blame the VPS for failing probes.
CONTROL_URL = "https://www.cloudflare.com/cdn-cgi/trace"
STATE_KEY = "system:auto-reboot"
TRIP = 10 * 60
COOLDOWN = 20 * 60
DAILY_LIMIT = 3
ATTENTION_AFTER_REBOOT = 3600


def validate_credentials(value):
    if (
        not isinstance(value, str)
        or not 8 <= len(value) <= 200
        or not value.isprintable()
    ):
        raise ValueError("Invalid provider API credential")
    return value


def configuration(vault):
    try:
        config = json.loads(vault.get("racknerd_api") or "null")
    except ValueError:
        return None
    if not isinstance(config, dict) or not config.get("key") or not config.get("hash"):
        return None
    return config


def public_view(vault):
    config = configuration(vault)
    return {
        "configured": config is not None,
        "enabled": bool(config and config.get("enabled")),
    }


class AutoReboot:
    def __init__(self, store, vault, client):
        self.store, self.vault, self.client = store, vault, client

    def call(self, config, action):
        response = self.client.post(
            API_URL,
            data={
                "key": config["key"],
                "hash": config["hash"],
                "action": action,
                "rdtype": "json",
            },
        )
        body = response.json() if response.status_code == 200 else {}
        # Provider errors arrive as HTTP 200 with status=error; never keep the
        # message, which can echo request details.
        return (
            body if isinstance(body, dict) and body.get("status") == "success" else None
        )

    def control_reachable(self):
        try:
            return self.client.get(CONTROL_URL).status_code == 200
        except (OSError, httpx.HTTPError):
            return False

    def outage_since(self, hosts, probes):
        production = [h for h in hosts if h["active"] and h["role"] == "production"]
        failing = [p for p in probes if p["status"] == "attention"]
        if len(production) != 1 or not probes or len(failing) != len(probes):
            return None
        host = production[0]
        # A host never seen has no confirmed working state to restore.
        if host["online"] or host["last_seen"] is None:
            return None
        return max([host["last_seen"]] + [p["changed"] for p in failing])

    def run(self, record, hosts, probes, previous):
        """Record this cycle's state; returns False when disabled, else the last result."""
        config = configuration(self.vault)
        if not config or not config.get("enabled"):
            return False
        now = self.store.clock()
        reboots = [t for t in previous.get("reboots", []) if 0 <= now - t <= 86400]
        result = previous.get("last_result")
        since = self.outage_since(hosts, probes)
        if (
            since is not None
            and now - since >= TRIP
            and (not reboots or now - reboots[-1] >= COOLDOWN)
        ):
            if len(reboots) >= DAILY_LIMIT:
                result = "daily_limit_reached"
            elif not self.control_reachable():
                result = "management_uplink_unavailable"
            else:
                try:
                    status = self.call(config, "status")
                    state = status and (status.get("vmstat") or status.get("statusmsg"))
                    if state != "online":
                        result = "vm_not_online" if status else "provider_api_failed"
                    elif self.call(config, "reboot"):
                        reboots.append(now)
                        result = "rebooted"
                    else:
                        result = "provider_api_failed"
                except (OSError, ValueError, httpx.HTTPError):
                    result = "provider_api_failed"
        issues = []
        if reboots and now - reboots[-1] < ATTENTION_AFTER_REBOOT:
            issues.append("auto_reboot_triggered")
        if since is not None and result in (
            "daily_limit_reached",
            "management_uplink_unavailable",
            "vm_not_online",
            "provider_api_failed",
        ):
            issues.append("auto_reboot_blocked:" + result)
        record(
            STATE_KEY,
            "attention" if issues else "healthy",
            {
                "name": "Automatic reboot",
                "issues": issues,
                "reboots": reboots,
                "last_result": result,
                "configuration": digest({"enabled": True}),
            },
        )
        return result
