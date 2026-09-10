from datetime import UTC, datetime, timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock
from zoneinfo import ZoneInfo

import pytest
from sqlalchemy.dialects import postgresql

from app.routers.teacher_dns import (
    KNOWN_BLOCK_CATEGORIES,
    _build_chart_range,
    _chart_bucket_starts,
    _zero_filled_activity,
)
from tests.conftest import make_user
from tests.test_teacher import set_auth_override


def _scalar_result(value):
    result = MagicMock()
    result.scalar_one_or_none.return_value = value
    return result


def _one_result(value):
    result = MagicMock()
    result.one.return_value = value
    return result


def _rows_result(values):
    result = MagicMock()
    result.all.return_value = values
    return result


def _compiled_sql(statement):
    return str(
        statement.compile(
            dialect=postgresql.dialect(),
            compile_kwargs={"literal_binds": True},
        )
    )


class TestDNSAnalytics:
    def test_stats_without_window_keeps_legacy_values(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(
            side_effect=[
                _one_result(SimpleNamespace(total=5, blocked=2)),
                _rows_result(
                    [
                        SimpleNamespace(
                            domain="example.com", query_count=3, blocked_count=1
                        )
                    ]
                ),
            ]
        )

        response = client.get("/api/teacher/dns-stats")

        assert response.status_code == 200
        data = response.json()["data"]
        assert data["total"] == 5
        assert data["blocked"] == 2
        assert data["top_domains"] == [
            {"domain": "example.com", "count": 3, "blocked_count": 1}
        ]
        assert data["chart"] is None
        assert mock_session.execute.await_count == 2

    def test_chart_ranges_use_school_local_calendar_boundaries(self):
        timezone = ZoneInfo("Europe/Istanbul")
        now = datetime(2026, 8, 1, 2, 15, tzinfo=timezone)

        today = _build_chart_range("today", "Europe/Istanbul", now=now)
        seven_days = _build_chart_range("7d", "Europe/Istanbul", now=now)
        thirty_days = _build_chart_range("30d", "Europe/Istanbul", now=now)

        assert today.range_start == datetime(2026, 8, 1, 0, 0, tzinfo=timezone)
        assert today.range_end == datetime(2026, 8, 2, 0, 0, tzinfo=timezone)
        assert today.generated_at == now
        assert today.granularity == "hour"
        assert [bucket.hour for bucket in _chart_bucket_starts(today)] == list(
            range(24)
        )

        assert seven_days.range_start == datetime(2026, 7, 26, 0, 0, tzinfo=timezone)
        assert seven_days.range_end == datetime(2026, 8, 2, 0, 0, tzinfo=timezone)
        assert seven_days.generated_at == now
        assert seven_days.granularity == "day"
        assert _chart_bucket_starts(seven_days) == [
            datetime(2026, 7, 26, 0, 0, tzinfo=timezone) + timedelta(days=day)
            for day in range(7)
        ]
        assert thirty_days.range_start == datetime(2026, 7, 3, tzinfo=timezone)
        assert thirty_days.range_end == seven_days.range_end
        assert thirty_days.granularity == "day"
        assert _chart_bucket_starts(thirty_days) == [
            datetime(2026, 7, 3, tzinfo=timezone) + timedelta(days=day)
            for day in range(30)
        ]

    def test_thirty_day_buckets_cross_dst_without_missing_calendar_days(self):
        chart_range = _build_chart_range(
            "30d", "Europe/Berlin", now=datetime(2026, 4, 2, 12, tzinfo=UTC)
        )
        buckets = _chart_bucket_starts(chart_range)
        assert len(buckets) == 30
        assert len({bucket.date() for bucket in buckets}) == 30
        assert all(bucket.hour == 0 for bucket in buckets)
        assert buckets[0].utcoffset() == timedelta(hours=1)
        assert buckets[-1].utcoffset() == timedelta(hours=2)

    def test_activity_zero_fills_school_local_hour_buckets(self):
        timezone = ZoneInfo("Europe/Istanbul")
        chart_range = _build_chart_range(
            "today", "Europe/Istanbul", now=datetime(2026, 8, 1, 2, 15, tzinfo=timezone)
        )
        activity = _zero_filled_activity(
            chart_range,
            [
                SimpleNamespace(
                    bucket_start=datetime(2026, 7, 31, 22, 0, tzinfo=UTC),
                    total=4,
                    blocked=1,
                )
            ],
        )

        assert [(bucket.start.hour, bucket.total) for bucket in activity] == [
            (hour, 4 if hour == 1 else 0) for hour in range(24)
        ]
        assert activity[1].allowed == 3
        assert all(bucket.start.tzinfo is not None for bucket in activity)

    def test_activity_zero_fills_school_local_day_buckets(self):
        timezone = ZoneInfo("Europe/Istanbul")
        chart_range = _build_chart_range(
            "7d", "Europe/Istanbul", now=datetime(2026, 8, 1, 2, 15, tzinfo=timezone)
        )
        activity = _zero_filled_activity(
            chart_range,
            [
                SimpleNamespace(
                    bucket_start=datetime(2026, 7, 28, 0, 0, tzinfo=timezone),
                    total=4,
                    blocked=1,
                )
            ],
        )

        assert [bucket.start.date() for bucket in activity] == [
            datetime(2026, 7, 26, tzinfo=timezone).date() + timedelta(days=day)
            for day in range(7)
        ]
        assert [bucket.total for bucket in activity] == [0, 0, 4, 0, 0, 0, 0]
        assert activity[2].allowed == 3

    def test_activity_query_groups_in_school_local_timezone(
        self, client, mock_session, teacher_id, monkeypatch
    ):
        timezone = ZoneInfo("Europe/Istanbul")
        fixed_now = datetime(2026, 8, 1, 2, 15, tzinfo=timezone)
        monkeypatch.setattr(
            "app.routers.teacher_dns._build_chart_range",
            lambda window, timezone_name: _build_chart_range(
                window, timezone_name, now=fixed_now
            ),
        )
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(
            side_effect=[
                _scalar_result(42),
                _one_result(SimpleNamespace(total=1, blocked=0)),
                _rows_result([]),
                _rows_result(
                    [
                        SimpleNamespace(
                            bucket_start=datetime(
                                2026,
                                8,
                                1,
                                1,
                                0,
                                tzinfo=timezone,
                            ),
                            total=1,
                            blocked=0,
                        )
                    ]
                ),
                _rows_result([]),
            ]
        )

        response = client.get("/api/teacher/dns-stats", params={"window": "today"})

        assert response.status_code == 200
        activity = response.json()["data"]["chart"]["activity"]
        assert activity[1]["total"] == 1
        activity_sql = _compiled_sql(mock_session.execute.await_args_list[3].args[0])
        assert "date_trunc('hour', timezone('Europe/Istanbul'" in activity_sql

    @pytest.mark.parametrize("window, bucket_count", [("today", 24), ("7d", 7), ("30d", 30)])
    def test_chart_uses_one_cutoff_for_every_aggregate(
        self, client, mock_session, teacher_id, window, bucket_count
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)
        mock_session.execute = AsyncMock(
            side_effect=[
                _scalar_result(42),
                _one_result(SimpleNamespace(total=4, blocked=2)),
                _rows_result([]),
                _rows_result([]),
                _rows_result([]),
            ]
        )

        response = client.get("/api/teacher/dns-stats", params={"window": window})

        assert response.status_code == 200
        assert response.json()["data"]["chart"]["through_log_id"] == 42
        chart = response.json()["data"]["chart"]
        assert chart["window"] == window
        assert len(chart["activity"]) == bucket_count
        assert all(bucket["total"] == 0 for bucket in chart["activity"])
        statements = [call.args[0] for call in mock_session.execute.await_args_list]
        cutoff_sql = _compiled_sql(statements[0])
        assert "max(dns_logs.id)" in cutoff_sql
        assert "dns_logs.id <= 42" not in cutoff_sql
        for statement in statements[1:]:
            assert "dns_logs.id <= 42" in _compiled_sql(statement)

    def test_breakdown_uses_primary_category_manual_and_other(
        self, client, mock_session, teacher_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)
        breakdown_rows = [
            SimpleNamespace(kind="category", category_id="ads", count=2),
            SimpleNamespace(kind="manual", category_id=None, count=1),
            SimpleNamespace(kind="other", category_id=None, count=1),
        ]
        mock_session.execute = AsyncMock(
            side_effect=[
                _scalar_result(11),
                _one_result(SimpleNamespace(total=5, blocked=4)),
                _rows_result([]),
                _rows_result([]),
                _rows_result(breakdown_rows),
            ]
        )

        response = client.get("/api/teacher/dns-stats", params={"window": "7d"})

        assert response.status_code == 200
        data = response.json()["data"]
        assert data["chart"]["breakdown"] == [
            {"kind": "category", "category_id": "ads", "count": 2},
            {"kind": "manual", "category_id": None, "count": 1},
            {"kind": "other", "category_id": None, "count": 1},
        ]
        assert (
            sum(item["count"] for item in data["chart"]["breakdown"]) == data["blocked"]
        )

        breakdown_sql = _compiled_sql(mock_session.execute.await_args_list[-1].args[0])
        assert "block_categories ->> 0" in breakdown_sql
        assert "block_reason = 'manual'" in breakdown_sql
        assert "ELSE 'other'" in breakdown_sql
        assert KNOWN_BLOCK_CATEGORIES == {
            "abuse",
            "ads",
            "crypto",
            "drugs",
            "facebook",
            "fraud",
            "gambling",
            "malware",
            "phishing",
            "piracy",
            "porn",
            "ransomware",
            "redirect",
            "scam",
            "tiktok",
            "torrent",
            "tracking",
            "twitter",
        }

    @pytest.mark.parametrize("range_param", ["since", "until"])
    def test_window_rejects_since_or_until(
        self, client, mock_session, teacher_id, range_param
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        response = client.get(
            "/api/teacher/dns-stats",
            params={"window": "today", range_param: "2026-08-01T00:00:00Z"},
        )

        assert response.status_code == 422
        mock_session.execute.assert_not_called()

    def test_window_rejects_unknown_value(self, client, mock_session, teacher_id):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)

        response = client.get("/api/teacher/dns-stats", params={"window": "90d"})

        assert response.status_code == 422
        mock_session.execute.assert_not_called()

    def test_chart_filter_cutoff_respects_teacher_device_student_and_dev_scope(
        self, client, mock_session, teacher_id, student_id, device_id
    ):
        teacher = make_user(teacher_id, "teacher")
        set_auth_override(client, mock_session, teacher)
        # Ownership pre-checks (teacher path):
        #  1. device lookup                                 (scalar_one_or_none)
        #  2. assert_device_owned -> student lookup         (scalar_one_or_none)
        #  3. _get_owned_student -> student lookup          (scalar_one_or_none)
        # then the analytics queries.
        owned_device = SimpleNamespace(student_id=student_id)
        owned_student = make_user(student_id, "student", created_by=teacher.id)
        mock_session.execute = AsyncMock(
            side_effect=[
                _scalar_result(owned_device),
                _scalar_result(owned_student),
                _scalar_result(owned_student),
                _scalar_result(7),
                _one_result(SimpleNamespace(total=0, blocked=0)),
                _rows_result([]),
                _rows_result([]),
                _rows_result([]),
            ]
        )

        response = client.get(
            "/api/teacher/dns-stats",
            params={
                "window": "today",
                "device_id": str(device_id),
                "student_id": str(student_id),
            },
        )

        assert response.status_code == 200
        teacher_sql = [
            _compiled_sql(call.args[0]) for call in mock_session.execute.await_args_list
        ]
        # Skip the 3 ownership pre-check statements; assert on analytics scope.
        analytics_sql = teacher_sql[3:]
        assert analytics_sql, "expected analytics queries to run"
        assert all("users.created_by" in statement for statement in analytics_sql)
        assert all("dns_logs.device_id" in statement for statement in analytics_sql)
        assert all("users.id" in statement for statement in analytics_sql)

        dev = make_user(teacher_id, "dev")
        set_auth_override(client, mock_session, dev)
        mock_session.execute = AsyncMock(
            side_effect=[
                _scalar_result(7),
                _one_result(SimpleNamespace(total=0, blocked=0)),
                _rows_result([]),
                _rows_result([]),
                _rows_result([]),
            ]
        )
        response = client.get("/api/teacher/dns-stats", params={"window": "today"})

        assert response.status_code == 200
        dev_sql = [
            _compiled_sql(call.args[0]) for call in mock_session.execute.await_args_list
        ]
        assert all("users.created_by" not in statement for statement in dev_sql)
