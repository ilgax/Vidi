from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]


def _ios_rollout_route(path: str) -> str:
    text = (ROOT / path).read_text(encoding="utf-8")
    marker = "location ~ ^/api/teacher/(ios-app-remediation|ios-profile-repair)"
    start = text.index(marker)
    return text[start : text.index("\n    }", start)]


def test_ios_rollout_settings_are_routed_to_core() -> None:
    production = _ios_rollout_route("services/proxy/vidi.conf")
    day2 = _ios_rollout_route("services/proxy/vidi.dev.conf")

    for route in (production, day2):
        assert "ios-app-remediation" in route
        assert "ios-profile-repair" in route

    assert "proxy_pass http://core:8002;" in production
    assert "proxy_pass http://day2_core;" in day2
