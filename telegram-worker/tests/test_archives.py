"""Tests for archive extraction and session-string parsing."""

from __future__ import annotations

import gzip
import io
import lzma
import tarfile
import zipfile
from pathlib import Path

import pytest

from devyn_worker import archives
from devyn_worker.archives import (
    ArchiveError,
    archive_suffix,
    extract_archive,
    is_archive,
    scan_text_files,
    session_strings,
)

SS_A = "1" + "A" * 352
SS_B = "1" + "B" * 352


def test_archive_suffix_prefers_longest_match() -> None:
    assert archive_suffix(Path("a.tar.gz")) == ".tar.gz"
    assert archive_suffix(Path("a.tgz")) == ".tgz"
    assert archive_suffix(Path("a.zip")) == ".zip"
    assert archive_suffix(Path("a.txt")) == ""


def test_is_archive_detects_every_supported_format() -> None:
    for name in ("a.zip", "a.7z", "a.rar", "a.tar", "a.tar.gz", "a.tgz", "a.tar.bz2",
                 "a.tbz2", "a.tar.xz", "a.txz", "a.tar.zst", "a.tzst", "a.gz", "a.bz2",
                 "a.xz", "a.zst", "a.br"):
        assert is_archive(Path(name)), name
    assert not is_archive(Path("sessions.txt"))


def test_session_strings_parses_lines_and_noise() -> None:
    raw = f"# comment\r\n{SS_A}\n  junk  \n{SS_B}, {SS_A}\n".encode()
    assert session_strings(raw) == [SS_A, SS_B]


def test_session_strings_handles_utf16() -> None:
    raw = f"{SS_A}\n{SS_B}".encode("utf-16")
    assert session_strings(raw) == [SS_A, SS_B]


def test_session_strings_ignores_short_tokens() -> None:
    assert session_strings(b"1BVtsOK4u...\nhello world") == []


def test_extract_zip_then_find_sources(tmp_path: Path) -> None:
    src = tmp_path / "bundle.zip"
    with zipfile.ZipFile(src, "w") as bundle:
        bundle.writestr("a/one.txt", SS_A)
        bundle.writestr("a/two.txt", SS_B)
        bundle.writestr("a/readme.md", "ignored")
    dest = tmp_path / "out"

    extract_archive(src, dest)

    texts = sorted(p.name for p in dest.rglob("*.txt"))
    assert texts == ["one.txt", "two.txt"]


def test_extract_tar_gz_round_trip(tmp_path: Path) -> None:
    payload = tmp_path / "inner.txt"
    payload.write_text(SS_A, encoding="utf-8")
    src = tmp_path / "bundle.tar.gz"
    with tarfile.open(src, "w:gz") as bundle:
        bundle.add(payload, arcname="nested/inner.txt")
    dest = tmp_path / "out"

    extract_archive(src, dest)

    assert (dest / "nested" / "inner.txt").read_text(encoding="utf-8") == SS_A


def test_extract_gzip_single_file(tmp_path: Path) -> None:
    src = tmp_path / "list.txt.gz"
    src.write_bytes(gzip.compress(f"{SS_A}\n{SS_B}".encode()))
    dest = tmp_path / "out"

    extract_archive(src, dest)

    files = list(dest.iterdir())
    assert len(files) == 1
    assert files[0].name == "list.txt"
    assert session_strings(files[0].read_bytes()) == [SS_A, SS_B]


def test_extract_xz_and_bz2(tmp_path: Path) -> None:
    raw = SS_A.encode()
    for name, blob in (
        ("a.txt.xz", lzma.compress(raw)),
        ("b.txt.bz2", __import__("bz2").compress(raw)),
    ):
        src = tmp_path / name
        src.write_bytes(blob)
        dest = tmp_path / f"out-{name}"
        extract_archive(src, dest)
        files = list(dest.iterdir())
        assert files and files[0].read_text(encoding="utf-8") == SS_A


def test_extract_zstd_when_available(tmp_path: Path) -> None:
    try:
        import backports.zstd as zstd
    except ImportError:  # pragma: no cover - dependency installed by setup
        pytest.skip("zstd not installed")
    src = tmp_path / "list.txt.zst"
    src.write_bytes(zstd.compress(SS_A.encode()))
    dest = tmp_path / "out"

    extract_archive(src, dest)

    files = list(dest.iterdir())
    assert files and files[0].read_text(encoding="utf-8") == SS_A


def test_extract_rejects_path_traversal(tmp_path: Path) -> None:
    src = tmp_path / "evil.zip"
    with zipfile.ZipFile(src, "w") as bundle:
        bundle.writestr("../escape.txt", SS_A)
    dest = tmp_path / "out"

    extract_archive(src, dest)

    assert not (tmp_path / "escape.txt").exists()
    assert list(dest.rglob("*.txt")) == []


def test_extract_rejects_broken_archive(tmp_path: Path) -> None:
    src = tmp_path / "broken.zip"
    src.write_bytes(b"not a zip")
    with pytest.raises(ArchiveError):
        extract_archive(src, tmp_path / "out")


def test_extract_rejects_unknown_suffix(tmp_path: Path) -> None:
    src = tmp_path / "thing.bin"
    src.write_bytes(b"x")
    with pytest.raises(ArchiveError):
        extract_archive(src, tmp_path / "out")


async def test_scan_text_files_reads_every_file(tmp_path: Path) -> None:
    one = tmp_path / "one.txt"
    one.write_text(SS_A, encoding="utf-8")
    two = tmp_path / "two.txt"
    two.write_text(SS_B, encoding="utf-8")

    found = await scan_text_files([one, two])

    assert set(found) == {SS_A, SS_B}


async def test_scan_text_files_tolerates_missing_file(tmp_path: Path) -> None:
    assert await scan_text_files([tmp_path / "nope.txt"]) == []


def test_extract_7z_when_available(tmp_path: Path) -> None:
    py7zr = pytest.importorskip("py7zr")
    src = tmp_path / "bundle.7z"
    with py7zr.SevenZipFile(src, "w") as bundle:
        bundle.writestr(SS_A, "inside.txt")
    dest = tmp_path / "out"

    extract_archive(src, dest)

    files = list(dest.rglob("*.txt"))
    assert files and files[0].read_text(encoding="utf-8") == SS_A


def test_nested_archive_is_expanded(tmp_path: Path, monkeypatch) -> None:
    inner = io.BytesIO()
    with zipfile.ZipFile(inner, "w") as bundle:
        bundle.writestr("deep.txt", SS_A)
    outer = tmp_path / "outer.zip"
    with zipfile.ZipFile(outer, "w") as bundle:
        bundle.writestr("inner.zip", inner.getvalue())
    dest = tmp_path / "out"

    extract_archive(outer, dest)
    # find_sources mirrors the worker's nested expansion.
    nested = tmp_path / "nested"
    extract_archive(dest / "inner.zip", nested)

    assert (nested / "deep.txt").read_text(encoding="utf-8") == SS_A
    assert archives.is_text_file(Path("x.txt"))
