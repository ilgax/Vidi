from __future__ import annotations

import base64
import json
import unittest

from android.ci.prepare_google_services import decode_config, validate_config


def valid_config(package_name: str = "com.vidi.android") -> bytes:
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
    def test_accepts_complete_vidi_client(self) -> None:
        raw = valid_config()
        encoded = base64.b64encode(raw).decode()
        self.assertEqual(raw, decode_config(f"\n{encoded}\n"))
        validate_config(raw)

    def test_rejects_wrong_android_package(self) -> None:
        with self.assertRaisesRegex(ValueError, "com.vidi.android"):
            validate_config(valid_config("com.example.wrong"))

    def test_rejects_invalid_base64(self) -> None:
        with self.assertRaisesRegex(ValueError, "not valid Base64"):
            decode_config("not-base64!")


if __name__ == "__main__":
    unittest.main()
