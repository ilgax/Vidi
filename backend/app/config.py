from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    DATABASE_URL: str = "postgresql+asyncpg://vidi:changethisinproduction@postgres:5432/vidi"
    SECRET_KEY: str = "changethisinproduction"
    ALGORITHM: str = "HS256"
    ACCESS_TOKEN_EXPIRE_MINUTES: int = 480
    IPAPI_KEY: str = ""
    DEV_PASSWORD: str = "changethisinproduction"
    EXPECTED_COUNTRY: str = "TR"  # ISO 3166-1 alpha-2 — alert if device IP resolves outside this country

    # Shared secret for DNS plugin ↔ backend communication
    DNS_API_KEY: str = ""
    # Domain the DNS proxy is served from — used to build the DoH URL in profiles
    # e.g. dns.xcyn.dev  (no scheme, no path)
    DNS_DOMAIN: str = "localhost:8053"

    # WebAuthn / Passkey settings
    # RP_ID must match the domain the dashboard is served from (no port, no protocol)
    RP_ID: str = "localhost"
    RP_NAME: str = "Vidi"
    # RP_ORIGIN must match the exact origin the dashboard runs on (including port in dev)
    RP_ORIGIN: str = "http://localhost:5173"

    # ── Suspicion scoring ─────────────────────────────────────────────────────
    # Each constant maps to one detection signal. Adjust in .env without touching code.
    SCORE_DATACENTER_ASN: int = 3       # IP type is datacenter, vpn, or tor
    SCORE_VPN_PROVIDER: int = 3         # known VPN provider flag (stacks on top of SCORE_DATACENTER_ASN)
    SCORE_FOREIGN_COUNTRY: int = 4      # IP resolves outside EXPECTED_COUNTRY
    SCORE_FOREIGN_RESIDENTIAL: int = 2  # residential IP but foreign country (stacks with SCORE_FOREIGN_COUNTRY)
    SCORE_DNS_SILENCE: int = 2          # no DNS logs during active schedule hours
    SCORE_PRIOR_ALERT: int = 1          # device already has an unresolved alert
    ALERT_THRESHOLD: int = 4            # minimum score to create an alert record
    FCM_THRESHOLD: int = 6              # minimum score to send an FCM push to the teacher

    # ── Firebase Cloud Messaging ──────────────────────────────────────────────
    # Paste the entire service account JSON as a single-line string here.
    # Leave empty to disable FCM (alerts still fire, just no push).
    FCM_CREDENTIALS_JSON: str = ""

    # ── NanoMDM / Apple MDM ───────────────────────────────────────────────────
    # Public URL of the NanoMDM server — embedded into .mobileconfig profiles.
    # Must be reachable by student iPads (i.e. the production domain).
    MDM_SERVER_URL: str = "https://mdm.sayackac.net"

    # Shared secret used to authenticate NanoMDM webhook calls.
    # Pass as ?key=<value> on the webhook URL:
    #   -webhook-url http://backend:8000/api/mdm/event?key=<NANOMDM_WEBHOOK_KEY>
    NANOMDM_WEBHOOK_KEY: str = "changethisinproduction"

    # NanoMDM management API key (the value passed to NanoMDM's -api flag).
    # Used by the backend to call NanoMDM's management API if needed.
    NANOMDM_API_KEY: str = "changethisinproduction"

    # Vidi Certificate Authority — signs per-device identity certs.
    # Both values must be base64-encoded PEM strings.
    # Generate once and back up; losing these requires re-enrollment of all devices.
    #
    # To generate:
    #   openssl genrsa -out vidi_ca.key 4096
    #   openssl req -new -x509 -days 3650 -key vidi_ca.key -out vidi_ca.crt \
    #       -subj "/CN=Vidi CA/O=Vidi"
    #   base64 -w0 vidi_ca.crt   # → CA_CERT_PEM value
    #   base64 -w0 vidi_ca.key   # → CA_KEY_PEM value
    CA_CERT_PEM: str = ""  # base64-encoded PEM
    CA_KEY_PEM: str = ""   # base64-encoded PEM

    model_config = SettingsConfigDict(env_file=".env", env_file_encoding="utf-8")


settings = Settings()
