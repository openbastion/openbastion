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
            with self.assertRaisesRegex(ValueError, "unsafe|non-symlink"):
                PREFLIGHT.parse_env_file(link)

    def test_missing_required_values_are_reported_by_name_only(self):
        secret = "never-print-this"
        with self.assertRaises(ValueError) as raised:
            PREFLIGHT.validate({"S3_RESTORE_SECRET_KEY": secret})
        message = str(raised.exception)
        self.assertIn("RESTORE_DATABASE_URL", message)
        self.assertNotIn(secret, message)


    def test_valid_static_configuration_passes_without_report_private_key(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            transit = root / "transit.token"
            transit.write_text("token", encoding="utf-8")
            os.chmod(transit, 0o600)
            manifest = root / "manifest.json"
            manifest.write_text(
                '{"schema_version":"1","manifest_id":"m1","created_at":"now",'
                '"created_by":"test","postgresql":{},"object_store":{},'
                '"objects":[{}],"external_proofs":[{}],"key_versions":[{}],"signature":{}}',
                encoding="utf-8",
            )
            public_key = root / "manifest.pub.hex"
            public_key.write_text("a" * 64, encoding="ascii")
            values = {
                "RESTORE_DATABASE_URL": "postgresql://restore:secret@db:5432/restore?sslmode=verify-full",
                "S3_ENDPOINT": "https://s3.example.test",
                "S3_BUCKET": "restore-bucket",
                "S3_RESTORE_ACCESS_KEY": "access",
                "S3_RESTORE_SECRET_KEY": "secret",
                "AUDIT_URL": "https://audit.example.test",
                "TRANSIT_ADDR": "https://transit.example.test",
                "TRANSIT_KEY": "video-key",
                "TRANSIT_TOKEN_FILE": str(transit),
                "RESTORE_POSTGRES_BACKUP_ID": "backup-1",
                "RESTORE_POSTGRES_SYSTEM_ID": "123456789",
                "RESTORE_POSTGRES_WAL_START": "0/100",
                "RESTORE_POSTGRES_WAL_END": "0/200",
                "RESTORE_POSTGRES_SCHEMA_VERSION": "001",
                "RESTORE_OBJECT_PROVIDER": "s3",
                "RESTORE_OBJECT_BUCKET": "restore-bucket",
                "RESTORE_OBJECT_BACKUP_ID": "objects-1",
                "RESTORE_OBJECT_REPLICATION_POINT": "replication-1",
                "RESTORE_REPORT_SIGNING_KEY_ID": "report-key",
                "RESTORE_TEST_MANIFEST_FILE": str(manifest),
                "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE": str(public_key),
            }
            checks = PREFLIGHT.validate(values)
            self.assertIn("manifest_public_key_encoding", checks)
            self.assertNotIn("key_file_permissions_and_encoding", checks)

    def test_transit_endpoint_requires_https(self):
        values = {name: "configured" for name in PREFLIGHT.REQUIRED_VALUES}
        values.update({
            "RESTORE_DATABASE_URL": "postgresql://restore:secret@db:5432/restore?sslmode=verify-full",
            "S3_ENDPOINT": "https://s3.example.test",
            "S3_BUCKET": "restore-bucket",
            "AUDIT_URL": "https://audit.example.test",
            "TRANSIT_ADDR": "http://transit.example.test",
            "RESTORE_OBJECT_BUCKET": "restore-bucket",
            "RESTORE_POSTGRES_SCHEMA_VERSION": "001",
        })
        with self.assertRaisesRegex(ValueError, "TRANSIT_ADDR must use an https URL"):
            PREFLIGHT.validate(values)


    def test_opened_descriptor_is_stable_if_path_is_replaced(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "manifest.json"
            replacement = Path(directory) / "replacement.json"
            path.write_text("original", encoding="utf-8")
            replacement.write_text("replacement", encoding="utf-8")
            fd = PREFLIGHT.open_checked_file(path, "manifest", private=False)
            os.replace(replacement, path)
            with os.fdopen(fd, "rb") as stream:
                self.assertEqual(stream.read(), b"original")

    def test_open_checked_file_rejects_symlink(self):
        if not hasattr(os, "O_NOFOLLOW"):
            self.skipTest("O_NOFOLLOW is unavailable on this platform")
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / "target"
            link = Path(directory) / "link"
            target.write_text("secret", encoding="utf-8")
            link.symlink_to(target)
            with self.assertRaisesRegex(ValueError, "unsafe"):
                PREFLIGHT.open_checked_file(link, "manifest", private=False)

    def test_manifest_size_limit_is_enforced_during_read(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "manifest.json"
            path.write_bytes(b"x" * (PREFLIGHT.MAX_MANIFEST_BYTES + 1))
            values = {"RESTORE_TEST_MANIFEST_FILE": str(path)}
            with self.assertRaisesRegex(ValueError, "size limit"):
                PREFLIGHT.checked_file(values, "RESTORE_TEST_MANIFEST_FILE", private=False)


    def test_open_checked_file_rejects_fifo_without_blocking(self):
        if not hasattr(os, "mkfifo"):
            self.skipTest("FIFO creation is unavailable on this platform")
        with tempfile.TemporaryDirectory() as directory:
            fifo = Path(directory) / "restore.fifo"
            os.mkfifo(fifo)
            with self.assertRaisesRegex(ValueError, "regular"):
                PREFLIGHT.open_checked_file(fifo, "manifest", private=False)

    def test_env_file_size_limit_is_enforced_during_read(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "restore.env"
            path.write_bytes(b"A=x\\n" * (PREFLIGHT.MAX_ENV_BYTES // 3 + 1))
            os.chmod(path, 0o600)
            with self.assertRaisesRegex(ValueError, "size limit"):
                PREFLIGHT.parse_env_file(path)

    def test_public_key_file_size_limit_is_enforced_during_read(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "manifest.pub.hex"
            path.write_bytes(b"a" * (PREFLIGHT.MAX_PUBLIC_KEY_FILE_BYTES + 1))
            values = {"RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE": str(path)}
            with self.assertRaisesRegex(ValueError, "size limit"):
                PREFLIGHT.checked_file(values, "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE", private=False)

    def test_report_signing_key_is_generated_by_the_integration_test(self):
        self.assertNotIn("RESTORE_REPORT_PRIVATE_KEY_FILE", PREFLIGHT.REQUIRED_VALUES)
        self.assertNotIn("RESTORE_REPORT_PRIVATE_KEY_FILE", PREFLIGHT.PRIVATE_FILES)

if __name__ == "__main__":
    unittest.main()
