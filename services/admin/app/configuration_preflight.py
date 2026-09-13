"""Load the real settings model without migrations, pools, HTTP or workers."""

import sys


def main() -> int:
    try:
        from app.config import settings

        # Importing config validates required credentials and the country/timezone
        # dependency. Never print a Pydantic exception: it may contain secrets.
        if not settings.RP_NAME.strip() or len(settings.RP_NAME) > 80:
            raise ValueError()
    except Exception:  # noqa: BLE001 -- secret-bearing validation boundary.
        print("Admin configuration preflight failed", file=sys.stderr)
        return 1
    print("vidi-configuration-preflight-v1")
    return 0


if __name__ == "__main__":
    sys.exit(main())
