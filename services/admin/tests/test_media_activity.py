"""Media Activity ingest/query contracts, aggregation and migration tests."""

import uuid
from datetime import UTC, datetime, timedelta
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock

import pytest
from fastapi import Request, status
from sqlalchemy.dialects import postgresql

from app.models.media_activity import MediaActivity, MediaActivityInterval
from app.routers.teacher_media import (
    _decode_media_cursor,
    _encode_media_cursor,
)
from app.schemas.media_activity import MediaActivityRead
from app.services.media_activity import (
    app_totals,
    clip_interval,
    clips_for_activity,
    union_playing_ms,
)
from tests.conftest import make_user

NOW = datetime(2026, 9, 20, 12, 0, tzinfo=UTC)


def set_auth_override(client, mock_session, user):
    from app import main as app_module
    from app.core import permissions

    async def mock_get_current_user(request: Request):
        request.state.auth_user = user
        return user

    async def mock_require_teacher(request: Request):
        request.state.auth_user = user
        return user

    app_module.app.dependency_overrides[permissions.get_current_user] = (
        mock_get_current_user
    )
    app_module.app.dependency_overrides[permissions.require_teacher] = (
        mock_require_teacher
    )


def scalar_result(rows):
    result = MagicMock()
    result.scalars.return_value.all.return_value = rows
    return result


def row_result(rows):
    result = MagicMock()
    result.all.return_value = rows
    return result


def activity_row(
    *,
    activity_id=None,
    client_activity_id=None,
    device_id=None,
    package_name="com.spotify.music",
    app_name="Spotify",
    title="Usseewa",
    creator="Ado",
    subtitle=None,
    media_duration_ms=200_000,
    first_started_at=NOW - timedelta(hours=1),
    last_ended_at=NOW - timedelta(hours=1) + timedelta(minutes=5),
    observed_playing_ms=300_000,
):
    return SimpleNamespace(
        id=activity_id or uuid.uuid4(),
        client_activity_id=client_activity_id or uuid.uuid4(),
        device_id=device_id or uuid.uuid4(),
        package_name=package_name,
        app_name=app_name,
        title=title,
        creator=creator,
        subtitle=subtitle,
        media_duration_ms=media_duration_ms,
        first_started_at=first_started_at,
        last_ended_at=last_ended_at,
        observed_playing_ms=observed_playing_ms,
    )


# ── Aggregation ───────────────────────────────────────────────────────────


class TestMediaAggregation:
    def test_union_counts_overlapping_intervals_once(self):
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        intervals = [
            (start, start + timedelta(minutes=10)),
            (start + timedelta(minutes=5), start + timedelta(minutes=15)),
            (start + timedelta(minutes=30), start + timedelta(minutes=35)),
        ]
        assert union_playing_ms(intervals) == 20 * 60 * 1000

    def test_union_handles_touching_and_nested_intervals(self):
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        touching = [
            (start, start + timedelta(minutes=10)),
            (start + timedelta(minutes=10), start + timedelta(minutes=20)),
        ]
        nested = [
            (start, start + timedelta(minutes=30)),
            (start + timedelta(minutes=5), start + timedelta(minutes=10)),
        ]
        assert union_playing_ms(touching) == 20 * 60 * 1000
        assert union_playing_ms(nested) == 30 * 60 * 1000
        assert union_playing_ms([]) == 0

    def test_clip_interval_only_keeps_intersection(self):
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        end = start + timedelta(minutes=10)
        assert clip_interval(start, end, start + timedelta(minutes=5), end) == (
            start + timedelta(minutes=5),
            end,
        )
        assert clip_interval(start, end, end, end + timedelta(minutes=5)) is None
        assert clip_interval(start, end, start - timedelta(minutes=5), start) is None

    def test_clips_for_activity_clips_crossing_intervals(self):
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        intervals = [
            (start, start + timedelta(minutes=5)),
            (start + timedelta(hours=3), start + timedelta(hours=3, minutes=5)),
        ]
        assert (
            clips_for_activity(
                intervals,
                start - timedelta(minutes=5),
                start + timedelta(minutes=3),
            )
            == 3 * 60 * 1000
        )

    def test_app_totals_union_overall_and_per_app_independently(self):
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        rows = [
            ("com.spotify.music", "Spotify", start, start + timedelta(minutes=10)),
            (
                "com.google.android.youtube",
                "YouTube",
                start + timedelta(minutes=5),
                start + timedelta(minutes=9),
            ),
            (
                "com.spotify.music",
                "Spotify",
                start + timedelta(minutes=20),
                start + timedelta(minutes=25),
            ),
        ]
        total, apps = app_totals(rows)
        # Overall union: 20:00-20:10 and 20:20-20:25 => 15 minutes.
        assert total == 15 * 60 * 1000
        assert apps == [
            ("com.spotify.music", "Spotify", 15 * 60 * 1000),
            ("com.google.android.youtube", "YouTube", 4 * 60 * 1000),
        ]

    def test_app_totals_use_package_identity_for_one_label_per_package(self):
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        rows = [
            (
                "com.spotify.music",
                "Spotify",
                start,
                start + timedelta(minutes=5),
            ),
            (
                "com.spotify.music",
                "com.spotify.music",
                start + timedelta(minutes=10),
                start + timedelta(minutes=15),
            ),
            (
                "com.spotify.music",
                "Spotify Beta",
                start + timedelta(minutes=20),
                start + timedelta(minutes=25),
            ),
        ]

        total, apps = app_totals(rows)

        assert total == 15 * 60 * 1000
        assert apps == [("com.spotify.music", "Spotify Beta", 15 * 60 * 1000)]

    def test_app_totals_sequential_intervals_after_backward_correction_sum_actual_time(self):
        # The Android monotonic timebase keeps sequential intervals disjoint
        # across a backward wall-clock correction: contiguous, never overlap.
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        rows = [
            ("com.spotify.music", "Spotify", start, start + timedelta(minutes=10)),
            (
                "com.spotify.music",
                "Spotify",
                start + timedelta(minutes=10),
                start + timedelta(minutes=20),
            ),
        ]

        total, apps = app_totals(rows)

        assert total == 20 * 60 * 1000
        assert apps == [("com.spotify.music", "Spotify", 20 * 60 * 1000)]

    def test_app_totals_concurrent_intervals_across_correction_count_overlap_once(self):
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        rows = [
            ("com.spotify.music", "Spotify", start, start + timedelta(minutes=12)),
            (
                "com.google.android.youtube",
                "YouTube",
                start + timedelta(minutes=1),
                start + timedelta(minutes=11),
            ),
        ]

        total, apps = app_totals(rows)

        assert total == 12 * 60 * 1000
        assert apps == [
            ("com.spotify.music", "Spotify", 12 * 60 * 1000),
            ("com.google.android.youtube", "YouTube", 10 * 60 * 1000),
        ]

    def test_app_totals_accepts_long_continuous_sessions(self):
        start = datetime(2026, 9, 19, 12, 0, tzinfo=UTC)
        rows = [
            (
                "com.spotify.music",
                "Spotify",
                start,
                start + timedelta(hours=25),
            ),
        ]

        total, apps = app_totals(rows)

        assert total == 25 * 60 * 60 * 1000
        assert apps == [("com.spotify.music", "Spotify", 25 * 60 * 60 * 1000)]

    def test_app_totals_clip_before_union(self):
        range_start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        range_end = datetime(2026, 9, 20, 21, 0, tzinfo=UTC)
        rows = []
        for started_at, ended_at in [
            (range_start - timedelta(minutes=10), range_start + timedelta(minutes=10)),
            (range_end - timedelta(minutes=10), range_end + timedelta(minutes=20)),
            (range_start - timedelta(hours=1), range_end + timedelta(hours=1)),
        ]:
            clipped = clip_interval(started_at, ended_at, range_start, range_end)
            assert clipped is not None
            rows.append(("com.example.app", "App", clipped[0], clipped[1]))

        total, apps = app_totals(rows)

        # All three clipped intervals cover the whole selected hour exactly once.
        assert total == 60 * 60 * 1000
        assert apps == [("com.example.app", "App", 60 * 60 * 1000)]


# ── Query endpoint ────────────────────────────────────────────────────────


class TestMediaActivityEndpoint:
    def test_unauthenticated_request_is_rejected(self, client):
        response = client.get("/api/teacher/media-activities")
        assert response.status_code == status.HTTP_401_UNAUTHORIZED

    def test_empty_page_returns_summary(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(
            side_effect=[scalar_result([]), row_result([])]
        )

        response = client.get("/api/teacher/media-activities")

        assert response.status_code == status.HTTP_200_OK
        assert response.json()["data"] == {
            "items": [],
            "next_cursor": None,
            "summary": {"total_playing_ms": 0, "apps": []},
        }

    @pytest.mark.parametrize("role", ["teacher", "dev"])
    def test_titles_and_artwork_are_dev_only(
        self, client, mock_session, teacher_id, role
    ):
        set_auth_override(client, mock_session, make_user(teacher_id, role))
        row = activity_row(subtitle="Kyougen")
        row.artwork_sha256 = "c" * 64
        row.app_icon_sha256 = "d" * 64
        row.category = "music"
        row.category_confidence = None
        mock_session.execute = AsyncMock(
            side_effect=[scalar_result([row]), row_result([]), row_result([])]
        )

        item = client.get("/api/teacher/media-activities").json()["data"]["items"][0]

        assert item["category"] == "music"
        assert item["app_icon_sha256"] == "d" * 64
        visible = role == "dev"
        assert (item["title"] == "Usseewa") is visible
        assert (item["creator"] == "Ado") is visible
        assert (item["subtitle"] == "Kyougen") is visible
        assert (item["artwork_sha256"] == "c" * 64) is visible

    def test_query_keeps_teacher_ownership_filter(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(
            side_effect=[scalar_result([]), row_result([])]
        )

        response = client.get("/api/teacher/media-activities")

        assert response.status_code == status.HTTP_200_OK
        sql = str(
            mock_session.execute.await_args_list[0]
            .args[0]
            .compile(dialect=postgresql.dialect())
        )
        assert "users.created_by" in sql
        summary_sql = str(
            mock_session.execute.await_args_list[1]
            .args[0]
            .compile(dialect=postgresql.dialect())
        )
        assert "users.created_by" in summary_sql

    def test_device_and_student_filters_and_range_remain_in_query(
        self, client, mock_session, teacher_id, student_id, device_id
    ):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(
            side_effect=[scalar_result([]), row_result([])]
        )

        response = client.get(
            "/api/teacher/media-activities",
            params={
                "device_id": str(device_id),
                "student_id": str(student_id),
                "since": "2026-09-01T00:00:00Z",
                "until": "2026-09-20T00:00:00Z",
            },
        )

        assert response.status_code == status.HTTP_200_OK
        sql = str(
            mock_session.execute.await_args_list[0]
            .args[0]
            .compile(dialect=postgresql.dialect())
        )
        assert "media_activities.device_id" in sql
        assert "users.id" in sql
        assert "media_activity_intervals.ended_at >" in sql
        assert "media_activity_intervals.started_at <" in sql

    def test_overlapping_interval_and_ordering_filters_present(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(
            side_effect=[scalar_result([]), row_result([])]
        )

        client.get("/api/teacher/media-activities")

        sql = str(
            mock_session.execute.await_args_list[0]
            .args[0]
            .compile(dialect=postgresql.dialect())
        )
        assert "EXISTS" in sql
        assert "media_activities.last_ended_at DESC" in sql
        assert "media_activities.id DESC" in sql

    def test_timeline_playing_ms_is_clipped_to_selected_range(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        activity = activity_row(
            first_started_at=start,
            last_ended_at=start + timedelta(hours=3, minutes=5),
            observed_playing_ms=10 * 60 * 1000,
        )
        intervals = [
            (activity.id, start, start + timedelta(minutes=5)),
            (activity.id, start + timedelta(hours=3), start + timedelta(hours=3, minutes=5)),
        ]
        mock_session.execute = AsyncMock(
            side_effect=[
                scalar_result([activity]),
                row_result(intervals),
                row_result([]),
            ]
        )

        response = client.get(
            "/api/teacher/media-activities",
            params={
                "since": start.isoformat(),
                "until": (start + timedelta(minutes=3)).isoformat(),
            },
        )

        assert response.status_code == status.HTTP_200_OK
        item = response.json()["data"]["items"][0]
        # Only the first 3 minutes of the 20:00-20:05 interval are in range.
        assert item["playing_ms"] == 3 * 60 * 1000
        assert item["observed_playing_ms"] == 10 * 60 * 1000
        assert item["title"] == "Usseewa"
        assert item["creator"] == "Ado"

    def test_summary_uses_union_and_per_app_breakdown(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)
        start = datetime(2026, 9, 20, 20, 0, tzinfo=UTC)
        summary_rows = [
            ("com.spotify.music", "Spotify", start, start + timedelta(minutes=10)),
            (
                "com.google.android.youtube",
                "YouTube",
                start + timedelta(minutes=5),
                start + timedelta(minutes=9),
            ),
        ]
        mock_session.execute = AsyncMock(
            side_effect=[scalar_result([]), row_result([(p, n, uuid.uuid4(), None, s, e) for p, n, s, e in summary_rows])]
        )

        response = client.get(
            "/api/teacher/media-activities",
            params={
                "since": (start - timedelta(hours=1)).isoformat(),
                "until": (start + timedelta(hours=1)).isoformat(),
            },
        )

        summary = response.json()["data"]["summary"]
        assert summary["total_playing_ms"] == 10 * 60 * 1000
        assert summary["apps"] == [dict(item, icon_device_id=None, app_icon_sha256=None) for item in [
            {"package_name": "com.spotify.music", "app_name": "Spotify", "playing_ms": 600_000},
            {
                "package_name": "com.google.android.youtube",
                "app_name": "YouTube",
                "playing_ms": 240_000,
            },
        ]]

    def test_summary_clips_intervals_crossing_range_boundaries(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)
        range_start = datetime(2026, 9, 20, 0, 0, tzinfo=UTC)
        range_end = datetime(2026, 9, 20, 1, 0, tzinfo=UTC)
        summary_rows = [
            # Crosses the start boundary: only 00:00-00:10 counts.
            (
                "com.spotify.music",
                "Spotify",
                range_start - timedelta(minutes=10),
                range_start + timedelta(minutes=10),
            ),
            # Crosses the end boundary: only 00:50-01:00 counts.
            (
                "com.google.android.youtube",
                "YouTube",
                range_end - timedelta(minutes=10),
                range_end + timedelta(minutes=20),
            ),
            # Crosses both boundaries: the whole hour counts once.
            (
                "com.example.app",
                "App",
                range_start - timedelta(hours=1),
                range_end + timedelta(hours=1),
            ),
            # Simultaneous Spotify session overlapping the first clip.
            (
                "com.spotify.music",
                "Spotify",
                range_start - timedelta(minutes=5),
                range_start + timedelta(minutes=5),
            ),
            # Simultaneous YouTube session inside the range.
            (
                "com.google.android.youtube",
                "YouTube",
                range_start,
                range_start + timedelta(minutes=5),
            ),
        ]
        mock_session.execute = AsyncMock(
            side_effect=[scalar_result([]), row_result([(p, n, uuid.uuid4(), None, s, e) for p, n, s, e in summary_rows])]
        )

        response = client.get(
            "/api/teacher/media-activities",
            params={
                "since": range_start.isoformat(),
                "until": range_end.isoformat(),
            },
        )

        assert response.status_code == status.HTTP_200_OK
        summary = response.json()["data"]["summary"]
        # The both-boundary row clips to the whole hour; the union never
        # double-counts the overlapping Spotify/YouTube sessions.
        assert summary["total_playing_ms"] == 60 * 60 * 1000
        assert summary["apps"] == [dict(item, icon_device_id=None, app_icon_sha256=None) for item in [
            {"package_name": "com.example.app", "app_name": "App", "playing_ms": 60 * 60 * 1000},
            {
                "package_name": "com.google.android.youtube",
                "app_name": "YouTube",
                "playing_ms": 15 * 60 * 1000,
            },
            {
                "package_name": "com.spotify.music",
                "app_name": "Spotify",
                "playing_ms": 10 * 60 * 1000,
            },
        ]]

    def test_pagination_cursor_round_trip(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)
        first = activity_row(last_ended_at=NOW)
        mock_session.execute = AsyncMock(
            side_effect=[
                scalar_result([first]),
                row_result([]),
                row_result([]),
                scalar_result([]),
                row_result([]),
            ]
        )

        first_response = client.get(
            "/api/teacher/media-activities", params={"limit": 1}
        )
        cursor = first_response.json()["data"]["next_cursor"]
        assert isinstance(cursor, str)
        assert _decode_media_cursor(cursor) == (
            first.last_ended_at.astimezone(UTC),
            first.id,
        )

        second_response = client.get(
            "/api/teacher/media-activities", params={"limit": 1, "before": cursor}
        )
        assert second_response.status_code == status.HTTP_200_OK
        assert second_response.json()["data"]["next_cursor"] is None

        cursor_sql = str(
            mock_session.execute.await_args_list[3]
            .args[0]
            .compile(dialect=postgresql.dialect())
        )
        assert "media_activities.last_ended_at <" in cursor_sql
        assert "media_activities.id <" in cursor_sql

    def test_invalid_cursor_is_bad_request(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)

        response = client.get(
            "/api/teacher/media-activities", params={"before": "not-a-cursor"}
        )

        assert response.status_code == status.HTTP_400_BAD_REQUEST
        assert response.json()["detail"] == "Invalid media activity cursor"
        mock_session.execute.assert_not_awaited()

    def test_invalid_range_is_bad_request(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)

        response = client.get(
            "/api/teacher/media-activities",
            params={
                "since": "2026-09-20T00:00:00Z",
                "until": "2026-09-19T00:00:00Z",
            },
        )

        assert response.status_code == status.HTTP_400_BAD_REQUEST
        mock_session.execute.assert_not_awaited()

    def test_teacher_cannot_target_an_unowned_device(
        self, client, mock_session, teacher_id, device_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        response = client.get(
            "/api/teacher/media-activities", params={"device_id": str(device_id)}
        )

        assert response.status_code == status.HTTP_404_NOT_FOUND

    def test_response_contains_hashes_but_no_album_or_source_artwork(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, teacher)
        activity = activity_row()
        mock_session.execute = AsyncMock(
            side_effect=[
                scalar_result([activity]),
                row_result([]),
                row_result([]),
            ]
        )

        response = client.get("/api/teacher/media-activities")

        item = response.json()["data"]["items"][0]
        assert set(item.keys()) == set(MediaActivityRead.model_fields.keys())
        assert "album" not in response.text.lower()
        assert item["artwork_sha256"] is None
        assert item["app_icon_sha256"] is None
        assert "uri" not in item
        assert "artwork_bytes" not in item


# ── Persistence contract ──────────────────────────────────────────────────


class TestMediaActivityPersistence:
    def test_models_and_migration_define_bounded_interval_storage(self):
        activity_columns = set(MediaActivity.__table__.columns.keys())
        interval_columns = set(MediaActivityInterval.__table__.columns.keys())
        assert {
            "client_activity_id",
            "device_id",
            "package_name",
            "app_name",
            "title",
            "creator",
            "subtitle",
            "media_duration_ms",
            "first_started_at",
            "last_ended_at",
            "observed_playing_ms",
        } <= activity_columns
        assert {
            "client_interval_id",
            "media_activity_id",
            "started_at",
            "ended_at",
            "played_ms",
            "end_reason",
        } <= interval_columns
        assert not {"album", "artwork", "artwork_uri"} & (activity_columns | interval_columns)

        migration = (
            Path(__file__).resolve().parents[1]
            / "alembic"
            / "versions"
            / "b3c4d5e6f7a8_android_media_activity.py"
        ).read_text(encoding="utf-8")
        assert 'down_revision: str | None = "a2b3c4d5e6f7"' in migration
        assert "media_activities" in migration
        assert "media_activity_intervals" in migration
        assert "uq_media_activities_client_activity" in migration
        assert "uq_media_activity_intervals_client" in migration
        # The original migration contains no artwork backfill, album names, or foreground state.
        assert "album" not in migration.lower()
        assert "artwork" not in migration.lower()
        assert "foreground" not in migration.lower()

    def test_cursor_rejects_oversized_payload(self):
        import pytest
        from fastapi import HTTPException

        with pytest.raises(HTTPException):
            _decode_media_cursor("x" * 600)

    def test_cursor_encoding_is_stable(self):
        activity = activity_row(last_ended_at=NOW)
        cursor = _encode_media_cursor(activity)
        assert _decode_media_cursor(cursor) == (
            activity.last_ended_at.astimezone(UTC),
            activity.id,
        )