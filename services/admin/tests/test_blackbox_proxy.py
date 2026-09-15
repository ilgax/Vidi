"""Keep DNS attribution explicit and query/certificate material out of logs."""

import json
import re
from pathlib import Path

import pytest

CONFIG = (Path(__file__).resolve().parents[3] / "services/proxy/vidi.conf").read_text(
    encoding="utf-8"
)


def test_dns_access_log_excludes_queries_and_private_certificate_material():
    definition = CONFIG.split("log_format vidi_dns escape=json ", 1)[1].split(";", 1)[0]
    fields = json.loads("".join(re.findall(r"'([^']*)'", definition)))
    assert fields["method"] == "$request_method"
    assert fields["path"] == "$vidi_dns_safe_path"
    assert fields["request_id"] == "$request_id"
    assert fields["tls_client_verify"] == "$ssl_client_verify"
    assert not any(
        key in definition
        for key in ["$args", "$request_uri", "$ssl_client_cert", "$http_authorization"]
    )
    global_config = CONFIG.split("\nserver {", 1)[0]
    assert not re.search(r"^\s*access_log .*vidi_dns;", global_config, re.MULTILINE)
    assert not re.search(r"^\s*error_log /dev/null crit;", global_config, re.MULTILINE)
    assert fields["device_id"] == "$vidi_dns_device_id"
    assert fields["claimed_device_id"] == "$vidi_dns_url_device_id"
    assert "mtls_legacy $vidi_dns_legacy_device_id;" in CONFIG
    for server in CONFIG.split("\nserver {")[1:]:
        if "server_name ${DNS_PUBLIC_HOST};" in server:
            assert "    access_log /dev/stdout vidi_dns;" in server
            assert "    error_log /dev/null crit;" in server


@pytest.mark.parametrize(
    "subject,attributed",
    [
        ("SUCCESS:CN=12345678-1234-4234-8234-123456789abc", True),
        ("SUCCESS:CN=12345678-1234-4234-8234-123456789abc,O=Vidi", True),
        ("FAILED:CN=12345678-1234-4234-8234-123456789abc", False),
        ("NONE:CN=12345678-1234-4234-8234-123456789abc", False),
        ("SUCCESS:CN=------------------------------------", False),
    ],
)
def test_only_verified_complete_device_cn_is_attributed(subject, attributed):
    expression = re.search(r'"~([^"\n]+)" \$vidi_device_cn;', CONFIG)[1]
    expression = expression.replace("(?<vidi_device_cn>", "(?P<vidi_device_cn>")
    assert bool(re.search(expression, subject)) is attributed
