"""Deployment and isolation contracts for the H3 Relay with authentication-gated rollout."""

import json
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class RelayDeploymentContract(unittest.TestCase):
    def test_local_monitor_has_no_public_dataplane_or_backend_access(self):
        result = subprocess.run(
            [
                "docker",
                "compose",
                "-f",
                str(ROOT / "deploy/relay-audit.compose.yml"),
                "config",
                "--format",
                "json",
            ],
            check=True,
            capture_output=True,
            text=True,
        )
        config = json.loads(result.stdout)
        self.assertEqual(set(config["services"]), {"relay-audit"})
        relay = config["services"]["relay-audit"]
        self.assertEqual(relay["environment"], {"RELAY_ENABLED": "false"})
        self.assertEqual(len(relay["ports"]), 1)
        port = relay["ports"][0]
        self.assertEqual(port["host_ip"], "127.0.0.1")
        self.assertEqual(port["target"], 8090)
        self.assertEqual(port["protocol"], "tcp")
        self.assertNotIn("volumes", relay)
        self.assertNotIn("depends_on", relay)
        self.assertNotIn("network_mode", relay)
        self.assertNotIn("backend", relay["networks"])
        self.assertTrue(relay["read_only"])
        self.assertEqual(relay["user"], "65532:65532")
        self.assertEqual(relay["cap_drop"], ["ALL"])
        self.assertEqual(
            relay["healthcheck"]["test"], ["CMD", "/relay", "--healthcheck"]
        )
        self.assertLessEqual(relay["pids_limit"], 64)
        self.assertLessEqual(int(relay["mem_limit"]), 256 * 1024 * 1024)

    def test_bootstrap_and_proxy_do_not_advertise_relay(self):
        for name in [
            "services/core/internal/api/mdm_profile.go",
            "services/proxy/vidi.conf",
            "services/proxy/vidi.dev.conf",
            "docker-compose.yml",
            "docker-compose.dev.yml",
        ]:
            content = (ROOT / name).read_text()
            self.assertNotIn("com.apple.relay.managed", content, name)
            self.assertNotIn("relay.umitylmz.com", content, name)
            self.assertNotIn("relay.vidi.ilgax.dev", content, name)
            self.assertNotIn("RELAY_ENABLED", content, name)

    def test_canonical_relay_hostname_and_mandatory_vidi_roots(self):
        const = "https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/"
        config = (ROOT / "services/core/internal/relayconfig/config.go").read_text()
        self.assertIn(const, config)
        self.assertIn('"umitylmz.com"', config)
        self.assertIn('"vidi.ilgax.dev"', config)
        self.assertNotIn("relay.umitylmz.com", config)
        profile = (ROOT / "services/core/internal/relayconfig/profile.go").read_text()
        self.assertIn("IsMandatoryExclusion", profile)
        self.assertNotIn("relay.umitylmz.com", profile)
        api = (ROOT / "services/core/internal/api/ios_relay.go").read_text()
        self.assertIn("relayconfig.IsMandatoryExclusion", api)
        self.assertNotIn("relay.umitylmz.com", api)
        dataplane = (ROOT / "services/relay/internal/dataplane/server.go").read_text()
        self.assertIn(const, dataplane)
        self.assertNotIn("relay.umitylmz.com", dataplane)
        compose = (ROOT / "deploy/relay.compose.yml").read_text()
        self.assertIn("relay.vidi.ilgax.dev", compose)
        self.assertNotIn("relay.umitylmz.com", compose)
        doc = (ROOT / "docs/ios-network-relay.md").read_text()
        self.assertIn("relay.vidi.ilgax.dev", doc)
        self.assertIn("vidi.ilgax.dev", doc)
        self.assertNotIn("relay.umitylmz.com", doc)
        migration = (
            ROOT
            / "services/admin/alembic/versions/a2b3c4d5e6f7_ios_relay_canonical_endpoint.py"
        ).read_text()
        self.assertIn("https://relay.umitylmz.com/.well-known/masque/udp/", migration)
        self.assertIn("https://relay.vidi.ilgax.dev/.well-known/masque/udp/", migration)
        self.assertIn("value->>'endpoint' = :old_endpoint", migration)

    def test_direct_h3_topology_and_auth_gate(self):
        import os

        result = subprocess.run(
            [
                "docker",
                "compose",
                "-f",
                str(ROOT / "deploy/relay.compose.yml"),
                "--profile",
                "relay-canary",
                "config",
                "--format",
                "json",
            ],
            check=True,
            capture_output=True,
            text=True,
            env={
                **os.environ,
                "VIDI_IMAGE_TAG": "1.5.2",
                "RELAY_DATABASE_URL": "postgres://fixture/relay",
                "RELAY_PUBLIC_IP": "192.0.2.10",
                "RELAY_TLS_DIRECTORY": "/tmp/relay-tls",
                "RELAY_AUTH_DIRECTORY": "/tmp/relay-auth",
                "RELAY_ENABLED": "false",
            },
        )
        config = json.loads(result.stdout)
        relay = config["services"]["relay"]
        public = [p for p in relay["ports"] if p["host_ip"] != "127.0.0.1"]
        self.assertEqual(len(public), 1)
        self.assertEqual(public[0]["protocol"], "udp")
        self.assertEqual(public[0]["published"], "443")
        self.assertTrue(relay["volumes"][0]["read_only"])
        self.assertEqual(relay["environment"]["RELAY_ENABLED"], "false")
        self.assertEqual(relay["image"], "ghcr.io/ilgax/vidi-relay:1.5.2")
        self.assertIn("data", relay["networks"])
        self.assertEqual(config["networks"]["data"]["name"], "vidi-data")
        auth = (ROOT / "services/relay/internal/dataplane/auth.go").read_text()
        self.assertIn("UnconfiguredAuthenticator", auth)
        self.assertNotIn("Bearer", auth)
        profile = (ROOT / "services/core/internal/relayconfig/profile.go").read_text()
        self.assertNotIn('"HTTP2RelayURL"', profile)
        self.assertNotIn('"AdditionalHTTPHeaderFields"', profile)
        control = (ROOT / "deploy/relay-control.compose.yml").read_text()
        self.assertIn("RELAY_PROFILE_DELIVERY_ENABLED:-false", control)
        self.assertIn('"PayloadCertificateUUID"', profile)
        self.assertIn('"com.apple.security.pkcs12"', profile)
        mtls = (ROOT / "services/relay/internal/dataplane/mtls.go").read_text()
        self.assertIn("tls.RequireAndVerifyClientCert", mtls)
        self.assertIn("AuthorizationMaxAge", mtls)

    def test_tagged_release_publishes_relay_image_and_runtime_contracts(self):
        workflow = (ROOT / ".github/workflows/release.yml").read_text()
        verify_go = workflow.split("  verify-go:\n", 1)[1].split(
            "  verify-dashboard:\n", 1
        )[0]
        release_matrix = workflow.split("  release:\n", 1)[1].split(
            "    steps:\n", 1
        )[0]
        self.assertIn("working-directory: services/relay", verify_go)
        self.assertIn("go test ./...", verify_go)
        self.assertIn("go vet ./...", verify_go)
        self.assertIn(
            "- { name: relay, path: services/relay, context: . }", release_matrix
        )
        self.assertIn("docker/build-push-action@v7", workflow)
        self.assertIn("context: ${{ matrix.service.context }}", workflow)
        self.assertIn(
            "file: ${{ matrix.service.path }}/Dockerfile${{ matrix.service.dist && '.ci' || '' }}",
            workflow,
        )
        self.assertIn("push: true", workflow)
        self.assertIn("type=semver,pattern={{version}}", workflow)
        self.assertFalse((ROOT / ".github/workflows/release-relay.yml").exists())
        bundle = (ROOT / "deploy/production/release-bundle.py").read_text()
        self.assertIn('"deploy/relay.compose.yml"', bundle)
        self.assertIn('"deploy/relay-grants.sql"', bundle)

    def test_sensitive_storage_contract_is_shared(self):
        core = (ROOT / "services/core/internal/db/relay_commands.sql").read_text()
        migration = (
            ROOT
            / "services/admin/alembic/versions/f9c0d1e2f3a4_relay_identity.sql"
        ).read_text()
        self.assertIn(core, migration)
        self.assertIn("Relay InstallProfile requires encrypted storage", core)
        dockerfile = (ROOT / "services/mdm/Dockerfile").read_text()
        self.assertIn("COPY services/core/relaysecure", dockerfile)
        cleanup = (ROOT / "services/mdm/relay-storage.sql").read_text()
        self.assertIn("vidi-relay-sealed-v1", cleanup)
        self.assertIn("SECURITY DEFINER SET search_path=public,pg_temp", cleanup)
        grants = (ROOT / "deploy/relay-grants.sql").read_text()
        self.assertIn(
            "SELECT(device_id,authorized_generation,authorized_identity_id,authorized_fingerprint,authorized_not_after)",
            grants,
        )
        self.assertNotIn("material_ciphertext", grants)

    def test_protocol_library_is_pinned_and_no_handwritten_framing(self):
        module = (ROOT / "services/relay/go.mod").read_text()
        self.assertIn("github.com/quic-go/masque-go v0.4.0", module)
        self.assertIn("github.com/quic-go/quic-go v0.60.0", module)
        for path in (ROOT / "services/relay").rglob("*.go"):
            if path.name.endswith("_test.go"):
                continue
            content = path.read_text()
            self.assertNotIn("ReceiveDatagram", content)
            self.assertNotIn("ParseCapsule", content)


if __name__ == "__main__":
    unittest.main()
