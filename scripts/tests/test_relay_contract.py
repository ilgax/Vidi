"""Deployment and isolation contracts for the blocked Relay groundwork."""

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
        self.assertLessEqual(int(relay["mem_limit"]), 64 * 1024 * 1024)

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
            self.assertNotIn("RELAY_ENABLED", content, name)

    def test_protocol_library_is_pinned_and_no_handwritten_framing(self):
        module = (ROOT / "services/relay/go.mod").read_text()
        self.assertIn("github.com/quic-go/masque-go v0.4.0", module)
        self.assertIn("github.com/quic-go/quic-go v0.60.0", module)
        for path in (ROOT / "services/relay").rglob("*.go"):
            if path.name.endswith("_test.go"):
                continue
            content = path.read_text()
            self.assertNotIn("net.Dial", content)
            self.assertNotIn("ReceiveDatagram", content)
            self.assertNotIn("ParseCapsule", content)


if __name__ == "__main__":
    unittest.main()
