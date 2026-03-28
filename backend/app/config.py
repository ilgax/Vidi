from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    DATABASE_URL: str = "postgresql+asyncpg://mihru:changethisinproduction@postgres:5432/mihru"
    SECRET_KEY: str = "changethisinproduction"
    ALGORITHM: str = "HS256"
    ACCESS_TOKEN_EXPIRE_MINUTES: int = 480
    IPAPI_KEY: str = ""
    DEV_EMAIL: str = "79969769+ilgax@users.noreply.github.com"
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
    RP_NAME: str = "MiHRu"
    # RP_ORIGIN must match the exact origin the dashboard runs on (including port in dev)
    RP_ORIGIN: str = "http://localhost:5173"

    model_config = SettingsConfigDict(env_file=".env", env_file_encoding="utf-8")


settings = Settings()
