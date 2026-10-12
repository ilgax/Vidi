"""Independent recovery API. Run behind TLS on its own host and origin."""

import asyncio
import json
import os
from contextlib import asynccontextmanager
from pathlib import Path
from urllib.parse import urlsplit

from fastapi import FastAPI, HTTPException, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import FileResponse, JSONResponse
from fastapi.staticfiles import StaticFiles
from pydantic import BaseModel, ConfigDict, Field

from . import management_configuration
from .auth import Auth, hash_password, verify_password
from .auto_reboot import configuration as auto_reboot_configuration
from .auto_reboot import public_view as auto_reboot_view
from .auto_reboot import validate_credentials
from .contracts import CAPABILITIES, HOST_ROLES, catalog
from .health_projection import project_health
from .monitor import Monitor, public_url, validate_probes
from .observations import clean_observation
from .operations_release import IDENTITY
from .recovery_access import RecoveryAccess
from .scheduling import Policy, Scheduler, next_window
from .store import Conflict, Store, token_hash
from .vault import Vault

COOKIE = "vidi_ops_session"


class StrictBody(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)


class Login(StrictBody):
    name: str = Field(min_length=1, max_length=80)
    password: str = Field(max_length=256)


class HostRegistration(StrictBody):
    name: str = Field(min_length=1, max_length=80)
    role: str


class OperationRequest(StrictBody):
    host: str
    action: str
    arguments: dict = Field(default_factory=dict)
    request_key: str = Field(min_length=8, max_length=128)
    expected_revision: str | None = None


class SchedulePreview(StrictBody):
    configuration: Policy


class ScheduleChange(SchedulePreview):
    expected_revision: str | None = Field(default=None, max_length=36)
    request_key: str = Field(min_length=36, max_length=36)


class Observation(StrictBody):
    revision: str = Field(max_length=128)
    observation: dict
    capabilities: list[str] = Field(max_length=100)


class Completion(StrictBody):
    receipt: str = Field(max_length=128)
    status: str
    result: dict


class PasskeyResponse(StrictBody):
    id: str
    credential: dict
    name: str = Field(default="Recovery passkey", max_length=80)


class PasswordChange(StrictBody):
    current: str = Field(max_length=256)
    password: str = Field(min_length=14, max_length=256)


class RecoveryLogin(StrictBody):
    name: str = Field(min_length=1, max_length=80)
    code: str = Field(max_length=100)


class CodeActivation(StrictBody):
    batch: str = Field(max_length=36)
    code: str = Field(max_length=100)


class RecoveredPassword(StrictBody):
    password: str = Field(min_length=14, max_length=256)


class AutoRebootConfiguration(StrictBody):
    enabled: bool
    key: str | None = Field(default=None, max_length=200)
    hash: str | None = Field(default=None, max_length=200)


class MonitoringConfiguration(StrictBody):
    probes: list[dict] = Field(max_length=5)
    webhook: str | None = Field(default=None, max_length=2000)


def create_app(
    store: Store,
    origin: str,
    static_dir: Path | None = None,
    *,
    config_file: Path | None = None,
):
    parsed = urlsplit(origin)
    if parsed.scheme != "https" and not (
        parsed.scheme == "http" and parsed.hostname in {"localhost", "127.0.0.1"}
    ):
        raise ValueError("Operations requires an HTTPS origin")
    if (
        parsed.path
        or parsed.query
        or parsed.fragment
        or parsed.username
        or not parsed.hostname
    ):
        raise ValueError("Configure an exact Operations origin")
    auth = Auth(store, origin, parsed.hostname)
    recovery = RecoveryAccess(auth)
    vault = Vault(store)
    monitor = Monitor(store, vault)
    scheduler = Scheduler(store, lambda: json.loads(vault.get("public_probes") or "[]"))

    @asynccontextmanager
    async def lifespan(_app):
        stop = asyncio.Event()

        async def collect():
            while not stop.is_set():
                try:
                    await asyncio.to_thread(scheduler.once)
                except Exception:  # noqa: BLE001 - preserve independent recovery after a scheduling failure.
                    print("Operations scheduling cycle failed", flush=True)
                try:
                    await asyncio.to_thread(monitor.once)
                except Exception:  # noqa: BLE001 - keep independent recovery available after a probe failure.
                    # Do not log exception contents; provider errors can include URLs.
                    print("Operations monitoring cycle failed", flush=True)
                try:
                    await asyncio.wait_for(stop.wait(), 30)
                except TimeoutError:
                    pass

        task = asyncio.create_task(collect())
        try:
            yield
        finally:
            stop.set()
            await task
            monitor.close()

    app = FastAPI(
        title="Vidi Operations",
        docs_url=None,
        redoc_url=None,
        openapi_url=None,
        lifespan=lifespan,
    )
    app.state.store, app.state.auth = store, auth
    app.state.scheduler = scheduler

    @app.middleware("http")
    async def boundary(request: Request, call_next):
        if request.url.path.startswith("/ops/api"):
            # Bound decoded payloads even for requests with no Content-Length header.
            size = 0
            chunks = []
            async for chunk in request.stream():
                size += len(chunk)
                if size > 196608:
                    return JSONResponse(
                        {"detail": "Request is too large"}, status_code=413
                    )
                chunks.append(chunk)
            request._body = b"".join(chunks)
            if (
                request.method
                not in {
                    "GET",
                    "HEAD",
                    "OPTIONS",
                }
                and not request.url.path.startswith("/ops/api/hosts/")
                and request.headers.get("origin") != origin
            ):
                return JSONResponse(
                    {"detail": "Invalid request origin"}, status_code=403
                )
        response = await call_next(request)
        response.headers["Cache-Control"] = "no-store"
        response.headers["X-Content-Type-Options"] = "nosniff"
        response.headers["Referrer-Policy"] = "no-referrer"
        response.headers["Content-Security-Policy"] = (
            "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
        )
        return response

    @app.exception_handler(Conflict)
    async def conflict(_request, error):
        return JSONResponse({"detail": str(error)}, status_code=409)

    @app.exception_handler(PermissionError)
    async def forbidden(_request, error):
        return JSONResponse({"detail": str(error)}, status_code=403)

    @app.exception_handler(ValueError)
    async def invalid(_request, error):
        return JSONResponse({"detail": "Invalid operation data"}, status_code=400)

    @app.exception_handler(RequestValidationError)
    async def invalid_body(_request, _error):
        # Pydantic errors normally echo inputs, including passwords/uploads.
        return JSONResponse({"detail": "Invalid request fields"}, status_code=422)

    def operator(request, elevated=False):
        if "x-impersonate" in request.headers:
            raise PermissionError("Operations is unavailable while impersonating")
        return auth.session(request.cookies.get(COOKIE, ""), elevated)

    def host_auth(request, host_id):
        authorization = request.headers.get("authorization", "")
        if not authorization.startswith("Bearer "):
            raise PermissionError("Host authentication required")
        return store.authenticate_host(host_id, authorization.removeprefix("Bearer "))

    def signed_in(token):
        response = JSONResponse({"ok": True})
        response.set_cookie(
            COOKIE,
            token,
            secure=parsed.scheme == "https",
            httponly=True,
            samesite="strict",
            max_age=3600,
            path="/ops/api",
        )
        return response

    @app.get("/ops/api/health")
    def health():
        with store.connect() as connection:
            connection.execute("SELECT 1")
        return {"status": "ok", "production_dependency": False}

    @app.post("/ops/api/login")
    def login(body: Login, request: Request):
        return signed_in(
            auth.login(
                body.name,
                body.password,
                request.client.host if request.client else "unknown",
            )
        )

    @app.post("/ops/api/logout")
    def logout(request: Request):
        with store.connect() as connection:
            connection.execute(
                "DELETE FROM sessions WHERE token=?",
                (token_hash(request.cookies.get(COOKIE, "")),),
            )
        response = JSONResponse({"ok": True})
        response.delete_cookie(COOKIE, path="/ops/api")
        return response

    @app.post("/ops/api/recovery/sign-in")
    def recovery_login(body: RecoveryLogin, request: Request):
        return signed_in(
            recovery.login(
                body.name,
                body.code,
                request.client.host if request.client else "unknown",
            )
        )

    @app.post("/ops/api/recovery/password")
    def recovery_password(body: RecoveredPassword, request: Request):
        return signed_in(recovery.reset_password(operator(request), body.password))

    @app.post("/ops/api/recovery-codes")
    def generate_codes(request: Request):
        return recovery.generate(operator(request, True))

    @app.post("/ops/api/recovery-codes/activate")
    def activate_codes(body: CodeActivation, request: Request):
        return recovery.activate(operator(request, True), body.batch, body.code)

    @app.get("/ops/api/me")
    def me(request: Request):
        user = operator(request)
        with store.connect() as connection:
            keys = connection.execute(
                "SELECT id,name FROM passkeys WHERE operator_id=?", (user["id"],)
            ).fetchall()
        return {
            "id": user["id"],
            "name": user["name"],
            "verified_until": user["session_expires"]
            if user["verified"] and not user["recovery"]
            else 0,
            "passkeys": [dict(row) for row in keys],
            "recovery_session": bool(user["recovery"]),
            "recovery_codes": recovery.status(user),
        }

    @app.post("/ops/api/passkeys/{kind}/begin")
    def begin(kind: str, request: Request):
        return auth.begin(operator(request), kind)

    @app.post("/ops/api/passkeys/finish")
    def finish(body: PasskeyResponse, request: Request):
        return signed_in(
            auth.finish(operator(request), body.id, body.credential, body.name)
        )

    @app.delete("/ops/api/passkeys/{key_id}")
    def remove_key(key_id: str, request: Request):
        user = operator(request, True)
        with store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            if (
                connection.execute(
                    "SELECT count(*) FROM passkeys WHERE operator_id=?", (user["id"],)
                ).fetchone()[0]
                <= 1
            ):
                raise Conflict("Keep at least one recovery passkey")
            connection.execute(
                "DELETE FROM passkeys WHERE id=? AND operator_id=?",
                (key_id, user["id"]),
            )
            store.audit(connection, user["id"], "passkey.revoked", key_id)
        return {"ok": True}

    @app.post("/ops/api/password")
    def password(body: PasswordChange, request: Request):
        user = operator(request, True)
        if not verify_password(body.current, user["password"]):
            raise PermissionError("Current password is incorrect")
        with store.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            auth.require_current(connection, user)
            connection.execute(
                "UPDATE operators SET password=?,version=version+1 WHERE id=?",
                (hash_password(body.password), user["id"]),
            )
            store.audit(connection, user["id"], "password.changed", user["id"])
        return {"ok": True, "sign_in_required": True}

    @app.post("/ops/api/sessions/revoke")
    def revoke(request: Request):
        user = operator(request, True)
        with store.connect() as connection:
            connection.execute(
                "UPDATE operators SET version=version+1 WHERE id=?", (user["id"],)
            )
            store.audit(connection, user["id"], "sessions.revoked", user["id"])
        return {"ok": True}

    @app.get("/ops/api/overview")
    def overview(request: Request):
        operator(request)
        return {
            "manager_operations_release": IDENTITY,
            "expected_operations_release": IDENTITY,
            "hosts": store.hosts(),
            "operations": store.operations(),
            "health": monitor.status(),
            "integrations": vault.metadata(),
            "catalog": {role: catalog(role) for role in HOST_ROLES},
        }

    @app.get("/ops/api/configuration")
    def manager_configuration(request: Request):
        operator(request)
        return management_configuration.manager(
            store, origin, static_dir, vault, config_file
        )

    @app.get("/ops/api/monitoring")
    def monitoring(request: Request):
        operator(request)
        return {
            "probes": json.loads(vault.get("public_probes") or "[]"),
            "webhook_configured": vault.get("outage_webhook") is not None,
            "health": monitor.status(),
        }

    @app.put("/ops/api/monitoring")
    def configure_monitoring(body: MonitoringConfiguration, request: Request):
        user = operator(request, True)
        probes = validate_probes(body.probes)
        if body.webhook is not None:
            public_url(body.webhook)
        vault.put("public_probes", json.dumps(probes), user["id"])
        if body.webhook is not None:
            vault.put("outage_webhook", body.webhook, user["id"])
        return {"ok": True}

    @app.get("/ops/api/auto-reboot")
    def auto_reboot(request: Request):
        operator(request)
        return auto_reboot_view(vault)

    @app.put("/ops/api/auto-reboot")
    def configure_auto_reboot(body: AutoRebootConfiguration, request: Request):
        user = operator(request, True)
        current = auto_reboot_configuration(vault) or {}
        if (body.key is None) != (body.hash is None):
            raise ValueError("Enter both the API key and the API hash")
        key = (
            validate_credentials(body.key)
            if body.key is not None
            else current.get("key")
        )
        hash_ = (
            validate_credentials(body.hash)
            if body.hash is not None
            else current.get("hash")
        )
        if not key or not hash_:
            raise ValueError("Enter the provider API key and hash first")
        # Credentials are write-only: only configured/enabled leave the vault.
        vault.put(
            "racknerd_api",
            json.dumps({"key": key, "hash": hash_, "enabled": body.enabled}),
            user["id"],
        )
        return auto_reboot_view(vault)

    @app.get("/ops/api/resources/{host_id}")
    def resources(host_id: str, request: Request, hourly: bool = False):
        operator(request)
        return {
            "samples": store.samples(host_id, hourly),
            "aggregation": "hourly_minimum_available" if hourly else "observed",
            "metric_aggregation": "hourly_min_max" if hourly else "observed",
        }

    @app.get("/ops/api/maintenance-schedules/{host_id}")
    def maintenance_schedule(host_id: str, request: Request):
        operator(request)
        return scheduler.view(host_id)

    @app.post("/ops/api/maintenance-schedules/{host_id}/preview")
    def preview_maintenance_schedule(
        host_id: str, body: SchedulePreview, request: Request
    ):
        operator(request)
        scheduler.view(host_id)
        return {
            "next_at": next_window(body.configuration, store.clock())
            if body.configuration.enabled
            else None
        }

    @app.put("/ops/api/maintenance-schedules/{host_id}")
    def configure_maintenance_schedule(
        host_id: str, body: ScheduleChange, request: Request
    ):
        user = operator(request, True)
        if body.configuration.enabled and not recovery.status(user)["ready"]:
            raise PermissionError(
                "Save and test offline recovery codes before enabling automatic maintenance"
            )
        return scheduler.configure(
            user,
            host_id,
            body.configuration.model_dump(),
            body.expected_revision,
            body.request_key,
        )

    @app.post("/ops/api/host-registration")
    def register_host(body: HostRegistration, request: Request):
        return store.register_host(operator(request, True)["id"], body.name, body.role)

    @app.delete("/ops/api/host-registration/{host_id}")
    def revoke_host(host_id: str, request: Request):
        user = operator(request, True)
        with store.connect() as connection:
            connection.execute("UPDATE hosts SET active=0 WHERE id=?", (host_id,))
            store.audit(connection, user["id"], "host.revoked", host_id)
        return {"ok": True}

    @app.post("/ops/api/operations", status_code=202)
    def submit(body: OperationRequest, request: Request):
        user = operator(
            request,
            bool(
                CAPABILITIES.get(body.action) and CAPABILITIES[body.action].disruptive
            ),
        )
        if body.action not in {
            "diagnostics",
            "logs",
            "search_logs",
            "database",
            "database_policies",
            "configuration",
            "operations_configuration",
            "pool_budget",
            "backup_inventory",
            "host_maintenance",
            "security_updates",
        } and (user["recovery"] or not recovery.status(user)["ready"]):
            raise PermissionError(
                "Save and test offline recovery codes under Access before host changes"
            )
        return store.submit(
            user["id"],
            body.host,
            body.action,
            body.arguments,
            body.request_key,
            body.expected_revision,
            public_checks=json.loads(vault.get("public_probes") or "[]"),
        )

    @app.get("/ops/api/operations")
    def operations(request: Request, before: float | None = None):
        operator(request)
        return store.operations(before)

    @app.get("/ops/api/requests/{request_key}")
    def request_result(request_key: str, request: Request):
        return {
            "operation": store.request_operation(operator(request)["id"], request_key)
        }

    @app.post("/ops/api/requests/withdraw")
    def withdraw(body: OperationRequest, request: Request):
        return store.withdraw(
            operator(request)["id"],
            body.host,
            body.action,
            body.arguments,
            body.request_key,
            body.expected_revision,
        )

    @app.post("/ops/api/operations/{operation_id}/cancel")
    def cancel(operation_id: str, request: Request):
        store.cancel(operator(request)["id"], operation_id)
        return {"ok": True}

    @app.get("/ops/api/audit")
    def audit(request: Request, before: int = 9223372036854775807):
        operator(request)
        with store.connect() as connection:
            return [
                dict(row)
                for row in connection.execute(
                    "SELECT * FROM audit WHERE seq<? ORDER BY seq DESC LIMIT 100",
                    (before,),
                ).fetchall()
            ]

    @app.get("/ops/api/diagnostic-bundle")
    def export(request: Request):
        user = operator(request)
        with store.connect() as connection:
            store.audit(connection, user["id"], "diagnostics.exported", "operations")
        return JSONResponse(
            {"hosts": store.hosts(), "operations": store.operations()},
            headers={
                "Content-Disposition": 'attachment; filename="vidi-diagnostics.json"'
            },
        )

    def health_response(host):
        if host["role"] != "production":
            return {}
        try:
            return {"health_projection": project_health(store)}
        except (ValueError, TypeError, OverflowError):
            return {"health_projection": None}

    @app.get("/ops/api/hosts/{host_id}/operations-release")
    def operations_release(host_id: str, request: Request):
        host_auth(request, host_id)
        host = next(item for item in store.hosts() if item["id"] == host_id)
        return {
            "manager": IDENTITY,
            "executor": host["observation"].get("operations_release"),
            "host_id": host_id,
            "role": host["role"],
            "active": host["active"],
            "online": host["online"],
            "observed_at": host["observation"].get("observed_at"),
        }

    @app.post("/ops/api/hosts/{host_id}/observation")
    def observation(host_id: str, body: Observation, request: Request):
        host = host_auth(request, host_id)
        permitted = {item["action"] for item in catalog(host["role"])}
        if set(body.capabilities) - permitted:
            raise ValueError("Unsupported host capabilities")
        # Serialize and redact again at the trust boundary; only executor schemas are accepted later.
        cleaned = clean_observation(body.observation)
        store.observe(host_id, body.revision, cleaned, body.capabilities)
        return {"ok": True, **health_response(host)}

    @app.post("/ops/api/hosts/{host_id}/claim")
    def claim(host_id: str, request: Request):
        host = host_auth(request, host_id)
        return {"operation": store.claim(host_id), **health_response(host)}

    @app.post("/ops/api/hosts/{host_id}/operations/{operation_id}")
    def complete(host_id: str, operation_id: str, body: Completion, request: Request):
        host = host_auth(request, host_id)
        store.complete(host_id, operation_id, body.receipt, body.status, body.result)
        return {"ok": True, **health_response(host)}

    if static_dir and static_dir.is_dir():
        if (static_dir / "assets").is_dir():
            app.mount(
                "/assets", StaticFiles(directory=static_dir / "assets"), name="assets"
            )

        @app.get("/{path:path}")
        def frontend(path: str):
            if path.startswith("ops/api"):
                raise HTTPException(404)
            return FileResponse(static_dir / "index.html")

    return app


def application():
    return create_app(
        Store(
            os.environ.get("OPS_DATABASE", "/var/lib/vidi-operations/operations.sqlite")
        ),
        os.environ["OPS_ORIGIN"],
        Path(
            os.environ.get("OPS_STATIC_DIR", "/opt/vidi-operations/current/dashboard")
        ),
        config_file=management_configuration.MANAGER_FILE,
    )
