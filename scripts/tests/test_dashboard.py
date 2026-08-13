"""
Dashboard visual test seeder.

Wipes and re-seeds a teacher + 5 students (one per alert type + one clean)
with devices, alerts, DNS logs, and a block rule.

Run:
    docker compose exec backend python test_dashboard.py

Then log in at http://localhost:5173 with:
    name: Teacher / password: example-only-password
"""

import asyncio
import uuid
from datetime import datetime, timedelta, timezone

from sqlalchemy import delete, select

from app.core.security import hash_password
from app.database import async_session_factory
from app.models.alert import Alert
from app.models.block_rule import BlockRule
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User

# ── Fixed IDs (stable across re-runs) ─────────────────────────────────────────

TEACHER_ID = uuid.UUID("00000000-0002-0000-0000-000000000000")
TEACHER_NAME = "ercan"
TEACHER_PASSWORD = "ercan123"

STUDENTS = [
    {
        "id":         uuid.UUID("00000000-0002-0000-0000-000000000001"),
        "name":       "Ahmet",
        "surname":    "Yılmaz",
        "device_id":  uuid.UUID("00000000-0002-0000-0000-000000000011"),
        "udid":       "DASH-VPN-001",
        "device_name": "Ahmet's iPad",
        "state":      "vpn_suspected",
        "last_ip":    "45.33.32.156",
        "last_ip_type": "vpn",
        "alert_type": "vpn_suspected",
        "alert_score": 6,
    },
    {
        "id":         uuid.UUID("00000000-0002-0000-0000-000000000002"),
        "name":       "Elif",
        "surname":    "Kaya",
        "device_id":  uuid.UUID("00000000-0002-0000-0000-000000000012"),
        "udid":       "DASH-SILENT-001",
        "device_name": "Elif's iPad",
        "state":      "silent",
        "last_ip":    "78.190.42.11",
        "last_ip_type": "residential",
        "alert_type": "silent",
        "alert_score": 2,
    },
    {
        "id":         uuid.UUID("00000000-0002-0000-0000-000000000003"),
        "name":       "Mert",
        "surname":    "Demir",
        "device_id":  uuid.UUID("00000000-0002-0000-0000-000000000013"),
        "udid":       "DASH-REMOVED-001",
        "device_name": "Mert's iPad",
        "state":      "removed",
        "last_ip":    "78.191.10.5",
        "last_ip_type": "residential",
        "alert_type": "removed",
        "alert_score": 4,
    },
    {
        "id":         uuid.UUID("00000000-0002-0000-0000-000000000005"),
        "name":       "Zeynep",
        "surname":    "Çelik",
        "device_id":  uuid.UUID("00000000-0002-0000-0000-000000000015"),
        "udid":       "DASH-CLEAN-001",
        "device_name": "Zeynep's iPad",
        "state":      "active",
        "last_ip":    "78.190.55.77",
        "last_ip_type": "residential",
        "alert_type": None,
        "alert_score": None,
    },
]

DNS_DOMAINS = [
    "google.com", "youtube.com", "instagram.com", "tiktok.com",
    "discord.com", "twitch.tv", "reddit.com", "snapchat.com",
    "twitter.com", "netflix.com", "spotify.com", "github.com",
]


# ── Teardown ───────────────────────────────────────────────────────────────────

async def teardown(session) -> None:
    # Find ALL students ever created by this teacher (not just the current STUDENTS list)
    # so re-runs after schema changes don't leave orphaned rows that block teacher deletion.
    result = await session.execute(
        select(User.id).where(User.created_by == TEACHER_ID)
    )
    all_student_ids = [row[0] for row in result.all()]

    if all_student_ids:
        result = await session.execute(
            select(Device.id).where(Device.student_id.in_(all_student_ids))
        )
        all_device_ids = [row[0] for row in result.all()]

        if all_device_ids:
            await session.execute(delete(Alert).where(Alert.device_id.in_(all_device_ids)))
            await session.execute(delete(DnsLog).where(DnsLog.device_id.in_(all_device_ids)))
            await session.execute(delete(Device).where(Device.id.in_(all_device_ids)))

        await session.execute(delete(EnrollmentToken).where(EnrollmentToken.student_id.in_(all_student_ids)))
        # block_rules.student_id → users, so must delete before deleting students
        await session.execute(delete(BlockRule).where(BlockRule.student_id.in_(all_student_ids)))
        await session.execute(delete(User).where(User.id.in_(all_student_ids)))

    await session.execute(delete(BlockRule).where(BlockRule.created_by == TEACHER_ID))
    await session.execute(delete(User).where(User.id == TEACHER_ID))
    await session.commit()


# ── Seed ──────────────────────────────────────────────────────────────────────

async def seed() -> None:
    async with async_session_factory() as session:
        # Get dev user to set created_by on the teacher
        result = await session.execute(select(User).where(User.role == "dev"))
        dev = result.scalar_one_or_none()
        if dev is None:
            print("ERROR: dev account not found — start the backend first so it seeds.")
            return

        print("Tearing down previous dashboard fixtures…")
        await teardown(session)

        now = datetime.now(timezone.utc)

        # Teacher
        session.add(User(
            id=TEACHER_ID,
            name=TEACHER_NAME,
            password_hash=hash_password(TEACHER_PASSWORD),
            role="teacher",
            created_by=dev.id,
        ))
        await session.flush()

        for s in STUDENTS:
            # Student account
            session.add(User(
                id=s["id"],
                name=s["name"],
                surname=s["surname"],
                password_hash=hash_password("student123"),
                role="student",
                created_by=TEACHER_ID,
            ))
            await session.flush()

            # Device — flush before Alert so the FK exists
            session.add(Device(
                id=s["device_id"],
                student_id=s["id"],
                udid=s["udid"],
                platform="ios",
                name=s["device_name"],
                last_checkin=now - timedelta(minutes=5),
                last_ip=s["last_ip"],
                last_ip_type=s["last_ip_type"],
                removed_at=(now - timedelta(minutes=5)) if s["state"] == "removed" else None,
                last_management_checkin=now - timedelta(minutes=5),
                last_dns_at=(now - timedelta(hours=2)) if s["state"] == "silent" else now - timedelta(minutes=5),
            ))
            await session.flush()

            # Alert (if applicable)
            if s["alert_type"] is not None:
                session.add(Alert(
                    device_id=s["device_id"],
                    type=s["alert_type"],
                    score=s["alert_score"],
                    acknowledged=False,
                ))

            # DNS logs — spread over the last 2 hours for the first 3 students
            if s["state"] != "removed":
                for i, domain in enumerate(DNS_DOMAINS):
                    session.add(DnsLog(
                        device_id=s["device_id"],
                        domain=domain,
                        queried_at=now - timedelta(minutes=i * 8),
                        blocked=domain in ("tiktok.com", "instagram.com"),
                    ))

        # A global block rule and a per-student one
        session.add(BlockRule(
            domain="tiktok.com",
            student_id=None,
            created_by=TEACHER_ID,
        ))
        session.add(BlockRule(
            domain="instagram.com",
            student_id=STUDENTS[0]["id"],
            created_by=TEACHER_ID,
        ))

        await session.commit()
        print("Done.")


# ── Main ──────────────────────────────────────────────────────────────────────

asyncio.run(seed())

print()
print("── Dashboard test data ───────────────────────────────")
print("  URL:      http://localhost:5173")
print(f"  Name:     {TEACHER_NAME}")
print(f"  Password: {TEACHER_PASSWORD}")
print()
print("  Students seeded:")
for s in STUDENTS:
    tag = f"[{s['alert_type']}]" if s["alert_type"] else "[clean]"
    print(f"    {tag:<20}  {s['name']} {s['surname']}")
print("──────────────────────────────────────────────────────")
