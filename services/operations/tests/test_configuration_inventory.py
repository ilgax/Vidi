import ast
import json
import re
from pathlib import Path

import pytest
from vidi_ops.configuration import FIELDS, inventory, stage, validate_changes
from vidi_ops.configuration_catalog import ASSETS, CATALOG
from vidi_ops.configuration_observation import (
    catalog_inventory,
    inspect_template,
    observe_containers,
    parse_inspection,
    public_value,
)
from vidi_ops.contracts import canonical, sanitize

ROOT = Path(__file__).resolve().parents[3]


def test_catalog_covers_shipped_production_environment_readers():
    keys = set(
        re.findall(
            r"^([A-Z][A-Z0-9_]+)=",
            (ROOT / "docs/.env.example").read_text(encoding="utf-8"),
            re.MULTILINE,
        )
    )
    keys.update(
        re.findall(r"\$\{([A-Z][A-Z0-9_]+)", (ROOT / "docker-compose.yml").read_text())
    )
    settings = ast.parse((ROOT / "services/admin/app/config.py").read_text())
    settings_class = next(
        node
        for node in settings.body
        if isinstance(node, ast.ClassDef) and node.name == "Settings"
    )
    keys.update(
        node.target.id
        for node in settings_class.body
        if isinstance(node, ast.AnnAssign) and node.target.id.isupper()
    )
    for tree in (ROOT / "services/core", ROOT / "services/dns"):
        for path in tree.rglob("*.go"):
            if not path.name.endswith("_test.go"):
                keys.update(
                    re.findall(
                        r'(?:Getenv|LookupEnv|envOr|envFloat|envBool|envInt|profileSignerPath)\("([A-Z][A-Z0-9_]+)"',
                        path.read_text(encoding="utf-8"),
                    )
                )
    assert not keys - CATALOG.keys(), (
        f"Uncatalogued production inputs: {sorted(keys - CATALOG.keys())}"
    )
    assert set(FIELDS) <= CATALOG.keys()
    assert all(spec.owners and spec.workflow and spec.kind for spec in CATALOG.values())
    assert all(set(spec.dependencies) <= CATALOG.keys() for spec in CATALOG.values())


def test_developer_access_catalog_exposes_only_valid_public_signing_metadata():
    assert CATALOG["DEV_PORTAL_PASSPHRASE"].kind == "secret"
    assert public_value("secret", "private-canary") is None
    assert CATALOG["DEV_PORTAL_PATTERN"].kind == "secret"
    assert CATALOG["ANDROID_RELEASE_CERT_SHA256"].kind == "fingerprint"
    assert public_value("fingerprint", "AB:" * 31 + "AB") == "AB:" * 31 + "AB"
    assert public_value("fingerprint", "ab" * 32) == "ab" * 32
    assert public_value("fingerprint", "private-canary") is None
    assert public_value("fingerprint", "ab" * 31) is None


def test_canonical_domain_catalog_lists_only_direct_consumers():
    canonical = CATALOG["VIDI_DOMAIN"]

    assert canonical.kind == "hostname"
    assert canonical.workflow == "origin_change"
    assert canonical.owners == ("proxy",)
    assert "core" not in canonical.owners
    assert "cert-init" not in canonical.owners
    assert set(canonical.dependencies) == {
        "PANEL_DOMAIN",
        "CORS_ORIGINS",
        "WS_ALLOWED_ORIGINS",
        "FIX_ISSUE_PUBLIC_BASE",
        "LETSENCRYPT_LIVE_DIR",
    }
    # The production WebSocket default derives from both frontend domains.
    assert CATALOG["WS_ALLOWED_ORIGINS"].dependencies == (
        "VIDI_DOMAIN",
        "PANEL_DOMAIN",
    )


def test_inventory_masks_invalid_values_duplicates_interpolation_and_multiline(
    tmp_path,
):
    path = tmp_path / ".env"
    path.write_text(
        "SECRET_KEY=secret-canary\nADMIN_DB_POOL_SIZE=secret-canary\n"
        "CORE_DB_MAX_CONNS=12\nCORE_DB_MAX_CONNS=13\n"
        "SENTRY_ENVIRONMENT=${SECRET_KEY}\n"
        "FCM_CREDENTIALS_JSON='private-json\nDNS_DB_MAX_CONNS=44\n'\n"
        "export SCHOOL_TIMEZONE = 'Europe/Istanbul' # public\n"
        "UNRECOGNIZED_INPUT=hidden-canary\n"
    )
    data = inventory(path)
    serialized = canonical(sanitize(data))
    assert (
        "secret-canary" not in serialized
        and "hidden-canary" not in serialized
        and "private-json" not in serialized
    )
    rows = {row["key"]: row for row in data["catalog"]}
    assert rows["SECRET_KEY"]["file"] == {"status": "present"}
    assert rows["ADMIN_DB_POOL_SIZE"]["file"] == {"status": "invalid"}
    assert rows["CORE_DB_MAX_CONNS"]["file"] == {"status": "duplicate"}
    assert rows["SENTRY_ENVIRONMENT"]["file"] == {"status": "unresolved"}
    assert rows["DNS_DB_MAX_CONNS"]["file"] == {"status": "absent"}
    assert rows["SCHOOL_TIMEZONE"]["file"]["value"] == "Europe/Istanbul"
    assert data["settings"][0]["value"] is None
    assert data["unrecognized"] == ["UNRECOGNIZED_INPUT"]
    assert len(serialized) < 131072


def test_running_projection_distinguishes_changes_overrides_defaults_and_stopped_services():
    core = parse_inspection(
        "core",
        """{"kind":"state","running":true}
{"kind":"value","entry":"CORE_DB_MAX_CONNS=10"}
{"kind":"value","entry":"NANOMDM_API_URL=http://mdm:9000"}
{"kind":"presence","key":"SECRET_KEY","configured":true}
{"kind":"mount","target":"/app/secrets/fcm_credentials.json","type":"bind","writable":false}
""",
    )
    data = catalog_inventory(
        "CORE_DB_MAX_CONNS=12\nNANOMDM_API_URL=http://another:9000\nSECRET_KEY=private\n",
        FIELDS,
        {
            "core": core,
            "admin": parse_inspection("admin", '{"kind":"state","running":false}'),
        },
    )
    rows = {row["key"]: row for row in data["catalog"]}
    assert rows["CORE_DB_MAX_CONNS"]["running"] == [
        {"service": "core", "status": "set", "value": "10", "comparison": "different"}
    ]
    assert rows["NANOMDM_API_URL"]["running"][1]["comparison"] == "override"
    assert rows["SECRET_KEY"]["running"][1]["status"] == "present"
    assert rows["ACCESS_TOKEN_EXPIRE_MINUTES"]["defaults"] == {"admin": "10080"}
    assert rows["ACCESS_TOKEN_EXPIRE_MINUTES"]["running"][0]["status"] == "stopped"
    assert rows["VITE_FIREBASE_API_KEY"]["running"][0]["status"] == "not_runtime"
    assert data["assets"][0]["mounts"][1] == {
        "service": "core",
        "status": "mounted",
        "type": "bind",
        "writable": False,
    }
    assert "private" not in canonical(data["catalog"])


@pytest.mark.parametrize(
    "kind,value",
    [
        ("origin", "https://provider.test?key=private"),
        ("origins", "https://safe.test,https://user@unsafe.test"),
        ("decimal", "NaN"),
        ("integer", "\n123"),
        ("path", "/some/private/file"),
        ("secret", "anything"),
        ("timezone", "../private"),
        ("hostname", "https://unsafe.test"),
    ],
)
def test_public_projection_refuses_unsafe_or_hidden_values(kind, value):
    assert public_value(kind, value) is None


def test_public_projection_refuses_url_userinfo():
    # Assemble synthetic userinfo so secret scanners do not classify the fixture
    # as a saved provider credential. All public URL forms must reject it.
    for userinfo in ("fixture-user", "fixture-user:fixture-password"):
        value = "https://" + userinfo + "@provider.test"
        for kind in ("url", "origin", "origins"):
            assert public_value(kind, value) is None


def test_inspection_does_not_accept_raw_secrets_or_ambiguous_output():
    header = '{"kind":"state","running":true}\n'
    for entry in [
        '{"kind":"value","entry":"SECRET_KEY=private"}',
        '{"kind":"value","entry":"UNCATALOGUED=private"}',
        '{"kind":"value","entry":"ADMIN_DB_POOL_SIZE=5"}',
        '{"kind":"presence","key":"SECRET_KEY","configured":"private"}',
        '{"kind":"mount","target":"/arbitrary","type":"bind","writable":false}',
        '{"kind":"value","entry":"CORE_DB_MAX_CONNS=5"}\n' * 2,
    ]:
        with pytest.raises(ValueError):
            parse_inspection("core", header + entry)
    invalid = parse_inspection(
        "core", header + '{"kind":"value","entry":"CORE_DB_MAX_CONNS=private-canary"}'
    )
    assert "private-canary" not in canonical(invalid)
    assert invalid["values"]["CORE_DB_MAX_CONNS"]["status"] == "invalid"
    assert all(
        ".Source" not in inspect_template(service) for service in ("core", "backup")
    )
    assert len(ASSETS) == 8


def test_docker_lookup_failure_does_not_become_an_unset_setting():
    class Runner:
        def run(self, _arguments, **_kwargs):
            return 1, "raw-error-canary"

    observed = observe_containers(Runner(), lambda *args: list(args))
    assert all(row["status"] == "unavailable" for row in observed.values())
    assert "raw-error-canary" not in json.dumps(observed)


def test_new_runtime_controls_preserve_bounded_admission():
    good = {
        "SENTRY_TRACES_SAMPLE_RATE": "0",
        "DNS_RATE_LIMIT_RATE": "0.1",
        "ACCESS_TOKEN_EXPIRE_MINUTES": "10080",
        "MAX_WS_CONNS_PER_TEACHER": "6",
    }
    assert validate_changes(good) == good
    for changes in [
        {"SENTRY_TRACES_SAMPLE_RATE": "1.1"},
        {"DNS_RATE_LIMIT_RATE": "0"},
        {"MAX_WS_CONNS_PER_TEACHER": "999"},
        {"SENTRY_ENVIRONMENT": "bad/name"},
    ]:
        with pytest.raises(ValueError):
            validate_changes(changes)


def test_apply_replaces_exported_fields_without_touching_multiline_material(tmp_path):
    path = tmp_path / ".env"
    source = "FCM_CREDENTIALS_JSON='private\nADMIN_DB_POOL_SIZE=88\n'\nexport ADMIN_DB_POOL_SIZE = '5' # actual\n"
    path.write_text(source)
    previous = path.read_bytes()
    original, candidate = stage(path, {"ADMIN_DB_POOL_SIZE": "6"})
    assert original == previous
    assert candidate.decode() == source.replace(
        "export ADMIN_DB_POOL_SIZE = '5' # actual", "ADMIN_DB_POOL_SIZE=6"
    )
    for source in [
        "ADMIN_DB_POOL_SIZE=5\nexport ADMIN_DB_POOL_SIZE=6\n",
        "ADMIN_DB_POOL_SIZE=${POOL_SIZE}\n",
    ]:
        path.write_text(source)
        with pytest.raises(ValueError, match="Ambiguous"):
            stage(path, {"ADMIN_DB_POOL_SIZE": "7"})
        assert path.read_text() == source


def test_dns_v2_source_limits_have_nat_friendly_deployment_defaults():
    expected = {
        "DNS_V2_PREDB_RATE_LIMIT_RATE": "500",
        "DNS_V2_PREDB_RATE_LIMIT_BURST": "2000",
    }
    assert validate_changes(expected) == expected
    # The .env value is only a fallback; the dashboard server setting shares
    # the same default.
    dashboard = (ROOT / "services/admin/app/core/runtime_settings.py").read_text()
    source = (ROOT / "services/dns/url_credential.go").read_text()
    for key, value in expected.items():
        assert CATALOG[key].defaults == {"dns": value}
        assert CATALOG[key].owners == ("dns",)
        assert re.search(rf'"{key}": Spec\([^)]*\), {value}\.0, \("dns",\)', dashboard)
        assert f'envFloat("{key}", {value})' in source
    for key in expected:
        with pytest.raises(ValueError):
            validate_changes({key: "2"})
