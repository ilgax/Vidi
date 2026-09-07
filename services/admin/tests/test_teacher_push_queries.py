"""Exercise Core's recipient queries against active and revoked accounts."""

import re
import sqlite3
from pathlib import Path

import pytest

SCORING = (
    Path(__file__).resolve().parents[3]
    / "services/core/internal/api/scoring.go"
).read_text()


@pytest.mark.parametrize(
    ("role", "active", "created_by", "eligible"),
    [
        ("teacher", True, "dev", True),
        ("dev", True, None, True),
        ("teacher", False, "dev", False),
        ("teacher", False, None, False),  # soft-deleted teacher
        ("dev", False, None, False),
        ("student", True, "dev", False),
    ],
)
def test_alert_queries_exclude_ineligible_recipients(
    role, active, created_by, eligible
):
    with sqlite3.connect(":memory:") as db:
        db.executescript(
            """
            CREATE TABLE users (
                id TEXT PRIMARY KEY, role TEXT, is_active BOOLEAN,
                created_by TEXT, fcm_token TEXT
            );
            CREATE TABLE user_fcm_tokens (user_id TEXT, token TEXT);
            INSERT INTO users VALUES
                ('student', 'student', true, 'owner', NULL),
                ('other', 'teacher', true, 'dev', 'other-legacy');
            INSERT INTO user_fcm_tokens VALUES
                ('owner', 'browser-a'), ('owner', 'browser-b'),
                ('other', 'other-browser');
            """
        )
        db.execute(
            "INSERT INTO users VALUES ('owner', ?, ?, ?, 'legacy')",
            (role, active, created_by),
        )

        # Execute the production SQL, not a rewritten copy of its predicates.
        for prefix, parameter, expected in [
            ("SELECT u.id FROM users u", "student", [("owner",)]),
            (
                "SELECT t.token FROM user_fcm_tokens t",
                "owner",
                [("browser-a",), ("browser-b",)],
            ),
            ("SELECT fcm_token FROM users", "owner", [("legacy",)]),
        ]:
            match = re.search(r"`(" + re.escape(prefix) + r".*?)`", SCORING, re.DOTALL)
            assert match is not None, f"Cannot find Core query: {prefix}"
            rows = db.execute(match.group(1), {"1": parameter}).fetchall()
            assert sorted(rows) == (sorted(expected) if eligible else [])
