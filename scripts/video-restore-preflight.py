#!/usr/bin/env python3
"""Static, offline preflight for an ADR-0221 independent restore exercise.

This tool never sources an env file, opens a network connection, invokes psql,
contacts S3/Transit/Audit, or prints configuration values. It is not a DR test.
"""
from __future__ import annotations

import argparse
import json
import os
import re
import stat
from pathlib import Path
from urllib.parse import urlparse, parse_qs

MAX_MANIFEST_BYTES = 16 * 1024 * 1024
MAX_ENV_BYTES = 1024 * 1024
MAX_PUBLIC_KEY_FILE_BYTES = 4096
KEY_NAME = re.compile(r"^[A-Z][A-Z0-9_]*$")

REQUIRED_VALUES = (
    "RESTORE_DATABASE_URL",
    "S3_ENDPOINT",
    "S3_BUCKET",
    "S3_RESTORE_ACCESS_KEY",
    "S3_RESTORE_SECRET_KEY",
    "AUDIT_URL",
    "TRANSIT_ADDR",
    "TRANSIT_KEY",
    "TRANSIT_TOKEN_FILE",
    "RESTORE_POSTGRES_BACKUP_ID",
    "RESTORE_POSTGRES_SYSTEM_ID",
    "RESTORE_POSTGRES_WAL_START",
    "RESTORE_POSTGRES_WAL_END",
    "RESTORE_POSTGRES_SCHEMA_VERSION",
    "RESTORE_OBJECT_PROVIDER",
    "RESTORE_OBJECT_BUCKET",
    "RESTORE_OBJECT_BACKUP_ID",
    "RESTORE_OBJECT_REPLICATION_POINT",
    "RESTORE_REPORT_SIGNING_KEY_ID",
    "RESTORE_TEST_MANIFEST_FILE",
    "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE",
)

PRIVATE_FILES = ("TRANSIT_TOKEN_FILE",)


def fail(message: str) -> None:
    raise ValueError(message)

def open_checked_file(path: Path, label: str, private: bool) -> int:
    """Open once, reject symlinks where supported, and validate the opened inode.

    All subsequent reads use this descriptor, avoiding lstat/open/stat/read
    races on POSIX. O_NOFOLLOW is used where the platform exposes it.
    """
    flags = os.O_RDONLY | getattr(os, "O_CLOEXEC", 0) | getattr(os, "O_NONBLOCK", 0)
    nofollow = getattr(os, "O_NOFOLLOW", 0)
    flags |= nofollow
    fallback_info = None
    if not nofollow:
        # Portable fallback for platforms without O_NOFOLLOW: compare the
        # pre-open identity with fstat() so a raced symlink/replacement fails.
        try:
            fallback_info = path.lstat()
        except OSError as exc:
            fail(f"{label}: file unavailable or unsafe ({exc.strerror})")
        if stat.S_ISLNK(fallback_info.st_mode) or not stat.S_ISREG(fallback_info.st_mode):
            fail(f"{label}: must reference a regular, non-symlink file")
    try:
        fd = os.open(path, flags)
        info = os.fstat(fd)
    except OSError as exc:
        fail(f"{label}: file unavailable or unsafe ({exc.strerror})")
    if fallback_info is not None and (
        info.st_dev != fallback_info.st_dev or info.st_ino != fallback_info.st_ino
    ):
        os.close(fd)
        fail(f"{label}: file changed while being opened")
    if not stat.S_ISREG(info.st_mode):
        os.close(fd)
        fail(f"{label}: must reference a regular, non-symlink file")
    if private and os.name == "posix" and stat.S_IMODE(info.st_mode) & 0o077:
        os.close(fd)
        fail(f"{label}: permissions must be 0600 or stricter")
    if info.st_size <= 0:
        os.close(fd)
        fail(f"{label}: file is empty")
    return fd


def read_checked_file(path: Path, label: str, private: bool,
                      max_bytes: int | None = None) -> bytes:
    fd = open_checked_file(path, label, private)
    try:
        with os.fdopen(fd, "rb") as stream:
            data = stream.read((max_bytes + 1) if max_bytes is not None else -1)
    except OSError as exc:
        fail(f"{label}: cannot read file ({exc.strerror})")
    if max_bytes is not None and len(data) > max_bytes:
        fail(f"{label} exceeds the configured size limit")
    if not data:
        fail(f"{label}: file is empty")
    return data


def parse_env_file(path: Path) -> dict[str, str]:
    try:
        raw = read_checked_file(path, "env file", private=True, max_bytes=MAX_ENV_BYTES)
        text = raw.decode("utf-8")
    except UnicodeError:
        fail("env file must contain valid UTF-8")
    values: dict[str, str] = {}
    for number, raw in enumerate(text.splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            fail(f"line {number}: use KEY=value, not shell syntax")
        if "=" not in line:
            fail(f"line {number}: expected KEY=value")
        key, value = line.split("=", 1)
        key = key.strip()
        value = value.strip()
        if not KEY_NAME.fullmatch(key):
            fail(f"line {number}: invalid variable name")
        if key in values:
            fail(f"line {number}: duplicate variable {key}")
        if len(value) >= 2 and value[0] == value[-1] and value[0] in ("'", '"'):
            value = value[1:-1]
        if "\x00" in value or "\n" in value or "\r" in value:
            fail(f"line {number}: invalid value encoding")
        values[key] = value
    return values

def checked_file(values: dict[str, str], name: str, private: bool) -> bytes:
    raw = values.get(name, "").strip()
    if not raw:
        fail(f"{name} is required")
    limit = {\n        "RESTORE_TEST_MANIFEST_FILE": MAX_MANIFEST_BYTES,\n        "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE": MAX_PUBLIC_KEY_FILE_BYTES,\n    }.get(name)
    return read_checked_file(Path(raw), name, private, max_bytes=limit)


def validate(values: dict[str, str]) -> list[str]:
    missing = [name for name in REQUIRED_VALUES if not values.get(name, "").strip()]
    if missing:
        fail("missing required variables: " + ", ".join(missing))

    db = urlparse(values["RESTORE_DATABASE_URL"])
    if db.scheme not in ("postgres", "postgresql") or not db.hostname:
        fail("RESTORE_DATABASE_URL must be a PostgreSQL URL")
    db_query = parse_qs(db.query)
    if db_query.get("sslmode", [""])[0] not in ("verify-ca", "verify-full"):
        fail("RESTORE_DATABASE_URL must require sslmode=verify-ca or verify-full")
    for name in ("S3_ENDPOINT", "AUDIT_URL", "TRANSIT_ADDR"):
        parsed = urlparse(values[name])
        if parsed.scheme != "https" or not parsed.hostname:
            fail(f"{name} must use an https URL")
    if values["S3_BUCKET"] != values["RESTORE_OBJECT_BUCKET"]:
        fail("S3_BUCKET and RESTORE_OBJECT_BUCKET must identify the same restored bucket")
    schema = values["RESTORE_POSTGRES_SCHEMA_VERSION"]
    if not re.fullmatch(r"[0-9]{3}", schema):
        fail("RESTORE_POSTGRES_SCHEMA_VERSION must be a three-digit migration version")

    for name in PRIVATE_FILES:
        # Validate the opened inode and permissions; token contents stay unread.
        raw = values.get(name, "").strip()
        if not raw:
            fail(f"{name} is required")
        fd = open_checked_file(Path(raw), name, private=True)
        os.close(fd)
    manifest_data = checked_file(values, "RESTORE_TEST_MANIFEST_FILE", private=False)
    public_data = checked_file(values, "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE", private=False)
    try:
        manifest = json.loads(manifest_data.decode("utf-8"))
    except (UnicodeError, json.JSONDecodeError):
        fail("RESTORE_TEST_MANIFEST_FILE is not readable UTF-8 JSON")
    required_manifest = ("schema_version", "manifest_id", "created_at", "created_by",
                         "postgresql", "object_store", "objects", "external_proofs",
                         "key_versions", "signature")
    if not isinstance(manifest, dict) or any(key not in manifest for key in required_manifest):
        fail("restore manifest is missing required top-level fields")
    if not isinstance(manifest["objects"], list) or not manifest["objects"]:
        fail("restore manifest must contain a non-empty objects inventory")
    if not isinstance(manifest["external_proofs"], list) or not manifest["external_proofs"]:
        fail("restore manifest must contain external proofs")
    if not isinstance(manifest["key_versions"], list) or not manifest["key_versions"]:
        fail("restore manifest must contain historical key versions")
    try:
        public_hex = public_data.decode("ascii").strip()
    except UnicodeError:
        fail("manifest public key file must contain ASCII hexadecimal")
    if not re.fullmatch(r"[0-9a-fA-F]{64}", public_hex):
        fail("manifest public key must contain exactly 32 bytes in hexadecimal")
    return [
        "env_file_permissions",
        "required_configuration",
        "postgresql_tls_configuration",
        "s3_and_audit_https_configuration",
        "restore_bucket_identity",
        "manifest_structure",
        "manifest_public_key_encoding",
        "transit_token_file_permissions",
    ]

def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--env-file", required=True, type=Path,
                        help="protected KEY=value file; never evaluated as shell")
    args = parser.parse_args()
    try:
        values = parse_env_file(args.env_file)
        checks = validate(values)
    except ValueError as exc:
        print(json.dumps({
            "status": "blocked",
            "phase": "static_preflight",
            "error": str(exc),
            "live_checks": "not_run",
            "dr_proof": "not_established",
        }, indent=2))
        return 2
    print(json.dumps({
        "status": "static_preflight_passed",
        "checks": [{"name": name, "status": "passed"} for name in checks],
        "live_checks": "not_run",
        "dr_proof": "not_established",
        "limitations": [
            "The manifest signature is not cryptographically verified by this static preflight.",
            "No PostgreSQL, S3, Transit or Audit endpoint is contacted.",
            "Remote read-only grants and independent backup provenance require operator evidence.",
            "This result is not a disaster-recovery test and does not authorize replay or reopening.",
        ],
    }, indent=2))
    return 0

if __name__ == "__main__":
    raise SystemExit(main())
