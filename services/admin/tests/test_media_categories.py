"""Media category classifier: package rules, Gemini request/response, visibility."""

import json
from types import SimpleNamespace
from unittest.mock import AsyncMock

import httpx
import pytest

from app.services import media_categories as mc
from tests.conftest import make_user
from tests.test_media_activity import set_auth_override

ITEM = mc.MediaItem(
    app_name="YouTube",
    package_name="com.google.android.youtube",
    title="Minecraft hardcore day 100",
    creator="SomeGamer",
    subtitle=None,
    artwork_sha256="b" * 64,
)


def gemini_reply(payload, finish="STOP", status=200):
    body = {
        "candidates": [
            {
                "content": {"parts": [{"text": json.dumps(payload)}]},
                "finishReason": finish,
            }
        ]
    }
    return httpx.Response(status, json=body)


def client_returning(response):
    captured = {}

    def handler(request):
        captured["request"] = request
        return response

    return httpx.AsyncClient(transport=httpx.MockTransport(handler)), captured


@pytest.mark.asyncio
async def test_classify_sends_metadata_thumbnail_and_schema():
    client, captured = client_returning(
        gemini_reply({"category": "gaming", "confidence": 94})
    )
    thumbnail = mc.Thumbnail(b"\xff\xd8jpeg", "image/jpeg")
    result = await mc.classify(client, "key", "gemini-test", ITEM, thumbnail)

    assert result == ("gaming", 94)
    request = captured["request"]
    assert request.url.path.endswith("/models/gemini-test:generateContent")
    assert request.headers["x-goog-api-key"] == "key"
    body = json.loads(request.content)
    parts = body["contents"][0]["parts"]
    assert parts[0]["inline_data"]["mime_type"] == "image/jpeg"
    assert "Minecraft hardcore day 100" in parts[1]["text"]
    assert "untrusted" in body["system_instruction"]["parts"][0]["text"]
    schema = body["generation_config"]["response_schema"]
    assert schema["properties"]["category"]["enum"] == list(mc.MEDIA_CATEGORIES)


@pytest.mark.asyncio
async def test_classify_without_thumbnail_is_text_only():
    client, captured = client_returning(
        gemini_reply({"category": "education", "confidence": 70})
    )
    await mc.classify(client, "key", "m", ITEM, None)
    parts = json.loads(captured["request"].content)["contents"][0]["parts"]
    assert len(parts) == 1 and "text" in parts[0]


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("status", "retryable"), [(429, True), (503, True), (400, False), (403, False)]
)
async def test_http_errors_say_whether_to_retry(status, retryable):
    client, _ = client_returning(httpx.Response(status, json={}))
    with pytest.raises(mc.ClassifierError) as raised:
        await mc.classify(client, "key", "m", ITEM, None)
    assert raised.value.retryable is retryable
    assert isinstance(raised.value, mc.RateLimited) is (status == 429)


@pytest.mark.asyncio
async def test_pacer_spaces_requests(monkeypatch):
    sleeps = []

    async def fake_sleep(delay):
        sleeps.append(delay)

    monkeypatch.setattr(mc.asyncio, "sleep", fake_sleep)
    pacer = mc.Pacer(10)
    await pacer.wait()
    await pacer.wait()
    assert sleeps and 5.9 < sleeps[0] <= 6.0


@pytest.mark.asyncio
async def test_blocked_or_malformed_responses_give_no_category():
    client, _ = client_returning(
        gemini_reply({"category": "gaming", "confidence": 1}, finish="SAFETY")
    )
    assert await mc.classify(client, "key", "m", ITEM, None) is None
    client, _ = client_returning(httpx.Response(200, json={"candidates": []}))
    assert await mc.classify(client, "key", "m", ITEM, None) is None


def test_parse_result_validates_and_clamps():
    assert mc.parse_result('{"category": "news", "confidence": 140}') == ("news", 100)
    assert mc.parse_result('{"category": "news", "confidence": -3}') == ("news", 0)
    assert mc.parse_result('{"category": "cooking", "confidence": 50}') is None
    assert mc.parse_result('{"category": "news", "confidence": "high"}') is None
    assert mc.parse_result("not json") is None


def test_cache_key_depends_on_input_but_never_stores_it():
    key = mc.input_key(ITEM, "m", True)
    assert len(key) == 64 and ITEM.title not in key
    assert key != mc.input_key(ITEM, "m", False)
    assert key != mc.input_key(ITEM, "other-model", True)


def test_only_youtube_goes_to_the_model_and_music_apps_are_music():
    assert "com.google.android.youtube" in mc.AI_PACKAGES
    assert "com.spotify.music" not in mc.AI_PACKAGES
    assert {"com.spotify.music", "com.google.android.apps.youtube.music"} <= (
        mc.MUSIC_PACKAGES
    )
    assert not mc.AI_PACKAGES & mc.MUSIC_PACKAGES


def test_teacher_cannot_load_artwork(client, mock_session, teacher_id, device_id):
    from tests.test_media_assets import HASH, one

    set_auth_override(client, mock_session, make_user(teacher_id, "teacher"))
    mock_session.execute = AsyncMock(
        side_effect=[
            one(SimpleNamespace(id=device_id, student_id=device_id)),
            one(SimpleNamespace(id=device_id, created_by=teacher_id)),
        ]
    )
    mock_session.scalar = AsyncMock(return_value=False)
    mock_session.get = AsyncMock()
    response = client.get(f"/api/teacher/media-assets/{device_id}/{HASH}")
    assert response.status_code == 404
    mock_session.get.assert_not_awaited()
