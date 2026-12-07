"""Tests for importing Telethon .session files from a directory."""

from __future__ import annotations

import asyncio
import sqlite3
from pathlib import Path

import pytest

from devyn_worker.config import Settings
from devyn_worker.errors import BadRequest, NotFound
from devyn_worker.telegram import (
    TelethonService,
    _is_file_lock,
    _read_session_file,
    _session_string,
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


def write_session(path: Path, *, version: int, key: bytes, extra_col: bool = False) -> None:
    con = sqlite3.connect(path)
    con.execute("create table version (version integer primary key)")
    con.execute("insert into version values (?)", (version,))
    if extra_col:
        con.execute(
            """create table sessions (
                dc_id integer primary key, server_address text, port integer,
                auth_key blob, takeout_id integer, tmp_auth_key blob)"""
        )
    else:
        con.execute(
            """create table sessions (
                dc_id integer primary key, server_address text, port integer,
                auth_key blob, takeout_id integer)"""
        )
    con.execute(
        "insert into sessions(dc_id, server_address, port, auth_key) values (?,?,?,?)",
        (5, "91.108.56.156", 443, key),
    )
    con.commit()
    con.close()


def test_is_file_lock_matches_windows_winerror() -> None:
    assert _is_file_lock(PermissionError("locked")) is True
    exc = OSError("locked")
    exc.winerror = 32  # type: ignore[attr-defined]
    assert _is_file_lock(exc) is True
    assert _is_file_lock(OSError("other")) is False


def test_read_session_file_handles_newer_schema(tmp_path: Path) -> None:
    key = bytes(range(256))
    path = tmp_path / "new.session"
    write_session(path, version=8, key=key, extra_col=True)

    data = _read_session_file(path)

    assert data == (5, "91.108.56.156", 443, key)


def test_read_session_file_handles_older_schema(tmp_path: Path) -> None:
    key = b"\x01" * 256
    path = tmp_path / "old.session"
    write_session(path, version=7, key=key)

    assert _read_session_file(path) == (5, "91.108.56.156", 443, key)


def test_read_session_file_rejects_non_session(tmp_path: Path) -> None:
    path = tmp_path / "junk.session"
    path.write_bytes(b"not sqlite")
    assert _read_session_file(path) is None


def test_session_string_round_trips_through_telethon() -> None:
    pytest.importorskip("telethon")
    from telethon.sessions import StringSession

    key = bytes((i * 7 + 3) % 256 for i in range(256))
    encoded = _session_string(5, "91.108.56.156", 443, key)

    assert encoded.startswith("1")
    restored = StringSession(encoded)
    assert restored.dc_id == 5
    assert restored.server_address == "91.108.56.156"
    assert restored.port == 443
    assert restored.auth_key.key == key


def test_session_string_supports_ipv6() -> None:
    pytest.importorskip("telethon")
    from telethon.sessions import StringSession

    key = b"\x09" * 256
    encoded = _session_string(2, "2001:67c:4e8:f002::a", 443, key)

    restored = StringSession(encoded)
    assert restored.server_address == "2001:67c:4e8:f002::a"
    assert restored.auth_key.key == key


async def test_import_session_files_rejects_bad_directories(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))

    with pytest.raises(BadRequest):
        await service.import_session_files("")
    with pytest.raises(BadRequest):
        await service.import_session_files("relative/path")
    with pytest.raises(BadRequest):
        await service.import_session_files(str(tmp_path / "missing"))

    empty = tmp_path / "empty"
    empty.mkdir()
    with pytest.raises(BadRequest):
        await service.import_session_files(str(empty))


async def test_import_session_files_reports_each_failure(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))
    folder = tmp_path / "sessions"
    folder.mkdir()
    (folder / "84900000003.session").write_bytes(b"not-a-real-session")

    results = await service.import_session_files(str(folder))

    assert len(results) == 1
    assert results[0]["ok"] is False
    assert results[0]["sessionId"] == "84900000003"
    assert results[0]["error"]


async def test_start_import_session_files_runs_in_background(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))
    folder = tmp_path / "sessions"
    folder.mkdir()
    (folder / "84900000004.session").write_bytes(b"not-a-real-session")

    job = await service.start_import_session_files(str(folder))

    assert job["status"] == "running"
    assert job["total"] == 1
    assert job["jobId"].startswith("import-")
    assert "task" not in job

    for _ in range(200):
        snapshot = service.import_job(job["jobId"])
        if snapshot["status"] == "completed":
            break
        await asyncio.sleep(0.02)

    assert snapshot["status"] == "completed"
    assert snapshot["done"] == 1
    assert snapshot["failed"] == 1
    assert snapshot["results"][0]["sessionId"] == "84900000004"


async def test_start_import_session_files_validates_directory(tmp_path: Path) -> None:
    service = TelethonService(make_settings(tmp_path))
    with pytest.raises(BadRequest):
        await service.start_import_session_files(str(tmp_path / "missing"))
    with pytest.raises(NotFound):
        service.import_job("nope")
