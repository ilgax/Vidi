"""Core is the sole browser-WebSocket owner; Admin has no duplicate endpoint."""
from pathlib import Path


def test_admin_does_not_register_browser_websocket():
    from starlette.routing import WebSocketRoute

    from app.main import app

    assert not any(isinstance(route, WebSocketRoute) and route.path == '/api/ws' for route in app.routes)


def test_retired_manager_has_no_internal_publishers():
    app = Path(__file__).resolve().parents[1] / 'app'
    for source in app.rglob('*.py'):
        text = source.read_text(encoding='utf-8')
        assert 'core.ws_manager' not in text
        assert 'routers.ws' not in text
