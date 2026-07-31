from __future__ import annotations

import base64
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch
import xml.etree.ElementTree as ET

from android.ci.prepare_google_services import (
    ci_placeholder_config,
    decode_config,
    main,
    validate_config,
)


def valid_config(package_name: str = "dev.ilgax.vidi") -> bytes:
    return json.dumps(
        {
            "project_info": {"project_number": "123", "project_id": "vidi-test"},
            "client": [
                {
                    "client_info": {
                        "mobilesdk_app_id": "1:123:android:test",
                        "android_client_info": {"package_name": package_name},
                    },
                    "api_key": [{"current_key": "test-key"}],
                }
            ],
            "configuration_version": "1",
        }
    ).encode()


class PrepareGoogleServicesTest(unittest.TestCase):
    def test_android_identity_matches_firebase_registration(self) -> None:
        android_dir = Path(__file__).resolve().parents[1]
        gradle = (android_dir / "app" / "build.gradle.kts").read_text(encoding="utf-8")
        self.assertIn('applicationId = "dev.ilgax.vidi"', gradle)

        manifest = ET.parse(
            android_dir / "app" / "src" / "main" / "AndroidManifest.xml"
        )
        application = manifest.getroot().find("./application")
        self.assertIsNotNone(application)
        self.assertEqual(
            "@string/app_name",
            application.get("{http://schemas.android.com/apk/res/android}label"),
        )

        resource_dir = android_dir / "app" / "src" / "main" / "res"
        default_strings = ET.parse(resource_dir / "values" / "strings.xml").getroot()
        default_app_name = default_strings.find("./string[@name='app_name']")
        self.assertIsNotNone(default_app_name)
        self.assertEqual("Vidi", default_app_name.text)

        localized_strings = sorted(resource_dir.glob("values*/strings.xml"))
        self.assertTrue(localized_strings)
        for strings_path in localized_strings:
            root = ET.parse(strings_path).getroot()
            app_name = root.find("./string[@name='app_name']")
            if app_name is not None:
                self.assertEqual("Vidi", app_name.text, strings_path)

    def test_accepts_complete_vidi_client(self) -> None:
        raw = valid_config()
        encoded = base64.b64encode(raw).decode()
        self.assertEqual(raw, decode_config(f"\n{encoded}\n"))
        validate_config(raw)

    def test_rejects_wrong_android_package(self) -> None:
        with self.assertRaisesRegex(ValueError, "dev.ilgax.vidi"):
            validate_config(valid_config("com.example.wrong"))

    def test_rejects_invalid_base64(self) -> None:
        with self.assertRaisesRegex(ValueError, "not valid Base64"):
            decode_config("not-base64!")

    def test_ci_placeholder_is_a_valid_vidi_config(self) -> None:
        validate_config(ci_placeholder_config())

    def test_main_requires_secret_without_placeholder_flag(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "google-services.json"
            with (
                patch.dict(os.environ, {}, clear=True),
                patch.object(sys, "argv", ["prepare_google_services.py", str(output)]),
            ):
                self.assertEqual(1, main())
            self.assertFalse(output.exists())

    def test_main_writes_placeholder_only_when_allowed(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "google-services.json"
            with (
                patch.dict(os.environ, {}, clear=True),
                patch.object(
                    sys,
                    "argv",
                    ["prepare_google_services.py", str(output), "--allow-placeholder"],
                ),
            ):
                self.assertEqual(0, main())
            validate_config(output.read_bytes())


if __name__ == "__main__":
    unittest.main()
