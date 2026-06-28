from pathlib import Path


COMPOSE_FILE = Path(__file__).resolve().parents[3] / "docker-compose.yml"


def test_ca_private_key_is_mounted_only_into_core():
    compose = COMPOSE_FILE.read_text(encoding="utf-8")

    assert compose.count("./certs/vidi_ca.key:") == 1
    assert "./certs:/app/certs" not in compose
    assert "./certs:/etc/nginx/certs" not in compose
    assert "./certs/vidi_ca.crt:/app/certs/vidi_ca.crt:ro" in compose
    assert "./certs/vidi_ca.crt:/etc/nginx/certs/vidi_ca.crt:ro" in compose
