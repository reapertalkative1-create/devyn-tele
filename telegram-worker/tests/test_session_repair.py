"""Tests for repairing stored session files written by a newer Telethon."""

from __future__ import annotations

import sqlite3
from pathlib import Path

from devyn_worker.config import Settings
from devyn_worker.telegram import (
    TelethonService,
    _read_session_file,
    _rewrite_session_file,
    _session_schema_version,
)


def make_settings(tmp_path: Path) -> Settings:
    return Settings(
        addr="127.0.0.1:8090",
        token="tok",
        api_id=123,
        api_hash="0123456789abcdef0123456789abcdef",
        session_dir=tmp_path / "telegram-sessions",
        max_targets=10,
        default_delay_ms=10,
    )


def write_v8_session(path: Path, key: bytes) -> None:
    """Write a schema v8 session (six columns) like newer Telethon builds."""
    con = sqlite3.connect(path)
    con.execute("create table version (version integer primary key)")
    con.execute("insert into version values (8)")
    con.execute(
        """create table sessions (
            dc_id integer primary key, server_address text, port integer,
            auth_key blob, takeout_id integer, tmp_auth_key blob)"""
    )
    con.execute(
        "insert into sessions(dc_id, server_address, port, auth_key, takeout_id, tmp_auth_key)"
        " values (?,?,?,?,?,?)",
        (4, "149.154.167.51", 443, key, None, b"\x00" * 256),
    )
    con.commit()
    con.close()


def schema_version(path: Path) -> int:
    con = sqlite3.connect(path)
    try:
        return int(con.execute("select version from version").fetchone()[0])
    finally:
        con.close()


def session_columns(path: Path) -> int:
    con = sqlite3.connect(path)
    try:
        return len(con.execute("pragma table_info(sessions)").fetchall())
    finally:
        con.close()


def test_read_session_file_accepts_v8_layout(tmp_path: Path) -> None:
    path = tmp_path / "916001039545.session"
    key = bytes(range(256))
    write_v8_session(path, key)

    data = _read_session_file(path)

    assert data is not None
    dc_id, address, port, auth_key = data
    assert dc_id == 4
    assert address == "149.154.167.51"
    assert port == 443
    assert auth_key == key


def test_rewrite_session_file_downgrades_to_installed_schema(tmp_path: Path) -> None:
    path = tmp_path / "916001039545.session"
    key = bytes(range(256))
    write_v8_session(path, key)
    assert session_columns(path) == 6

    assert _rewrite_session_file(path, _read_session_file(path)) is True

    from telethon.sessions import SQLiteSession

    assert session_columns(path) == 5
    assert schema_version(path) == 7
    restored = SQLiteSession(str(path))
    try:
        assert restored.dc_id == 4
        assert restored.server_address == "149.154.167.51"
        assert restored.auth_key.key == key
    finally:
        restored.close()


def test_repair_session_file_rebuilds_v8(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))
    service._settings.session_dir.mkdir(parents=True, exist_ok=True)
    path = service._settings.session_dir / "acct-v8.session"
    write_v8_session(path, bytes(range(256)))

    assert service._repair_session_file(path) is True
    assert session_columns(path) == 5


def test_repair_session_file_rejects_non_session(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))
    service._settings.session_dir.mkdir(parents=True, exist_ok=True)
    path = service._settings.session_dir / "junk.session"
    path.write_bytes(b"definitely not sqlite")

    assert service._repair_session_file(path) is False


def test_repair_if_outdated_only_touches_old_schema(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))
    session_dir = service._settings.session_dir
    session_dir.mkdir(parents=True, exist_ok=True)

    old = session_dir / "old.session"
    write_v8_session(old, bytes(range(256)))
    assert _session_schema_version(old) == 8
    assert service._repair_if_outdated(old) is True
    assert _session_schema_version(old) == 7

    current = session_dir / "current.session"
    _rewrite_session_file(current, (2, "149.154.175.50", 443, bytes(range(256))))
    before = current.stat().st_mtime_ns
    assert service._repair_if_outdated(current) is False
    assert current.stat().st_mtime_ns == before


def test_repair_if_outdated_skips_garbage(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))
    service._settings.session_dir.mkdir(parents=True, exist_ok=True)
    path = service._settings.session_dir / "garbage.session"
    path.write_bytes(b"not sqlite at all")

    assert _session_schema_version(path) == 0
    assert service._repair_if_outdated(path) is False
    assert path.read_bytes() == b"not sqlite at all"
