from slowapi import Limiter
from starlette.requests import Request


def _get_client_ip(request: Request) -> str:
    """Return the client IP for rate-limit keying.

    Behind nginx the direct peer is the proxy itself, so all clients would
    share one rate-limit bucket if we used request.client.host. Honor
    X-Forwarded-For (set by nginx) and fall back to the direct peer.
    """
    forwarded = request.headers.get("x-forwarded-for")
    if forwarded:
        # X-Forwarded-For: client, proxy1, proxy2 — the first entry is the client.
        return forwarded.split(",")[0].strip()
    return request.client.host if request.client else "unknown"


limiter = Limiter(key_func=_get_client_ip)
