import importlib.util
import tempfile
import unittest
import zipfile
from pathlib import Path

SCRIPT = Path(__file__).with_name("verify_16k_page_size.py")
SPEC = importlib.util.spec_from_file_location("verify_16k_page_size", SCRIPT)
assert SPEC is not None and SPEC.loader is not None
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class Verify16KPageSizeTest(unittest.TestCase):
    def test_native_library_detection_distinguishes_aab_entries(self):
        self.assertEqual(
            ["base/lib/arm64-v8a/libvidi.so"],
            MODULE.native_library_entries(
                [
                    "base/manifest/AndroidManifest.xml",
                    "base/lib/arm64-v8a/libvidi.so",
                    "base/assets/example.so.txt",
                ]
            ),
        )

    def test_archive_without_native_libraries_is_a_valid_noop(self):
        with tempfile.TemporaryDirectory() as temp:
            artifact = Path(temp) / "app-release.aab"
            with zipfile.ZipFile(artifact, "w") as bundle:
                bundle.writestr("base/manifest/AndroidManifest.xml", "manifest")
            self.assertEqual([], MODULE.archive_native_library_entries(artifact))

    def test_elf_load_alignment_parser_accepts_16_kb_and_larger(self):
        output = """
      LOAD 0x000000 0x000000 0x000000 0x001000 0x001000 R E 0x4000
      LOAD 0x001000 0x001000 0x001000 0x002000 0x002000 RW  0x10000
        """
        self.assertEqual([0x4000, 0x10000], MODULE.parse_load_alignments(output))


if __name__ == "__main__":
    unittest.main()
