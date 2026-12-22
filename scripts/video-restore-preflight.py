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
import sys
from pathlib import Path
from urllib.parse import urlparse, parse_qs

MAX_MANIFEST_BYTES = 16 * 1024 * 1024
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
    "RESTORE_REPORT_PRIVATE_KEY_FILE",
)

PRIVATE_FILES = ("TRANSIT_TOKEN_FILE", "RESTORE_REPORT_PRIVATE_KEY_FILE")
PUBLIC_FILES = ("RESTORE_TEST_MANIFEST_FILE", "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE")

def fail(message: str) -> None:
    raise ValueError(message)

def parse_env_file(path: Path) -> dict[str, str]:
    try:
        info = path.lstat()
    except OSError as exc:
        fail(f"cannot stat env file: {exc.strerror}")
    if stat.S_ISLNK(info.st_mode) or not stat.S_ISREG(info.st_mode):
        fail("env file must be a regular, non-symlink file")
    if os.name == "posix" and stat.S_IMODE(info.st_mode) & 0o077:
        fail("env file permissions must be 0600 or stricter")
    try:
        text = path.read_text(encoding="utf-8")
    except (OSError, UnicodeError) as exc:
        fail(f"cannot read env file: {type(exc).__name__}")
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

def checked_file(values: dict[str, str], name: str, private: bool) -> Path:
    raw = values.get(name, "").strip()
    if not raw:
        fail(f"{name} is required")
    path = Path(raw)
    try:
        info = path.lstat()
    except OSError as exc:
        fail(f"{name}: file unavailable ({exc.strerror})")
    if stat.S_ISLNK(info.st_mode) or not stat.S_ISREG(info.st_mode):
        fail(f"{name}: must reference a regular, non-symlink file")
    if info.st_size <= 0:
        fail(f"{name}: file is empty")
    if private and os.name == "posix" and stat.S_IMODE(info.st_mode) & 0o077:
        fail(f"{name}: permissions must be 0600 or stricter")
    return path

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
    for name in ("S3_ENDPOINT", "AUDIT_URL"):
        parsed = urlparse(values[name])
        if parsed.scheme != "https" or not parsed.hostname:
            fail(f"{name} must use an https URL")
    if values["S3_BUCKET"] != values["RESTORE_OBJECT_BUCKET"]:
        fail("S3_BUCKET and RESTORE_OBJECT_BUCKET must identify the same restored bucket")
    schema = values["RESTORE_POSTGRES_SCHEMA_VERSION"]
    if not re.fullmatch(r"[0-9]{3}", schema):
        fail("RESTORE_POSTGRES_SCHEMA_VERSION must be a three-digit migration version")

    for name in PRIVATE_FILES:
        checked_file(values, name, private=True)
    manifest_path = checked_file(values, "RESTORE_TEST_MANIFEST_FILE", private=False)
    public_path = checked_file(values, "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE", private=False)
    report_key_path = checked_file(values, "RESTORE_REPORT_PRIVATE_KEY_FILE", private=True)

    if manifest_path.stat().st_size > MAX_MANIFEST_BYTES:
        fail("RESTORE_TEST_MANIFEST_FILE exceeds the 16 MiB limit")
    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, UnicodeError, json.JSONDecodeError):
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
        public_hex = public_path.read_text(encoding="ascii").strip()
        private_hex = report_key_path.read_text(encoding="ascii").strip()
    except (OSError, UnicodeError):
        fail("manifest/report key files must contain ASCII hexadecimal")
    if not re.fullmatch(r"[0-9a-fA-F]{64}", public_hex):
        fail("manifest public key must contain exactly 32 bytes in hexadecimal")
    if not re.fullmatch(r"[0-9a-fA-F]{128}", private_hex):
        fail("report private key must contain exactly 64 bytes in hexadecimal")
    return [
        "env_file_permissions",
        "required_configuration",
        "postgresql_tls_configuration",
        "s3_and_audit_https_configuration",
        "restore_bucket_identity",
        "manifest_structure",
        "key_file_permissions_and_encoding",
        "transit_token_file_permissions",
        "report_private_key_permissions",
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
