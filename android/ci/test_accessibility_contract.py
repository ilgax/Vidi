"""Narrow manifest, disclosure, and Android-only Secure Lock contracts."""

import re
import unittest
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
MAIN = ROOT / "android/app/src/main"
ANDROID = "{http://schemas.android.com/apk/res/android}"


def code_without_comments(source: str) -> str:
    source = re.sub(r"/\*.*?\*/", "", source, flags=re.DOTALL)
    return re.sub(r"//[^\n]*", "", source)


class AccessibilityContractTest(unittest.TestCase):
    def test_metadata_requests_only_declared_capabilities(self):
        config = ET.parse(MAIN / "res/xml/vidi_accessibility_service.xml").getroot()
        expected = {
            "accessibilityEventTypes": "typeWindowStateChanged",
            "accessibilityFeedbackType": "feedbackGeneric",
            "notificationTimeout": "0",
            "canRetrieveWindowContent": "false",
            "canPerformGestures": "false",
            "canRequestFilterKeyEvents": "false",
            "isAccessibilityTool": "false",
            "description": "@string/accessibility_service_description",
        }
        self.assertEqual(
            {ANDROID + key: value for key, value in expected.items()}, config.attrib
        )

    def test_service_is_canonical_without_new_process_or_foreground_service(self):
        manifest = ET.parse(MAIN / "AndroidManifest.xml").getroot()
        service = next(
            s
            for s in manifest.findall("application/service")
            if s.get(ANDROID + "name") == ".worker.VidiAccessibilityService"
        )
        self.assertEqual(
            "android.permission.BIND_ACCESSIBILITY_SERVICE",
            service.get(ANDROID + "permission"),
        )
        self.assertEqual(
            "android.accessibilityservice.AccessibilityService",
            service.find("intent-filter/action").get(ANDROID + "name"),
        )
        self.assertEqual(
            "@xml/vidi_accessibility_service",
            service.find("meta-data").get(ANDROID + "resource"),
        )
        self.assertIsNone(service.get(ANDROID + "foregroundServiceType"))
        for element in manifest.iter():
            self.assertIsNone(element.get(ANDROID + "process"))

    def test_accessibility_service_is_direct_boot_aware(self):
        manifest = ET.parse(MAIN / "AndroidManifest.xml").getroot()
        service = next(
            s
            for s in manifest.findall("application/service")
            if s.get(ANDROID + "name") == ".worker.VidiAccessibilityService"
        )
        self.assertEqual("true", service.get(ANDROID + "directBootAware"))

    def test_feature_adds_no_prohibited_accessibility_capability(self):
        sources = "\n".join(
            code_without_comments(path.read_text())
            for path in (MAIN / "java").rglob("*.kt")
        )
        for prohibited in (
            "TYPE_WINDOWS_CHANGED",
            "GLOBAL_ACTION_LOCK_SCREEN",
            "AccessibilityNodeInfo",
            "rootInActiveWindow",
            "dispatchGesture",
            "takeScreenshot",
            "SecureLockService",
        ):
            self.assertNotIn(prohibited, sources)
        for path in (MAIN / "res").rglob("*.xml"):
            text = path.read_text()
            self.assertNotIn('canRetrieveWindowContent="true"', text)
            self.assertNotIn('canPerformGestures="true"', text)
            self.assertNotIn('canRequestFilterKeyEvents="true"', text)
        self.assertNotIn("android:process", (MAIN / "AndroidManifest.xml").read_text())

    def test_event_source_is_package_identity_only(self):
        source = (
            MAIN / "java/com/vidi/android/worker/VidiAccessibilityService.kt"
        ).read_text()
        self.assertEqual(
            {"eventType", "packageName"}, set(re.findall(r"event\.(\w+)", source))
        )
        self.assertIn(
            "event.eventType != AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED", source
        )

    def test_complete_disclosure_and_service_description_in_supported_locales(self):
        for locale in ("values", "values-en", "values-tr"):
            resources = ET.parse(MAIN / f"res/{locale}/accessibility.xml").getroot()
            strings = {s.get("name"): s.text for s in resources}
            self.assertEqual(5, len(strings))
            self.assertEqual(4, len(strings["accessibility_disclosure"].split(r"\n\n")))
            self.assertTrue(all(strings.values()))
        self.assertIn(
            "advertising", (MAIN / "res/values-en/accessibility.xml").read_text()
        )

    def test_disclosure_refusal_does_not_launch_settings_and_can_be_reopened(self):
        source = (MAIN / "java/com/vidi/android/ui/screens/StatusScreen.kt").read_text()
        disclosure = source[
            source.index("if (showAccessibilityDisclosure)") : source.index(
                "fun isDeviceAdminActive"
            )
        ]
        refusal = disclosure[disclosure.index("dismissButton =") :]
        self.assertNotIn("settingsIntent", refusal)
        self.assertIn("consented = true", disclosure)
        self.assertIn("showAccessibilityDisclosure = true", source)
        access = (
            MAIN / "java/com/vidi/android/worker/AccessibilityAccess.kt"
        ).read_text()
        self.assertIn(
            "if (consented) Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS) else null",
            access,
        )

    def test_direct_boot_does_not_touch_credential_state(self):
        receiver = (
            MAIN / "java/com/vidi/android/worker/BootCompletedReceiver.kt"
        ).read_text()
        locked_boot = receiver.split("Intent.ACTION_LOCKED_BOOT_COMPLETED")[1].split(
            "return"
        )[0]
        self.assertIn("SecureLockDirectBoot.onLockedBoot(context)", locked_boot)
        for prohibited in ("DeviceStore", "EnforcementRuntime", "WorkManager"):
            self.assertNotIn(prohibited, locked_boot)

        direct_boot = (
            MAIN / "java/com/vidi/android/worker/SecureLockDirectBoot.kt"
        ).read_text()
        self.assertIn("SecureLockMarkerStore(appContext).read()", direct_boot)
        self.assertIn("directBootSecureLockState", direct_boot)
        for prohibited in (
            "DeviceStore",
            "WorkManager",
            "ApiClient",
            "HeartbeatWorker",
            "ImageLoader",
        ):
            self.assertNotIn(prohibited, code_without_comments(direct_boot))

        marker = (MAIN / "java/com/vidi/android/worker/SecureLockMarker.kt").read_text()
        self.assertEqual(
            {"revision", "active", "override_revision", "enrollment_binding"}, set(re.findall(r'\.put\w+\("(\w+)"', marker))
        )

    def test_legacy_timed_lock_rollout_requires_zero_row_production_preflight(self):
        docs = " ".join(
            (ROOT / "docs/android-accessibility-secure-lock.md").read_text().split()
        )
        for fragment in (
            "platform = 'android'",
            "locked_until IS NOT NULL",
            "MUST return zero rows",
            "no automatic database migration",
            "no automatic startup cleanup",
            "iOS timed semantics are not modified",
        ):
            self.assertIn(fragment, docs)

        deployment = " ".join(
            (ROOT / "docs/production-deployment.md").read_text().split()
        )
        for fragment in (
            "Android Secure Lock rollout prerequisite",
            "platform = 'android'",
            "locked_until IS NOT NULL",
            "zero rows",
            "no automatic database migration",
        ):
            self.assertIn(fragment, deployment)

    def test_android_server_dashboard_health_fields_match(self):
        android = (
            MAIN / "java/com/vidi/android/worker/SecureLockHealth.kt"
        ).read_text()
        server = (ROOT / "services/core/internal/api/secure_lock.go").read_text()
        dashboard = (
            (ROOT / "dashboard/src/secureLock.ts").read_text().split("export type")[0]
        )
        android_fields = set(re.findall(r"val (\w+):", android))
        self.assertEqual(android_fields, set(re.findall(r'json:"(\w+)(?:,omitempty)?"', server)))
        self.assertEqual(
            android_fields, set(re.findall(r"^  (\w+)\??:", dashboard, re.MULTILINE))
        )


if __name__ == "__main__":
    unittest.main()
