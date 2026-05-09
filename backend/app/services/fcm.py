"""
Firebase Cloud Messaging — send push notifications to teacher devices.

Uses firebase-admin (synchronous SDK) run in a thread pool so it doesn't
block the async event loop.

FCM is optional: if FCM_CREDENTIALS_FILE is empty the functions are no-ops
and log a warning instead of raising.
"""
import asyncio
import logging
from functools import lru_cache

logger = logging.getLogger(__name__)


@lru_cache(maxsize=1)
def _get_firebase_app() -> object | None:
    """Initialise firebase-admin once and cache the app handle."""
    import json
    from app.config import settings

    if not settings.FCM_CREDENTIALS_JSON:
        logger.warning("FCM_CREDENTIALS_JSON not set — push notifications disabled")
        return None

    try:
        import firebase_admin
        from firebase_admin import credentials

        # Try to get existing app, initialize if not found
        try:
            return firebase_admin.get_app()
        except ValueError:
            cred = credentials.Certificate(json.loads(settings.FCM_CREDENTIALS_JSON))
            return firebase_admin.initialize_app(cred)
    except Exception:
        logger.exception("Failed to initialise firebase-admin — push notifications disabled")
        return None


def _send_sync(fcm_token: str, title: str, body: str) -> None:
    app = _get_firebase_app()
    if app is None:
        return

    try:
        from firebase_admin import messaging

        message = messaging.Message(
            notification=messaging.Notification(title=title, body=body),
            token=fcm_token,
        )
        # noinspection PyTypeChecker
        messaging.send(message, app=app)
        logger.info("FCM push sent (token=...%s)", fcm_token[-6:])
    except Exception:
        logger.exception("FCM send failed (token=...%s)", fcm_token[-6:])

def _send_silent_sync(fcm_token: str, data: dict) -> None:
    app = _get_firebase_app()
    if app is None:
        return

    try:
        from firebase_admin import messaging

        message = messaging.Message(
            data=data,
            token=fcm_token,
        )
        # noinspection PyTypeChecker
        messaging.send(message, app=app)
        logger.info("FCM silent push sent (token=...%s)", fcm_token[-6:])
    except Exception:
        logger.exception("FCM silent push failed (token=...%s)", fcm_token[-6:])


async def send_push(fcm_token: str, title: str, body: str) -> None:
    """Send an FCM push notification. Non-blocking — runs in a thread pool."""
    loop = asyncio.get_event_loop()
    await loop.run_in_executor(None, _send_sync, fcm_token, title, body)

async def send_silent_push(fcm_token: str, data: dict) -> None:
    """Send an FCM silent data push. Non-blocking — runs in a thread pool."""
    loop = asyncio.get_event_loop()
    await loop.run_in_executor(None, _send_silent_sync, fcm_token, data)
