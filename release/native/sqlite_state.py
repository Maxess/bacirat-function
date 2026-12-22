#!/usr/bin/env python3
"""Consistent SQLite/WAL backup, restore and integrity checks for Baci state."""
from __future__ import annotations

import argparse
import hashlib
import os
from pathlib import Path
import shutil
import sqlite3
import stat
import sys
import tempfile
import time


class StateError(RuntimeError):
    pass


def _regular(path: Path) -> bool:
    try:
        info = path.lstat()
    except OSError:
        return False
    return stat.S_ISREG(info.st_mode) and not stat.S_ISLNK(info.st_mode)


def _database(path: Path, *, must_exist: bool) -> Path:
    if not path.is_absolute():
        raise StateError("database path must be absolute")
    path = Path(os.path.abspath(path))
    parent = path.parent
    if Path(os.path.realpath(parent)) != parent or not parent.is_dir():
        raise StateError("database parent must be a real directory without symlinks")
    if path.is_symlink() or (must_exist and not _regular(path)):
        raise StateError("database path must be a regular non-symlink file")
    sidecars = [Path(str(path) + suffix) for suffix in ("-wal", "-shm", "-journal")]
    if must_exist:
        for sidecar in sidecars:
            if (sidecar.exists() or sidecar.is_symlink()) and not _regular(sidecar):
                raise StateError("SQLite sidecar must be a regular non-symlink file")
    else:
        # Never adopt or remove a pre-existing destination sidecar. In
        # particular, a stale WAL must not become part of a new backup.
        for candidate in [path] + sidecars:
            if candidate.exists() or candidate.is_symlink():
                raise StateError("database destination or its sidecars already exist")
    return path


def _connect(path: Path) -> sqlite3.Connection:
    # Callers use this only for a private recovery copy or a new destination.
    # The source is never opened through SQLite, even in read-only mode.
    try:
        connection = sqlite3.connect(path, timeout=30)
        connection.execute("PRAGMA busy_timeout=30000")
        return connection
    except sqlite3.Error as exc:
        raise StateError("cannot open SQLite database") from exc


def _check(connection: sqlite3.Connection) -> None:
    try:
        rows = connection.execute("PRAGMA integrity_check").fetchall()
        if rows != [("ok",)]:
            raise StateError("SQLite integrity_check failed")
        violations = connection.execute("PRAGMA foreign_key_check").fetchall()
        if violations:
            raise StateError("SQLite foreign_key_check failed")
    except sqlite3.Error as exc:
        raise StateError("SQLite integrity verification failed") from exc


def _remove_destination(path: Path) -> None:
    for suffix in ("", "-wal", "-shm", "-journal"):
        try:
            os.remove(str(path) + suffix)
        except FileNotFoundError:
            pass
        except OSError as exc:
            raise StateError("could not remove incomplete SQLite destination") from exc


def _fingerprint(path: Path):
    """Hash a source file and detect a change while it is being read."""
    try:
        info = path.lstat()
    except FileNotFoundError:
        return None
    if not stat.S_ISREG(info.st_mode):
        raise StateError("SQLite source sidecar must be a regular non-symlink file")
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    after = path.lstat()
    identity = (info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns)
    if identity != (after.st_dev, after.st_ino, after.st_size, after.st_mtime_ns):
        raise StateError("SQLite source changed while being inspected")
    return identity + (digest.hexdigest(),)


def _snapshot_source(source: Path, folder: Path) -> Path:
    """Copy a stable DB/WAL/journal image without opening the source in SQLite.

    SHM is deliberately not copied: it is only an index and SQLite can rebuild
    it in the private directory. Hashing before and after the copy makes a
    concurrently changing source fail closed instead of producing a torn image.
    """
    suffixes = ("", "-wal", "-journal")
    last_error = None
    for attempt in range(8):
        attempt_dir = folder / str(attempt)
        attempt_dir.mkdir()
        try:
            paths = [Path(str(source) + suffix) for suffix in suffixes]
            before = [_fingerprint(path) for path in paths]
            if before[0] is None:
                raise StateError("SQLite source database disappeared")
            for path, fingerprint, suffix in zip(paths, before, suffixes):
                if fingerprint is not None:
                    shutil.copyfile(path, attempt_dir / ("source.db" + suffix))
            after = [_fingerprint(path) for path in paths]
            if before != after:
                raise StateError("SQLite source changed while copying; retry when quiesced")
            return attempt_dir / "source.db"
        except (OSError, StateError) as exc:
            last_error = exc
            shutil.rmtree(attempt_dir, ignore_errors=True)
            if attempt < 7:
                time.sleep(0.05)
    raise StateError("could not obtain a stable SQLite source snapshot: %s" % last_error)


def _check_path(path: Path) -> None:
    # Never open the source through SQLite: even mode=ro can update SHM or
    # recreate sidecars while recovering a WAL. All recovery happens privately.
    with tempfile.TemporaryDirectory(prefix="baci-sqlite-check-") as folder:
        recovery = _snapshot_source(path, Path(folder))
        connection = _connect(recovery)
        try:
            _check(connection)
        finally:
            connection.close()


def _check_self_contained(path: Path) -> None:
    # immutable=1 is appropriate only after the destination's WAL has been
    # checkpointed and removed: it verifies the single DB file without creating
    # a fresh -wal/-shm pair during the final verification.
    connection = sqlite3.connect(path.as_uri() + "?mode=ro&immutable=1", uri=True, timeout=30)
    try:
        connection.execute("PRAGMA query_only=ON")
        _check(connection)
    finally:
        connection.close()


def check(path: Path) -> None:
    _database(path, must_exist=True)
    _check_path(path)


def _finish_destination(destination: Path) -> None:
    connection = _connect(destination)
    try:
        result = connection.execute("PRAGMA wal_checkpoint(TRUNCATE)").fetchone()
        if result and result[0] != 0:
            raise StateError("could not checkpoint the backup WAL")
    finally:
        connection.close()
    wal = Path(str(destination) + "-wal")
    if wal.exists() and wal.stat().st_size != 0:
        raise StateError("could not checkpoint the backup WAL")
    # A zero-length WAL and its SHM index are not needed for a self-contained
    # database. Remove them only from the new destination, never from a source.
    for suffix in ("-wal", "-shm", "-journal"):
        try:
            os.remove(str(destination) + suffix)
        except FileNotFoundError:
            pass


def _backup_from_connection(source_connection: sqlite3.Connection, destination: Path) -> None:
    journal_mode = source_connection.execute("PRAGMA journal_mode").fetchone()[0]
    destination_connection = _connect(destination)
    try:
        source_connection.backup(destination_connection)
        _check(destination_connection)
        if str(journal_mode).lower() == "wal":
            destination_connection.execute("PRAGMA journal_mode=WAL")
            destination_connection.execute("PRAGMA wal_checkpoint(TRUNCATE)")
        _check(destination_connection)
    finally:
        destination_connection.close()


def _copy(source: Path, destination: Path) -> None:
    _database(source, must_exist=True)
    _database(destination, must_exist=False)
    try:
        with tempfile.TemporaryDirectory(prefix="baci-sqlite-backup-") as folder:
            recovery = _snapshot_source(source, Path(folder))
            source_connection = _connect(recovery)
            try:
                _backup_from_connection(source_connection, destination)
            finally:
                source_connection.close()
        _finish_destination(destination)
        _check_self_contained(destination)
    except (StateError, OSError, sqlite3.Error):
        _remove_destination(destination)
        raise


def backup(source: Path, destination: Path) -> None:
    _copy(source, destination)


def restore(source: Path, destination: Path) -> None:
    # Restoring always creates a new, verified database. An existing original
    # is never overwritten or deleted by this command.
    _copy(source, destination)


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("check", "backup", "restore"):
        command = sub.add_parser(name)
        command.add_argument("source", type=Path)
        if name != "check":
            command.add_argument("destination", type=Path)
    args = parser.parse_args(argv)
    try:
        if args.command == "check":
            check(args.source)
        elif args.command == "backup":
            backup(args.source, args.destination)
        else:
            restore(args.source, args.destination)
    except (StateError, OSError, sqlite3.Error) as exc:
        print("SQLite state verification failed: %s" % exc, file=sys.stderr)
        return 1
    print("integrity=ok foreign_keys=ok")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
