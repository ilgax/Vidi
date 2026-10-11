"""Deployment and isolation contracts for the always-running H3 Relay."""

import json
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
OBSOLETE_GATES = ("RELAY_PROFILE_DELIVERY_ENABLED", "RELAY_ENABLED")
# Values the base file requires for unrelated services.
BASE_REQUIRED = {
    "NANOMDM_READER_PASSWORD": "fixture",
    "NANOMDM_POSTGRES_PASSWORD": "fixture",
    "DNS_PROXY_AUTH_KEY": "fixture",
    "DAY2_ENV_FILE": "/dev/null",
}


def compose_environment(values):
    import os

    relay = ("RELAY_DATABASE_URL", "RELAY_PUBLIC_IP", "RELAY_TLS_DIRECTORY", "RELAY_AUTH_DIRECTORY")
    inherited = {key: value for key, value in os.environ.items() if key not in relay}
    return {**inherited, **BASE_REQUIRED, **values}


def base_compose_config(values):
    result = subprocess.run(
        ["docker", "compose", "-f", "docker-compose.yml", "config", "--format", "json"],
        cwd=ROOT,
        check=True,
        capture_output=True,
        text=True,
        env=compose_environment(values),
    )
    return json.loads(result.stdout)


class RelayDeploymentContract(unittest.TestCase):
    def test_no_obsolete_relay_rollout_switches_remain(self):
        """The only Relay policy controls are fleet_enabled and runtime_override."""
        excluded = {".git", "node_modules", "__pycache__", ".pytest_cache", "dist"}
        suffixes = {
            ".go", ".py", ".ts", ".vue", ".md", ".yml", ".yaml", ".sh", ".sql",
            ".json", ".conf", ".env", ".example", ".txt",
        }
        offenders = []
        for path in ROOT.rglob("*"):
            if not path.is_file() or path.suffix not in suffixes:
                continue
            if path.resolve() == Path(__file__).resolve():
                continue
            if any(part in excluded for part in path.parts):
                continue
            content = path.read_text(errors="ignore")
            for gate in OBSOLETE_GATES:
                if gate in content:
                    offenders.append(f"{path.relative_to(ROOT)}: {gate}")
        self.assertEqual(offenders, [], "obsolete Relay rollout switches remain")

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
        compose = (ROOT / "docker-compose.yml").read_text()
        self.assertNotIn("relay.umitylmz.com", compose)
        self.assertFalse((ROOT / "deploy/relay.compose.yml").exists())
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

    def test_direct_h3_topology_and_normal_production_service(self):
        config = base_compose_config(
            {
                "VIDI_IMAGE_TAG": "1.5.2",
                "RELAY_DATABASE_URL": "postgres://fixture/relay",
                "RELAY_PUBLIC_IP": "192.0.2.10",
                "RELAY_TLS_DIRECTORY": "/tmp/relay-tls",
                "RELAY_AUTH_DIRECTORY": "/tmp/relay-auth",
            }
        )
        relay = config["services"]["relay"]
        # No opt-in Compose profile and no rollout environment switch remain.
        self.assertNotIn("profiles", relay)
        self.assertNotIn("RELAY_ENABLED", relay["environment"])
        self.assertEqual(
            relay["environment"],
            {
                "DATABASE_URL": "postgres://fixture/relay",
                "RELAY_STATE_DIRECTORY": "/var/lib/vidi-relay",
            },
        )
        public = [p for p in relay["ports"] if p["host_ip"] != "127.0.0.1"]
        self.assertEqual(len(public), 1)
        self.assertEqual(public[0]["host_ip"], "192.0.2.10")
        self.assertEqual(public[0]["protocol"], "udp")
        self.assertEqual(public[0]["published"], "443")
        self.assertEqual(public[0]["target"], 8443)
        mounts = {volume["target"]: volume for volume in relay["volumes"]}
        self.assertEqual(
            set(mounts), {"/run/relay-tls", "/run/relay-auth", "/var/lib/vidi-relay"}
        )
        # Writable state holds only last known good snapshots, never key material.
        self.assertEqual(mounts["/var/lib/vidi-relay"]["type"], "volume")
        self.assertEqual(mounts["/var/lib/vidi-relay"]["source"], "relay_state")
        for target, source in (
            ("/run/relay-tls", "/tmp/relay-tls"),
            ("/run/relay-auth", "/tmp/relay-auth"),
        ):
            self.assertEqual(mounts[target]["type"], "bind")
            self.assertEqual(mounts[target]["source"], source)
            self.assertTrue(mounts[target]["read_only"])
        self.assertEqual(relay["image"], "ghcr.io/ilgax/vidi-relay:1.5.2")
        self.assertEqual(relay["container_name"], "relay")
        self.assertEqual(relay["user"], "65532:65532")
        self.assertTrue(relay["read_only"])
        self.assertEqual(relay["cap_drop"], ["ALL"])
        self.assertEqual(relay["security_opt"], ["no-new-privileges:true"])
        # Relay reaches only PostgreSQL; never the nginx/backend networks.
        self.assertEqual(set(relay["networks"]), {"data"})
        self.assertEqual(config["networks"]["data"]["name"], "vidi-data")
        self.assertEqual(relay["depends_on"]["postgres"]["condition"], "service_healthy")
        self.assertEqual(relay["healthcheck"]["test"], ["CMD", "/relay", "--healthcheck"])
        # The proxy keeps TCP/443 only; UDP/443 belongs to the Relay listener.
        proxy_ports = config["services"]["proxy"]["ports"]
        self.assertTrue(all(port["protocol"] == "tcp" for port in proxy_ports))
        # The issuing key and storage keyring are never mounted into Relay.
        self.assertNotIn("relay-issuer", json.dumps(relay))
        self.assertNotIn("relay-storage", json.dumps(relay))
        auth = (ROOT / "services/relay/internal/dataplane/auth.go").read_text()
        # The fail-closed test double still exists, but production never selects it.
        self.assertIn("UnconfiguredAuthenticator", auth)
        self.assertIn("fail-closed test double", auth)
        service = (ROOT / "services/relay/cmd/relay/main.go").read_text()
        self.assertNotIn("RELAY_ENABLED", service)
        self.assertIn("productionAuth", service)
        profile = (ROOT / "services/core/internal/relayconfig/profile.go").read_text()
        self.assertNotIn('"HTTP2RelayURL"', profile)
        self.assertNotIn('"AdditionalHTTPHeaderFields"', profile)
        self.assertIn('"PayloadCertificateUUID"', profile)
        self.assertIn('"com.apple.security.pkcs12"', profile)
        mtls = (ROOT / "services/relay/internal/dataplane/mtls.go").read_text()
        self.assertIn("tls.RequireAndVerifyClientCert", mtls)
        self.assertIn("AuthorizationMaxAge", mtls)

    def test_legacy_env_keys_are_harmless_during_upgrade(self):
        # A production .env upgraded from a previous release may still contain the
        # removed switches. They must not be required or fatal anywhere.
        config = base_compose_config(
            {
                "VIDI_IMAGE_TAG": "1.5.2",
                "RELAY_DATABASE_URL": "postgres://fixture/relay",
                "RELAY_PUBLIC_IP": "192.0.2.10",
                "RELAY_TLS_DIRECTORY": "/tmp/relay-tls",
                "RELAY_AUTH_DIRECTORY": "/tmp/relay-auth",
                **{gate: "true" for gate in OBSOLETE_GATES},
            }
        )
        self.assertNotIn("RELAY_ENABLED", config["services"]["relay"]["environment"])

    def test_unconfigured_relay_keeps_the_base_compose_file_usable(self):
        # Development, CI and backup tooling parse the base file without Relay
        # infrastructure; deploy.sh refuses these inert fallbacks instead.
        relay = base_compose_config({})["services"]["relay"]
        self.assertEqual(relay["environment"]["DATABASE_URL"], "")
        listener = [p for p in relay["ports"] if p["protocol"] == "udp"]
        self.assertEqual(listener[0]["host_ip"], "127.0.0.1")
        self.assertTrue(all(volume["type"] == "volume" for volume in relay["volumes"]))
        development = subprocess.run(
            [
                "docker", "compose", "-f", "docker-compose.yml",
                "-f", "docker-compose.dev.yml", "config", "--services",
            ],
            cwd=ROOT,
            check=True,
            capture_output=True,
            text=True,
            env=compose_environment({}),
        )
        self.assertNotIn("relay", development.stdout.split())

    def test_deploy_refuses_unconfigured_relay_infrastructure(self):
        import tempfile

        deploy = (ROOT / "deploy/production/deploy.sh").read_text()
        functions = deploy.split("compose() {", 1)[1].split("# Foreground one-shot", 1)[0]
        script = "compose() {" + functions + "\nrequire_relay_configuration\n"
        configured = {
            "RELAY_DATABASE_URL": "postgres://fixture/relay",
            "RELAY_PUBLIC_IP": "192.0.2.10",
            "RELAY_TLS_DIRECTORY": "/tmp/relay-tls",
            "RELAY_AUTH_DIRECTORY": "/tmp/relay-auth",
        }
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / "docker-compose.yml").write_bytes((ROOT / "docker-compose.yml").read_bytes())
            accepted = subprocess.run(
                ["bash", "-c", script], cwd=root, check=False, capture_output=True,
                text=True, env=compose_environment(configured),
            )
            self.assertEqual(accepted.returncode, 0, accepted.stderr)
            for name in configured:
                partial = {key: value for key, value in configured.items() if key != name}
                refused = subprocess.run(
                    ["bash", "-c", script], cwd=root, check=False, capture_output=True,
                    text=True, env=compose_environment(partial),
                )
                self.assertNotEqual(refused.returncode, 0, name)
                self.assertIn("Missing Relay configuration: " + name, refused.stderr)
                # Only variable names are reported, never resolved values.
                self.assertNotIn("postgres://fixture/relay", refused.stderr)

    def test_legacy_relay_compose_loads_the_deployment_env_explicitly(self):
        # Rollback targets predating the merge run Relay from deploy/.
        deploy = (ROOT / "deploy/production/deploy.sh").read_text()
        self.assertIn(
            "docker compose --env-file .env -f deploy/relay.compose.yml", deploy
        )
        # Functional regression: Compose resolves .env from the first -f file's
        # directory, so a relay file under deploy/ must be paired with an
        # explicit --env-file or the deployment-root .env is never read.
        import tempfile

        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / "deploy").mkdir()
            (root / ".env").write_text("RELAY_DATABASE_URL=postgres://fixture/relay\n")
            (root / "deploy/relay.compose.yml").write_text(
                "name: relay-fixture\nservices:\n  relay:\n    image: busybox\n"
                "    environment:\n      DATABASE_URL: ${RELAY_DATABASE_URL:?missing}\n"
            )
            implicit = subprocess.run(
                ["docker", "compose", "-f", "deploy/relay.compose.yml", "config", "--quiet"],
                cwd=root,
                check=False,
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(implicit.returncode, 0)
            explicit = subprocess.run(
                [
                    "docker",
                    "compose",
                    "--env-file",
                    ".env",
                    "-f",
                    "deploy/relay.compose.yml",
                    "config",
                    "--quiet",
                ],
                cwd=root,
                check=False,
                capture_output=True,
                text=True,
            )
            self.assertEqual(explicit.returncode, 0, explicit.stderr)

    def test_relay_is_started_by_normal_production_deployment(self):
        deploy = (ROOT / "deploy/production/deploy.sh").read_text()
        self.assertIn("base) compose \"$@\" ;;", deploy)
        self.assertIn("require_relay_configuration\n", deploy)
        self.assertIn('if [[ "$relay_layout" != base ]]', deploy)
        self.assertIn("relay_compose pull relay", deploy)
        self.assertIn("relay_compose up -d --no-deps --force-recreate --wait", deploy)
        self.assertIn("relay_compose logs", deploy)
        self.assertNotIn("--profile relay-canary", deploy)
        # Normal deployment never depends on the unbundled control overlay.
        self.assertNotIn("relay-control.compose.yml", deploy)
        bundle = (ROOT / "deploy/production/release-bundle.py").read_text()
        self.assertIn('LEGACY_FILES = ("deploy/relay.compose.yml",)', bundle)
        self.assertIn('"deploy/sync-relay-certificates.sh"', bundle)
        self.assertIn('"deploy/relay-tls-generation.sh"', bundle)
        self.assertNotIn("relay-control.compose.yml", bundle)

    def test_rollback_removes_relay_only_for_a_pre_relay_release(self):
        deploy = (ROOT / "deploy/production/deploy.sh").read_text()
        self.assertIn("detect_relay_layout()", deploy)
        self.assertIn("relay_layout=legacy", deploy)
        self.assertIn("relay_layout=none", deploy)
        self.assertIn("remove_unmanaged_relay()", deploy)
        self.assertIn('if [[ "$relay_layout" != none ]]', deploy)
        # A container from the other layout's project is replaced, not reused.
        adopt = deploy.split("adopt_relay_container() {", 1)[1].split("\n}\n", 1)[0]
        self.assertIn("base) expected=vidi ;;", adopt)
        self.assertIn("legacy) expected=vidi-relay ;;", adopt)
        self.assertIn("remove_unmanaged_relay", adopt)
        # Removing an unmanaged Relay container must not touch its data.
        remove = deploy.split("remove_unmanaged_relay()", 1)[1].split("}", 1)[0]
        self.assertIn("docker rm -f relay", remove)
        self.assertNotIn("volume", remove)
        self.assertNotIn("rm -rf", remove)

    def test_fleet_enabled_seed_remains_disabled(self):
        seed = (
            ROOT / "services/admin/alembic/versions/f8b9c0d1e2f3_ios_relay.sql"
        ).read_text()
        self.assertIn('"fleet_enabled":false', seed)
        for path in (ROOT / "services/admin/alembic/versions").glob("*.py"):
            self.assertNotRegex(
                path.read_text(),
                r'fleet_enabled["\']?\s*[:=]\s*true',
                str(path),
            )

    def test_relay_certificate_renewal_is_isolated_from_proxy(self):
        hook = (ROOT / "deploy/certbot-renewal-hook.sh").read_text()
        relay = (ROOT / "deploy/sync-relay-certificates.sh").read_text()
        generation = (ROOT / "deploy/relay-tls-generation.sh").read_text()
        proxy = (ROOT / "deploy/sync-proxy-certificates.sh").read_text()
        self.assertIn("sync-relay-certificates.sh", hook)
        self.assertIn("sync-proxy-certificates.sh", hook)
        self.assertIn('basename "$lineage"', hook)
        self.assertIn('/etc/vidi/relay/tls', relay)
        self.assertIn("install -o 65532 -g 65532 -m 0440", generation)
        # Exact hostname verification rejects lookalike SANs.
        self.assertIn('-verify_hostname "$relay_domain"', relay)
        self.assertNotIn("DNS:$relay_domain", relay)
        self.assertIn("do not match", relay)
        self.assertIn("--healthcheck", relay)
        # Certbot live symlinks are canonicalized and confined to the lineage.
        self.assertIn("realpath -e", relay)
        self.assertIn("escapes the Certbot lineage", relay)
        # Pair activation is a single atomic pointer switch.
        self.assertIn("relay_tls_switch", relay)
        self.assertIn("mv -Tf", generation)
        self.assertNotIn("proxy_tls", relay)
        self.assertNotIn("cert-init", relay)
        self.assertNotIn("/etc/vidi/relay", proxy)
        self.assertNotIn("sync-relay-certificates.sh", proxy)

    def test_installed_certbot_hooks_are_upgraded_by_deployment(self):
        deploy = (ROOT / "deploy/production/deploy.sh").read_text()
        installer = (ROOT / "scripts/install-production-backup-runtime").read_text()
        helper = (ROOT / "scripts/vidi-install-backup-runtime").read_text()
        dockerfile = (ROOT / "scripts/Dockerfile").read_text()
        hook_installer = (ROOT / "scripts/install-certbot-hooks").read_text()
        self.assertIn("verify_certbot_hooks", deploy)
        self.assertIn("helper_supports_hooks", deploy)
        self.assertIn("install-certbot-hooks", installer)
        self.assertIn("install-certbot-hooks", helper)
        self.assertIn("install-certbot-hooks", dockerfile)
        self.assertIn("renewal-hooks", hook_installer)
        self.assertIn("certbot-renewal-$phase-hook.sh", hook_installer)
        self.assertIn("must run as root", hook_installer)

    def test_host_helper_tolerates_pre_relay_backup_images(self):
        helper = (ROOT / "scripts/vidi-install-backup-runtime").read_text()
        deploy = (ROOT / "deploy/production/deploy.sh").read_text()
        installer = (ROOT / "scripts/install-production-backup-runtime").read_text()
        # The two historical assets stay required; the Certbot hook asset is
        # probed so an older immutable image remains a valid rollback target.
        self.assertIn("install-certbot-hooks", helper)
        self.assertIn('rm -f "$tmp/install-certbot-hooks"', helper)
        self.assertIn("if ! docker cp", deploy)
        # A new image's own installer still fails closed when the asset is absent.
        self.assertIn('[[ -s "$hook_installer" ]]', installer)
        self.assertIn("Missing packaged Certbot hook installer", installer)
        # The host helper is replaced as late as practical in the installer.
        self.assertLess(
            installer.index("VIDI_ROOT=\"$root\" bash \"$hook_installer\""),
            installer.index("/usr/local/sbin/vidi-install-backup-runtime"),
        )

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
        self.assertIn('"docker-compose.yml"', bundle)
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
        # The dedicated role needs CONNECT on the application database too; a
        # hardened cluster that revoked PUBLIC CONNECT otherwise fails Relay
        # authorization refresh with SQLSTATE 42501.
        self.assertIn("GRANT CONNECT ON DATABASE", grants)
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
