"""Reviewed production inputs; metadata never grants permission to edit a value.

Defaults describe this source revision, not an assertion about a running image.
Consumers are actual readers, not every container inheriting the shared env file.
"""

from dataclasses import dataclass, field, replace


@dataclass(frozen=True)
class Setting:
    kind: str
    group: str
    owners: tuple[str, ...]
    workflow: str
    dependencies: tuple[str, ...] = ()
    defaults: dict[str, str] = field(default_factory=dict)
    overrides: dict[str, str] = field(default_factory=dict)


CATALOG: dict[str, Setting] = {}


def add(keys, kind, group, owners, workflow="deployment", dependencies=()):
    for key in keys.split():
        if key in CATALOG:
            raise ValueError("Duplicate catalog entry")
        CATALOG[key] = Setting(
            kind, group, tuple(owners.split()), workflow, dependencies
        )


add("ADMIN_DB_POOL_SIZE ADMIN_DB_MAX_OVERFLOW", "integer", "database", "admin")
add("CORE_DB_MAX_CONNS CORE_NANOMDM_DB_MAX_CONNS", "integer", "database", "core")
add("DNS_DB_MAX_CONNS", "integer", "database", "dns")
add("NANOMDM_DB_MAX_CONNS", "integer", "database", "mdm")
add("WEB_CONCURRENCY", "integer", "database", "admin", "capacity")
add(
    "POSTGRES_DB POSTGRES_USER",
    "identifier",
    "database",
    "postgres backup mdm-init",
    "database_identity",
)
add(
    "NANOMDM_POSTGRES_DB NANOMDM_POSTGRES_USER NANOMDM_READER_USER",
    "identifier",
    "database",
    "mdm-init mdm core",
    "database_identity",
)
add(
    "POSTGRES_PASSWORD",
    "secret",
    "database",
    "postgres mdm-init backup",
    "database_rotation",
    ("DATABASE_URL",),
)
add(
    "NANOMDM_POSTGRES_PASSWORD NANOMDM_READER_PASSWORD",
    "secret",
    "database",
    "mdm-init mdm core",
    "database_rotation",
    ("NANOMDM_DATABASE_URL",),
)
add(
    "DATABASE_URL",
    "secret",
    "database",
    "admin core dns relay",
    "database_rotation",
    ("POSTGRES_PASSWORD",),
)
add(
    "NANOMDM_DATABASE_URL",
    "secret",
    "database",
    "core",
    "database_rotation",
    ("NANOMDM_READER_PASSWORD",),
)
add("PGHOST PGUSER PGDATABASE", "identifier", "database", "mdm-init mdm", "compose")
add("PGPASSWORD", "secret", "database", "mdm-init mdm", "database_rotation")
add("POSTGRES_DATA_VOLUME", "identifier", "database", "postgres", "disaster_recovery")

add("SECRET_KEY SECRET_KEY_K1", "secret", "access", "admin core dns", "jwt_rotation")
add("DEV_PASSWORD", "secret", "access", "admin", "bootstrap")
add("ALGORITHM", "algorithm", "access", "admin", "jwt_rotation")
add("ACCESS_TOKEN_EXPIRE_MINUTES", "integer", "access", "admin")
add(
    "RP_ID",
    "hostname",
    "access",
    "admin",
    "origin_change",
    ("RP_ORIGIN", "PANEL_DOMAIN"),
)
add("RP_NAME", "label", "access", "admin")
add(
    "RP_ORIGIN",
    "origins",
    "access",
    "admin",
    "origin_change",
    ("PANEL_DOMAIN", "RP_ID"),
)
add(
    "CORS_ORIGINS",
    "origins",
    "access",
    "admin core",
    "origin_change",
    ("VIDI_DOMAIN", "PANEL_DOMAIN", "RP_ORIGIN"),
)
add(
    "WS_ALLOWED_ORIGINS",
    "origins",
    "access",
    "core",
    "origin_change",
    ("VIDI_DOMAIN", "PANEL_DOMAIN"),
)
add("OPS_PUBLIC_ORIGIN", "origin", "access", "admin", "management_origin")
add("ANDROID_PACKAGE_NAME", "identifier", "access", "admin", "origin_change", ("RP_ID", "ANDROID_RELEASE_CERT_SHA256"))
add("ANDROID_RELEASE_CERT_SHA256", "fingerprint", "access", "admin", "origin_change", ("RP_ID", "ANDROID_PACKAGE_NAME"))
add("ANDROID_PLAY_APP_SIGNING_CERT_SHA256", "fingerprint", "access", "admin", "origin_change", ("RP_ID", "ANDROID_PACKAGE_NAME"))
add("DEV_PORTAL_PASSPHRASE", "secret", "access", "core", "paired_rotation")
add(
    "DEV_PORTAL_PATTERN",
    "secret",
    "access",
    "core",
    "paired_rotation",
)

add(
    "VIDI_DOMAIN",
    "hostname",
    "network",
    "proxy",
    "origin_change",
    (
        "PANEL_DOMAIN",
        "CORS_ORIGINS",
        "WS_ALLOWED_ORIGINS",
        "FIX_ISSUE_PUBLIC_BASE",
        "LETSENCRYPT_LIVE_DIR",
    ),
)
add(
    "PANEL_DOMAIN MDM_DOMAIN",
    "hostname",
    "network",
    "proxy core cert-init",
    "origin_change",
)
add("CORE_API_URL DNS_PLUGIN_URL", "url", "network", "admin", "network_change")
add("ADMIN_INTERNAL_URL", "url", "network", "core", "network_change", ("INTERNAL_API_KEY",))
add("RELAY_MONITOR_URL", "url", "network", "admin core", "network_change")
add("BACKEND_URL DNS_UPSTREAM", "url", "network", "dns", "network_change")
add("DNS_DOMAIN", "authority", "network", "admin core", "origin_change")
add("LISTEN_ADDR", "authority", "network", "dns", "network_change")
add("PORT", "integer", "network", "core", "network_change")
add("DNS_API_KEY", "secret", "network", "admin core dns", "paired_rotation")
add("DNS_CREDENTIAL_KEY", "secret", "network", "core", "paired_rotation")
add("DNS_PUBLIC_URL", "url", "network", "admin core", "deployment")
add("DNS_PUBLIC_HOST", "hostname", "network", "proxy", "deployment")
add("IOS_DNS_V2_ENABLED", "boolean", "network", "admin core", "deployment")
add("DNS_PROXY_AUTH_KEY", "secret", "network", "proxy dns", "paired_rotation")
add("INTERNAL_API_KEY", "secret", "network", "admin core", "paired_rotation")
add("TRUSTED_PROXY_CIDRS", "cidrs", "network", "core", "network_change")
add(
    "DNS_RATE_LIMIT_RATE DNS_RATE_LIMIT_BURST DNS_PREAUTH_RATE_LIMIT_RATE DNS_PREAUTH_RATE_LIMIT_BURST DNS_V2_PREDB_RATE_LIMIT_RATE DNS_V2_PREDB_RATE_LIMIT_BURST",
    "decimal",
    "network",
    "dns",
)
add("MAX_WS_CONNS_PER_TEACHER", "integer", "network", "core")
add("DNS_SILENCE_MINUTES DEVICE_OFFLINE_HOURS", "integer", "network", "core")
add("CATEGORY_INDEX_PATH", "path", "network", "dns", "image")

add("EXPECTED_COUNTRY", "country", "school", "admin")
add(
    "SCHOOL_TIMEZONE",
    "timezone",
    "school",
    "admin core",
    dependencies=("EXPECTED_COUNTRY",),
)
add("IPAPI_KEY", "secret", "school", "admin core", "provider_replace")
add(
    "PLAY_INTEGRITY_REQUIRED",
    "boolean",
    "android",
    "core",
    dependencies=(
        "PLAY_INTEGRITY_CREDENTIALS_JSON",
        "PLAY_INTEGRITY_CREDENTIALS_PATH",
        "PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64",
    ),
)
add(
    "PLAY_INTEGRITY_CREDENTIALS_JSON PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64",
    "secret",
    "android",
    "core",
    "firebase_replace",
)
add("PLAY_INTEGRITY_CREDENTIALS_PATH", "path", "android", "core", "firebase_replace")
add(
    "FCM_CREDENTIALS_JSON",
    "secret",
    "firebase",
    "admin core",
    "firebase_replace",
    ("FCM_CREDENTIALS_PATH",),
)
add(
    "FCM_CREDENTIALS_PATH",
    "path",
    "firebase",
    "admin core",
    "firebase_replace",
    ("FCM_CREDENTIALS_JSON",),
)
add(
    "VITE_FIREBASE_API_KEY VITE_FIREBASE_AUTH_DOMAIN VITE_FIREBASE_PROJECT_ID VITE_FIREBASE_STORAGE_BUCKET VITE_FIREBASE_MESSAGING_SENDER_ID VITE_FIREBASE_APP_ID VITE_FIREBASE_VAPID_KEY",
    "build_input",
    "firebase",
    "proxy",
    "build",
)

add(
    "VITE_VIDI_ORIGIN VITE_PASSKEY_ORIGIN",
    "origin",
    "build",
    "proxy",
    "build",
    ("VIDI_DOMAIN", "PANEL_DOMAIN"),
)

# DSNs contain a public ingestion key. Presence is sufficient for this inventory.
add("SENTRY_DSN", "presence", "telemetry", "admin core dns", "provider_replace")
add("VITE_SENTRY_DSN", "build_input", "telemetry", "proxy", "build")
add("SENTRY_ENVIRONMENT", "identifier", "telemetry", "admin core dns")
add("SENTRY_TRACES_SAMPLE_RATE", "decimal", "telemetry", "admin core dns")

add(
    "MDM_SERVER_URL FIX_ISSUE_PUBLIC_BASE",
    "url",
    "apple",
    "admin core",
    "origin_change",
)
add("NANOMDM_API_URL", "url", "apple", "admin core", "network_change")
add(
    "NANOMDM_API_KEY NANOMDM_WEBHOOK_KEY",
    "secret",
    "apple",
    "admin core mdm",
    "paired_rotation",
)
add("MDM_PUSH_TOPIC", "identifier", "apple", "admin core", "apns_activation")
add(
    "IOS_COMPLIANCE_ACTIVE_KEY",
    "identifier",
    "apple",
    "core",
    "compliance_rotation",
    ("IOS_COMPLIANCE_KEYS",),
)
add("IOS_COMPLIANCE_KEYS", "secret", "apple", "core", "compliance_rotation")
add(
    "RELAY_CA_CERT_FILE RELAY_CA_KEY_FILE RELAY_STORAGE_KEYRING_FILE RELAY_ISSUER_DIRECTORY RELAY_STORAGE_DIRECTORY RELAY_AUTH_DIRECTORY BACKUP_RELAY_CA_CERT_FILE BACKUP_RELAY_CA_KEY_FILE BACKUP_RELAY_KEYRING_FILE",
    "path",
    "certificates",
    "core",
    "relay_recovery",
)
# These are host-side Compose inputs for the relay project, not container
# environment values; the Relay container itself carries DATABASE_URL.
add(
    "RELAY_DATABASE_URL",
    "secret",
    "database",
    "deployment",
    "database_rotation",
    ("POSTGRES_PASSWORD",),
)
add("RELAY_PUBLIC_IP", "hostname", "network", "deployment", "deployment")
add("RELAY_TLS_DIRECTORY", "path", "certificates", "deployment", "tls_renewal")
add("CA_CERT_PATH CA_KEY_PATH", "path", "certificates", "core", "ca_recovery")
add("CA_CERT_PEM CA_KEY_PEM", "secret", "certificates", "core", "ca_recovery")
add(
    "MDM_PROFILE_SIGN_CERT_PATH MDM_PROFILE_SIGN_KEY_PATH",
    "path",
    "certificates",
    "core",
    "tls_renewal",
)
add("MDM_PROFILE_SIGNING_REQUIRED", "boolean", "certificates", "core", "compose")
add("LETSENCRYPT_LIVE_DIR", "path", "certificates", "cert-init", "tls_renewal")

add("R2_BUCKET_NAME", "identifier", "backups", "admin backup", "r2_replace")
add("R2_ENDPOINT", "url", "backups", "admin backup", "r2_replace")
add(
    "R2_ACCESS_KEY_ID R2_SECRET_ACCESS_KEY",
    "secret",
    "backups",
    "admin backup",
    "r2_replace",
)
add("R2_PROVIDER", "identifier", "backups", "backup", "r2_replace")
add("R2_FORCE_PATH_STYLE", "boolean", "backups", "backup", "r2_replace")
add("POSTGRES_HOST", "hostname", "backups", "backup", "compose")
add("POSTGRES_PORT", "integer", "backups", "backup", "network_change")
add("BACKUP_R2_PREFIX", "path", "backups", "backup", "r2_replace")
add("BACKUP_AGE_RECIPIENT", "presence", "backups", "backup", "backup_key_rotation")
add(
    "BACKUP_SIGNING_KEY_HOST_FILE BACKUP_SIGNING_PUBLIC_KEY_HOST_FILE BACKUP_SIGNING_KEY_FILE BACKUP_SIGNING_PUBLIC_KEY_FILE",
    "path",
    "backups",
    "backup",
    "backup_key_rotation",
)
add("BACKUP_PING_URL", "secret", "backups", "backup", "provider_replace")
add("BACKUP_RECOVERY_OUTPUT_DIR", "path", "backups", "backup", "disaster_recovery")
add(
    "BACKUP_STATE_DIR BACKUP_LAST_SUCCESS_FILE BACKUP_ENV_FILE BACKUP_FCM_FILE BACKUP_CA_CERT_FILE BACKUP_CA_KEY_FILE",
    "path",
    "backups",
    "backup",
    "compose",
)
add(
    "VIDI_RELEASE VIDI_IMAGE_TAG DAY2_ENV_FILE",
    "presence",
    "release",
    "deployment",
    "release",
)
add("RUNNER_HEALTH_AUTH_KEY", "secret", "runners", "core", "paired_rotation")
add("RUNNER_HEALTH_EXPECTED_HOSTS", "string", "runners", "core", "restart")
add("CLOUDINARY_CLOUD_NAME", "identifier", "cloudinary", "admin", "provider_replace")
add(
    "CLOUDINARY_API_KEY CLOUDINARY_API_SECRET",
    "secret",
    "cloudinary",
    "admin",
    "provider_replace",
)
add("GEMINI_API_KEY", "secret", "media", "admin", "provider_replace")
add("MEDIA_CATEGORY_MODEL", "identifier", "media", "admin")
add("MEDIA_CATEGORY_RPM", "integer", "media", "admin")
add("MEDIA_CATEGORY_SEARCH_MODEL", "identifier", "media", "admin")
add("MEDIA_CATEGORY_SEARCH_BELOW", "integer", "media", "admin")
add("MEDIA_CATEGORY_SEARCHES_PER_DAY", "integer", "media", "admin")


DEFAULTS = {
    "ADMIN_DB_POOL_SIZE": {"admin": "5"},
    "ADMIN_DB_MAX_OVERFLOW": {"admin": "5"},
    "CORE_DB_MAX_CONNS": {"core": "12"},
    "CORE_NANOMDM_DB_MAX_CONNS": {"core": "2"},
    "DNS_DB_MAX_CONNS": {"dns": "5"},
    "NANOMDM_DB_MAX_CONNS": {"mdm": "8"},
    "ACCESS_TOKEN_EXPIRE_MINUTES": {"admin": "10080"},
    "ALGORITHM": {"admin": "HS256"},
    "DNS_DOMAIN": {"admin": "localhost:8053"},
    "EXPECTED_COUNTRY": {"admin": "TR"},
    "RP_ID": {"admin": "panel.example.com"},
    "RP_NAME": {"admin": "Vidi"},
    "RP_ORIGIN": {"admin": "https://panel.example.com"},
    "CORS_ORIGINS": {
        "admin": "https://vidi.example.com,https://panel.example.com",
        "core": "https://vidi.example.com,https://panel.example.com",
    },
    "FCM_CREDENTIALS_PATH": {"admin": "/app/secrets/fcm_credentials.json"},
    "CORE_API_URL": {"admin": "http://core:8002"},
    "ADMIN_INTERNAL_URL": {"core": "http://admin:8000"},
    "RELAY_MONITOR_URL": {"admin": "http://relay:8090", "core": "http://relay:8090"},
    "ANDROID_PACKAGE_NAME": {"admin": "dev.ilgax.vidi"},
    "DNS_PLUGIN_URL": {"admin": "http://dns:8053"},
    "BACKEND_URL": {"dns": "http://backend:8000"},
    "DNS_UPSTREAM": {"dns": "https://1.1.1.1/dns-query"},
    "LISTEN_ADDR": {"dns": ":8053"},
    "PORT": {"core": "8002"},
    "DNS_RATE_LIMIT_RATE": {"dns": "10"},
    "DNS_RATE_LIMIT_BURST": {"dns": "60"},
    "DNS_V2_PREDB_RATE_LIMIT_RATE": {"dns": "500"},
    "DNS_V2_PREDB_RATE_LIMIT_BURST": {"dns": "2000"},
    "DNS_PREAUTH_RATE_LIMIT_RATE": {"dns": "2"},
    "DNS_PREAUTH_RATE_LIMIT_BURST": {"dns": "20"},
    "MAX_WS_CONNS_PER_TEACHER": {"core": "5"},
    "SENTRY_ENVIRONMENT": {"admin": "development"},
    "SENTRY_TRACES_SAMPLE_RATE": {"admin": "0.1", "core": "0.1", "dns": "0.1"},
    "NANOMDM_API_URL": {"admin": "http://mdm:9000", "core": "http://mdm:9000"},
    "MDM_SERVER_URL": {"admin": "https://mdm.example.com"},
}

# These are rules, not inferred effective values. The executor separately inspects
# the running container environment; the shipped Compose file may have changed.
OVERRIDES = {
    "CA_CERT_PATH": {"core": "fixed"},
    "CA_KEY_PATH": {"core": "fixed"},
    "MDM_PROFILE_SIGN_CERT_PATH": {"core": "fixed"},
    "MDM_PROFILE_SIGN_KEY_PATH": {"core": "fixed"},
    "MDM_PROFILE_SIGNING_REQUIRED": {"core": "fixed"},
    "NANOMDM_API_URL": {"core": "fixed"},
    "NANOMDM_DATABASE_URL": {"core": "derived"},
    "BACKEND_URL": {"dns": "fixed"},
    "CATEGORY_INDEX_PATH": {"dns": "fixed"},
    "WS_ALLOWED_ORIGINS": {"core": "fallback"},
    "FIX_ISSUE_PUBLIC_BASE": {"core": "fallback"},
    "MDM_SERVER_URL": {"core": "fallback"},
    "PLAY_INTEGRITY_REQUIRED": {"core": "fallback"},
    "PGHOST": {"mdm": "fixed", "mdm-init": "fixed"},
    "PGUSER": {"mdm": "derived", "mdm-init": "derived"},
    "PGPASSWORD": {"mdm": "derived", "mdm-init": "derived"},
    "PGDATABASE": {"mdm": "derived"},
    "POSTGRES_HOST": {"backup": "fixed"},
    "BACKUP_SIGNING_KEY_FILE": {"backup": "fixed"},
    "BACKUP_SIGNING_PUBLIC_KEY_FILE": {"backup": "fixed"},
    "BACKUP_RECOVERY_OUTPUT_DIR": {"backup": "fixed"},
    "LETSENCRYPT_LIVE_DIR": {"cert-init": "fallback"},
}
for _key, _setting in list(CATALOG.items()):
    CATALOG[_key] = replace(
        _setting, defaults=DEFAULTS.get(_key, {}), overrides=OVERRIDES.get(_key, {})
    )

# Only fixed container destinations are inspected. Arbitrary configured host paths
# and Docker credential files are never opened by the inventory operation.
ASSETS = {
    "firebase_account": (
        "firebase",
        "firebase_replace",
        {
            "admin": "/app/secrets/fcm_credentials.json",
            "core": "/app/secrets/fcm_credentials.json",
        },
    ),
    "device_ca_public": (
        "certificates",
        "ca_recovery",
        {
            "core": "/app/certs/vidi_ca.crt",
            "mdm": "/app/certs/vidi_ca.crt",
            "proxy": "/etc/nginx/certs/vidi_ca.crt",
        },
    ),
    "device_ca_private": (
        "certificates",
        "ca_recovery",
        {"core": "/app/certs/vidi_ca.key"},
    ),
    "profile_signer": ("certificates", "tls_renewal", {"core": "/app/profile-signer"}),
    "proxy_tls": (
        "certificates",
        "tls_renewal",
        {"proxy": "/etc/nginx/tls", "cert-init": "/etc/nginx/tls"},
    ),
    "acme_store": ("certificates", "tls_renewal", {"cert-init": "/etc/letsencrypt"}),
    "backup_signing_private": (
        "backups",
        "backup_key_rotation",
        {"backup": "/secrets/backup-signing.key"},
    ),
    "backup_signing_public": (
        "backups",
        "backup_key_rotation",
        {"backup": "/secrets/backup-signing.pub"},
    ),
}
