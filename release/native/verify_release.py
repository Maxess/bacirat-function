#!/usr/bin/env python3
"""Verify and safely unpack signed Baci native release bundles.

The signed RELEASE.json is the trust root for the payload inventory. No archive
member is written until the signature, complete inventory, hashes and path
policy have all passed. OpenSSL is used deliberately so verification has no
Python package dependency.
"""
from __future__ import annotations

import argparse
import hashlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import stat
import subprocess
import sys
import tarfile
import tempfile

FORMAT = "baci-native-release/1"
MAX_ARCHIVE = 256 * 1024 * 1024
MAX_REVISION = (1 << 63) - 1
PRIVATE_KEY_MARKERS = (b"openssh-key-v1\x00",)


class ReleaseError(ValueError):
    pass


def _pairs(items):
    result = {}
    for key, value in items:
        if key in result:
            raise ReleaseError("duplicate JSON field")
        result[key] = value
    return result


def _json(raw: bytes):
    try:
        return json.loads(raw, object_pairs_hook=_pairs)
    except ReleaseError:
        raise
    except Exception as exc:
        raise ReleaseError("invalid release JSON") from exc


def _sha(raw: bytes) -> str:
    return hashlib.sha256(raw).hexdigest()


def _regular(path: Path) -> bool:
    try:
        info = path.lstat()
    except OSError:
        return False
    return stat.S_ISREG(info.st_mode) and not stat.S_ISLNK(info.st_mode)


def _real_path(path: Path, *, allow_missing_final: bool = False) -> Path:
    """Return an absolute path without following any symlink component."""
    absolute = Path(os.path.abspath(path))
    current = Path(absolute.anchor)
    parts = absolute.parts[1:]
    for index, part in enumerate(parts):
        current = current / part
        try:
            info = current.lstat()
        except FileNotFoundError as exc:
            if allow_missing_final and index == len(parts) - 1:
                break
            raise ReleaseError("path contains a missing component") from exc
        except OSError as exc:
            raise ReleaseError("cannot inspect release path") from exc
        if stat.S_ISLNK(info.st_mode):
            raise ReleaseError("symlinked release path is not allowed")
    return absolute


def _public_key(path: str) -> Path:
    key = Path(path)
    if not key.is_absolute():
        raise ReleaseError("public key must be an absolute path")
    key = _real_path(key)
    if not _regular(key):
        raise ReleaseError("public key must be a regular non-symlink file")
    result = subprocess.run(
        ["openssl", "pkey", "-pubin", "-in", str(key), "-outform", "DER"],
        capture_output=True,
    )
    # SubjectPublicKeyInfo for Ed25519 is exactly this 44-byte DER value.
    if result.returncode or len(result.stdout) != 44 or not result.stdout.startswith(bytes.fromhex("302a300506032b6570032100")):
        raise ReleaseError("public key must be Ed25519")
    return key


def _verify_signature(manifest: bytes, signature: bytes, public_key: Path) -> None:
    with tempfile.TemporaryDirectory(prefix="baci-release-verify-") as folder:
        root = Path(folder)
        (root / "manifest").write_bytes(manifest)
        (root / "signature").write_bytes(signature)
        result = subprocess.run(
            ["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", str(public_key),
             "-rawin", "-in", str(root / "manifest"), "-sigfile", str(root / "signature")],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
    if result.returncode:
        raise ReleaseError("release signature verification failed")


def _member_name(name: str, *, directory: bool = False) -> PurePosixPath:
    if not isinstance(name, str) or not name or "\\" in name or "\x00" in name:
        raise ReleaseError("unsafe release member name")
    # Validate the raw spelling before PurePosixPath normalizes away empty
    # and '.' components. Otherwise bundle/a//b can alias bundle/a/b.
    if name.endswith("/"):
        if not directory:
            raise ReleaseError("payload name has a trailing slash")
        name = name[:-1]
    if not name or name.startswith("/"):
        raise ReleaseError("unsafe release member path")
    raw_parts = name.split("/")
    if any(part in ("", ".", "..") for part in raw_parts):
        raise ReleaseError("unsafe release member path")
    path = PurePosixPath(name)
    if path.is_absolute() or not path.parts or any(part in ("", ".", "..") for part in path.parts):
        raise ReleaseError("unsafe release member path")
    if path.parts[0] in ("etc", "opt", "var", "root", "run"):
        # Payload names are relative to the bundle root, never host paths.
        raise ReleaseError("host path is not allowed in release inventory")
    return path


def _manifest(raw: bytes):
    value = _json(raw)
    if not isinstance(value, dict) or set(value) != {"format", "revision", "files"}:
        raise ReleaseError("unexpected release manifest layout")
    if (value["format"] != FORMAT or type(value["revision"]) is not int
            or not 1 <= value["revision"] <= MAX_REVISION):
        raise ReleaseError("invalid release format or revision")
    files = value["files"]
    if not isinstance(files, dict) or not files:
        raise ReleaseError("release payload inventory is empty")
    for name, digest in files.items():
        _member_name(name)
        if name in ("RELEASE.json", "RELEASE.sig"):
            raise ReleaseError("release metadata cannot be a payload")
        if not isinstance(digest, str) or len(digest) != 64 or any(c not in "0123456789abcdef" for c in digest):
            raise ReleaseError("invalid payload digest")
    return value


def _has_private_key_pem(raw: bytes) -> bool:
    for line in raw.splitlines():
        stripped = line.strip()
        if stripped.startswith(b"-----BEGIN ") and stripped.endswith(b"-----") and b"PRIVATE KEY" in stripped:
            return True
    return False


def _check_private_keys(files: dict[str, bytes]) -> None:
    for name, raw in files.items():
        if _has_private_key_pem(raw) or any(marker in raw for marker in PRIVATE_KEY_MARKERS):
            raise ReleaseError("private key material is not allowed in a release")
        lower = name.lower()
        if lower.endswith((".key", ".pem", ".p12", ".pfx", ".jks", ".keystore")) or "private" in PurePosixPath(lower).name:
            raise ReleaseError("key material is not allowed in a release")


def _read_directory(root: Path, public_key: str):
    root = _real_path(root)
    if not root.is_dir():
        raise ReleaseError("release directory must be a real directory")
    manifest_path = root / "RELEASE.json"
    signature_path = root / "RELEASE.sig"
    if not _regular(manifest_path) or not _regular(signature_path):
        raise ReleaseError("signed release manifest and signature are required")
    manifest_raw = manifest_path.read_bytes()
    signature = signature_path.read_bytes()
    manifest = _manifest(manifest_raw)
    expected = set(manifest["files"])
    actual = set()
    payload = {}
    for directory, dirs, names in os.walk(root, followlinks=False):
        current = Path(directory)
        for name in list(dirs):
            child = current / name
            if child.is_symlink():
                raise ReleaseError("symlink is not allowed in a release")
        for name in names:
            child = current / name
            relative = child.relative_to(root).as_posix()
            _member_name(relative)
            if relative in ("RELEASE.json", "RELEASE.sig"):
                continue
            if not _regular(child):
                raise ReleaseError("non-regular release payload")
            actual.add(relative)
            payload[relative] = child.read_bytes()
    if actual != expected:
        raise ReleaseError("release payload inventory does not match files")
    for name, raw in payload.items():
        if _sha(raw) != manifest["files"][name]:
            raise ReleaseError("payload checksum mismatch: " + name)
    _check_private_keys(payload)
    _verify_signature(manifest_raw, signature, _public_key(public_key or os.environ.get("BACI_NATIVE_PUBLIC_KEY", "")))
    return manifest


def verify_directory(root: Path, public_key: str = "") -> int:
    return _read_directory(root, public_key)["revision"]


def _archive_members(raw: bytes):
    try:
        archive = tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz")
        members = archive.getmembers()
    except Exception as exc:
        raise ReleaseError("invalid release archive") from exc
    if not members:
        raise ReleaseError("empty release archive")
    for member in members:
        _member_name(member.name, directory=member.isdir())
    names = [member.name for member in members]
    if len(names) != len(set(names)):
        raise ReleaseError("duplicate archive member")
    roots = {PurePosixPath(name).parts[0] for name in names if PurePosixPath(name).parts}
    if len(roots) != 1:
        raise ReleaseError("archive must have one bundle root")
    root = next(iter(roots))
    files = {}
    directories = set()
    total_size = 0
    for member in members:
        path = PurePosixPath(member.name)
        _member_name(member.name, directory=member.isdir())
        if not path.parts or path.parts[0] != root:
            raise ReleaseError("unsafe archive root")
        relative = PurePosixPath(*path.parts[1:]).as_posix() if len(path.parts) > 1 else ""
        if member.isdir():
            if relative:
                directories.add(relative)
            continue
        if not member.isfile() or member.issym() or member.islnk() or member.isdev() or not relative:
            raise ReleaseError("unsafe archive member type or path")
        if member.size < 0 or member.size > MAX_ARCHIVE:
            raise ReleaseError("archive member is too large")
        total_size += member.size
        if total_size > MAX_ARCHIVE:
            raise ReleaseError("uncompressed release is too large")
        extracted = archive.extractfile(member)
        if extracted is None:
            raise ReleaseError("unreadable archive member")
        data = extracted.read()
        if len(data) != member.size:
            raise ReleaseError("truncated archive member")
        if relative in files:
            raise ReleaseError("duplicate archive payload")
        files[relative] = data
    all_paths = set(files) | directories
    for name in all_paths:
        path = PurePosixPath(name)
        if name in directories and name in files:
            raise ReleaseError("archive file/directory collision")
        for parent in path.parents:
            if parent.as_posix() in files:
                raise ReleaseError("archive path collides with a file")
    if "RELEASE.json" not in files or "RELEASE.sig" not in files:
        raise ReleaseError("signed release manifest and signature are required")
    manifest_raw = files.pop("RELEASE.json")
    signature = files.pop("RELEASE.sig")
    manifest = _manifest(manifest_raw)
    if set(files) != set(manifest["files"]):
        raise ReleaseError("archive payload inventory does not match files")
    for name, data in files.items():
        if _sha(data) != manifest["files"][name]:
            raise ReleaseError("payload checksum mismatch: " + name)
    _check_private_keys(files)
    return root, directories, files, manifest_raw, signature, manifest


def verify_archive(archive: Path, public_key: str, output: Path) -> int:
    if not archive.is_absolute():
        raise ReleaseError("archive must be an absolute path")
    archive = _real_path(archive)
    if not _regular(archive):
        raise ReleaseError("archive must be a regular non-symlink file")
    if not output.is_absolute():
        raise ReleaseError("extraction output must be an absolute path")
    output = _real_path(output, allow_missing_final=True)
    if not output.parent.is_dir():
        raise ReleaseError("extraction output parent must be a real directory")
    if archive.stat().st_size > MAX_ARCHIVE:
        raise ReleaseError("release archive is too large")
    raw = archive.read_bytes()
    _root, directories, files, manifest_raw, signature, manifest = _archive_members(raw)
    _verify_signature(manifest_raw, signature, _public_key(public_key))
    if output.exists() or output.is_symlink():
        if output.is_symlink() or not output.is_dir() or any(output.iterdir()):
            raise ReleaseError("extraction output must be a new empty directory")
    else:
        output.mkdir(mode=0o700)
    # All checks above are complete before the first output file is created.
    for directory in sorted(directories, key=lambda name: (name.count("/"), name)):
        (output / directory).mkdir(mode=0o700, exist_ok=True)
    for name, data in files.items():
        destination = output / name
        destination.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        with destination.open("xb") as stream:
            stream.write(data)
        os.chmod(destination, 0o755 if name in ("install.sh", "fresh-install.sh", "fresh-install-from-github.sh", "update-from-github.sh", "update.sh", "easy-install.sh", "school-bridge.sh", "verify_release.py") else 0o644)
    for name, data in (("RELEASE.json", manifest_raw), ("RELEASE.sig", signature)):
        with (output / name).open("xb") as stream:
            stream.write(data)
        os.chmod(output / name, 0o644)
    return manifest["revision"]


def write_manifest(root: Path, revision: int) -> None:
    root = _real_path(root)
    if type(revision) is not int or not 1 <= revision <= MAX_REVISION or not root.is_dir():
        raise ReleaseError("invalid manifest output directory or revision")
    for name in ("RELEASE.json", "RELEASE.sig"):
        path = root / name
        if path.exists() or path.is_symlink():
            if not _regular(path):
                raise ReleaseError("unsafe existing release metadata")
    files = {}
    payload = {}
    for directory, dirs, names in os.walk(root, followlinks=False):
        current = Path(directory)
        for name in list(dirs):
            if (current / name).is_symlink():
                raise ReleaseError("symlink is not allowed in a release")
        for name in names:
            path = current / name
            relative = path.relative_to(root).as_posix()
            if relative in ("RELEASE.json", "RELEASE.sig"):
                continue
            _member_name(relative)
            if not _regular(path):
                raise ReleaseError("non-regular release payload")
            raw = path.read_bytes()
            files[relative] = _sha(raw)
            payload[relative] = raw
    _check_private_keys(payload)
    value = {"format": FORMAT, "revision": revision, "files": files}
    raw = (json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n").encode()
    (root / "RELEASE.json").write_bytes(raw)
    os.chmod(root / "RELEASE.json", 0o644)
    # Do not leave an old signature beside a newly written manifest.
    signature = root / "RELEASE.sig"
    if signature.exists():
        signature.unlink()


def sign_manifest(manifest: Path, key: str, output: Path) -> None:
    key_path = Path(key)
    if not key_path.is_absolute() or not manifest.is_absolute():
        raise ReleaseError("manifest and signing key must be absolute paths")
    manifest = _real_path(manifest)
    key_path = _real_path(key_path)
    output = _real_path(output, allow_missing_final=True)
    if (not _regular(manifest) or not _regular(key_path) or not output.parent.is_dir()
            or output.exists() or output.is_symlink()):
        raise ReleaseError("invalid manifest, signing key, or signature output")
    with tempfile.TemporaryDirectory(prefix="baci-signing-key-") as folder:
        public = Path(folder) / "public.pem"
        derived = subprocess.run(["openssl", "pkey", "-in", str(key_path), "-passin", "pass:", "-pubout", "-out", str(public)],
                                 stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if derived.returncode:
            raise ReleaseError("signing key must be an unencrypted Ed25519 private key")
        _public_key(str(public))
    result = subprocess.run(
        ["openssl", "pkeyutl", "-sign", "-rawin", "-inkey", str(key_path), "-passin", "pass:", "-in", str(manifest), "-out", str(output)],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    if result.returncode:
        raise ReleaseError("OpenSSL could not sign the release manifest")
    os.chmod(output, 0o644)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    directory = sub.add_parser("verify-directory")
    directory.add_argument("directory", type=Path)
    directory.add_argument("--public-key", default="")
    archive = sub.add_parser("verify-archive")
    archive.add_argument("archive", type=Path)
    archive.add_argument("--public-key", required=True)
    archive.add_argument("--output-dir", type=Path, required=True)
    manifest = sub.add_parser("write-manifest")
    manifest.add_argument("directory", type=Path)
    manifest.add_argument("--revision", type=int, required=True)
    sign = sub.add_parser("sign")
    sign.add_argument("manifest", type=Path)
    sign.add_argument("--key", required=True)
    sign.add_argument("--output", type=Path, required=True)
    args = parser.parse_args(argv)
    try:
        if args.command == "verify-directory":
            revision = verify_directory(args.directory, args.public_key)
        elif args.command == "verify-archive":
            revision = verify_archive(args.archive, args.public_key, args.output_dir)
        elif args.command == "write-manifest":
            write_manifest(args.directory, args.revision)
            revision = args.revision
        else:
            sign_manifest(args.manifest, args.key, args.output)
            return 0
    except (ReleaseError, OSError, subprocess.SubprocessError) as exc:
        print("release verification failed: %s" % exc, file=sys.stderr)
        return 1
    print("revision=%d" % revision)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
