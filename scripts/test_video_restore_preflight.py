import importlib.util
import os
import stat
import tempfile
import unittest
from pathlib import Path

MODULE = Path(__file__).with_name("video-restore-preflight.py")
SPEC = importlib.util.spec_from_file_location("video_restore_preflight", MODULE)
PREFLIGHT = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(PREFLIGHT)

class PreflightTests(unittest.TestCase):
    def test_env_file_is_parsed_without_shell_evaluation(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "restore.env"
            path.write_text("A=one=two\nB='literal $HOME'\n", encoding="utf-8")
            os.chmod(path, 0o600)
            values = PREFLIGHT.parse_env_file(path)
            self.assertEqual(values, {"A": "one=two", "B": "literal $HOME"})

    def test_duplicate_keys_are_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "restore.env"
            path.write_text("TOKEN=first\nTOKEN=second\n", encoding="utf-8")
            os.chmod(path, 0o600)
            with self.assertRaisesRegex(ValueError, "duplicate variable TOKEN"):
                PREFLIGHT.parse_env_file(path)

    def test_shell_syntax_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "restore.env"
            path.write_text("export TOKEN=value\n", encoding="utf-8")
            os.chmod(path, 0o600)
            with self.assertRaisesRegex(ValueError, "not shell syntax"):
                PREFLIGHT.parse_env_file(path)

    def test_group_or_world_readable_env_file_is_rejected(self):
        if os.name != "posix":
            self.skipTest("POSIX permission bits required")
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "restore.env"
            path.write_text("A=value\n", encoding="utf-8")
            os.chmod(path, 0o640)
            with self.assertRaisesRegex(ValueError, "0600"):
                PREFLIGHT.parse_env_file(path)

    def test_symlink_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / "target"
            link = Path(directory) / "link"
            target.write_text("A=value\n", encoding="utf-8")
            os.chmod(target, 0o600)
            link.symlink_to(target)
            with self.assertRaisesRegex(ValueError, "non-symlink"):
                PREFLIGHT.parse_env_file(link)

    def test_missing_required_values_are_reported_by_name_only(self):
        with self.assertRaisesRegex(ValueError, "RESTORE_DATABASE_URL"):
            PREFLIGHT.validate({"S3_RESTORE_SECRET_KEY": "never-print-this"})

    def test_report_signing_key_is_generated_by_the_integration_test(self):
        self.assertNotIn("RESTORE_REPORT_PRIVATE_KEY_FILE", PREFLIGHT.REQUIRED_VALUES)
        self.assertNotIn("RESTORE_REPORT_PRIVATE_KEY_FILE", PREFLIGHT.PRIVATE_FILES)

if __name__ == "__main__":
    unittest.main()
