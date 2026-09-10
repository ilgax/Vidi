"""Use production favicon discovery for the local UI sandbox, without its API/DB."""

import base64
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "services" / "admin"))
from app.services.domain_icons import discover_icon, normalize_domain  # noqa: E402

try:
    icon = discover_icon(normalize_domain(sys.argv[1]))
except (ValueError, UnicodeError):
    icon = None
print(json.dumps({"data": base64.b64encode(icon[0]).decode("ascii"), "type": icon[1]} if icon else None))
