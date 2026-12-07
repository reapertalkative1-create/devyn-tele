"""Archive extraction and session-string parsing for bulk imports.

Every common archive format is handled in-process: zip, 7z, rar, tar (with
gzip/bzip2/xz/zstd compression), and single-file gzip/bzip2/xz/zstd/brotli.
Only RAR needs an external tool because the format is proprietary; UnRAR or
7-Zip is located automatically on Windows.

Extraction is bounded (entry count, uncompressed size) and every entry path is
validated so an archive cannot write outside the destination directory.
"""

from __future__ import annotations

import asyncio
import bz2
import gzip
import lzma
import os
import re
import shutil
import tarfile
import zipfile
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

MAX_EXTRACT_BYTES = 1 << 30  # 1 GiB uncompressed in total
MAX_EXTRACT_FILES = 5000
MAX_ARCHIVE_DEPTH = 3
PARALLEL_SCAN_BYTES = 1 << 20  # below this, scanning inline is faster

_ARCHIVE_SUFFIXES = (
    ".zip", ".7z", ".rar", ".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2",
    ".tbz", ".tar.xz", ".txz", ".tar.zst", ".tzst", ".gz", ".bz2", ".xz",
    ".lzma", ".zst", ".zstd", ".br",
)

_TEXT_SUFFIXES = (".txt", ".text", ".csv", ".list", ".ss")

_SESSION_TOKEN = re.compile(r"[A-Za-z0-9_\-+/=]{100,}")


class ArchiveError(Exception):
    """Raised when an archive cannot be read or decompressed."""


def is_archive(path: Path) -> bool:
    name = path.name.lower()
    return any(name.endswith(suffix) for suffix in _ARCHIVE_SUFFIXES)


def is_text_file(path: Path) -> bool:
    return path.suffix.lower() in _TEXT_SUFFIXES


def archive_suffix(path: Path) -> str:
    name = path.name.lower()
    for suffix in sorted(_ARCHIVE_SUFFIXES, key=len, reverse=True):
        if name.endswith(suffix):
            return suffix
    return ""


def _safe_member(name: str) -> bool:
    if not name or name.startswith(("/", "\\")):
        return False
    parts = re.split(r"[\\/]+", name)
    return not any(part == ".." for part in parts)


def _within_budget(dest: Path, written: list[int], files: list[int]) -> None:
    files[0] += 1
    if files[0] > MAX_EXTRACT_FILES:
        raise ArchiveError(f"Tệp nén chứa quá {MAX_EXTRACT_FILES} tệp")
    if written[0] > MAX_EXTRACT_BYTES:
        raise ArchiveError("Tệp nén giải nén ra quá lớn")


def _extract_zip(src: Path, dest: Path) -> None:
    written, files = [0], [0]
    try:
        with zipfile.ZipFile(src) as bundle:
            for info in bundle.infolist():
                if info.is_dir():
                    continue
                if not _safe_member(info.filename):
                    continue
                target = dest / Path(info.filename)
                target.parent.mkdir(parents=True, exist_ok=True)
                try:
                    with bundle.open(info) as reader, open(target, "wb") as writer:
                        while chunk := reader.read(1 << 20):
                            writer.write(chunk)
                            written[0] += len(chunk)
                        written[0] += info.file_size
                except RuntimeError as exc:  # encrypted entry
                    raise ArchiveError("Tệp ZIP có mật khẩu, không hỗ trợ") from exc
                _within_budget(dest, written, files)
    except zipfile.BadZipFile as exc:
        raise ArchiveError("Tệp ZIP hỏng hoặc không hợp lệ") from exc


def _extract_tar(src: Path, dest: Path) -> None:
    written, files = [0], [0]
    try:
        with tarfile.open(src, "r:*") as bundle:
            for member in bundle:
                if not member.isfile() or not _safe_member(member.name):
                    continue
                target = dest / Path(member.name)
                target.parent.mkdir(parents=True, exist_ok=True)
                source = bundle.extractfile(member)
                if source is None:
                    continue
                with source, open(target, "wb") as writer:
                    while chunk := source.read(1 << 20):
                        writer.write(chunk)
                        written[0] += len(chunk)
                _within_budget(dest, written, files)
    except tarfile.TarError as exc:
        raise ArchiveError("Tệp TAR hỏng hoặc không hợp lệ") from exc


def _configure_rarfile() -> None:
    try:
        import rarfile
    except ImportError as exc:  # pragma: no cover - dependency installed by setup
        raise ArchiveError("Thiếu thư viện rarfile để đọc tệp RAR") from exc
    if rarfile.tool_setup():
        return
    candidates = [
        os.environ.get("DEVYN_UNRAR", ""),
        r"C:\Program Files\WinRAR\UnRAR.exe",
        r"C:\Program Files (x86)\WinRAR\UnRAR.exe",
        r"C:\Program Files\7-Zip\7z.exe",
        r"C:\Program Files (x86)\7-Zip\7z.exe",
        shutil.which("unrar") or "",
        shutil.which("7z") or "",
        shutil.which("7zz") or "",
        shutil.which("bsdtar") or "",
    ]
    for tool in candidates:
        if tool and Path(tool).is_file():
            rarfile.UNRAR_TOOL = tool
            try:
                rarfile.tool_setup()
                return
            except Exception:  # pragma: no cover - try the next candidate
                continue
    raise ArchiveError("Không tìm thấy UnRAR/7-Zip để đọc tệp RAR")


def _extract_rar(src: Path, dest: Path) -> None:
    _configure_rarfile()
    import rarfile

    written, files = [0], [0]
    try:
        with rarfile.RarFile(src) as bundle:
            for info in bundle.infolist():
                if info.isdir() or not _safe_member(info.filename):
                    continue
                target = dest / Path(info.filename)
                target.parent.mkdir(parents=True, exist_ok=True)
                with bundle.open(info) as reader, open(target, "wb") as writer:
                    while chunk := reader.read(1 << 20):
                        writer.write(chunk)
                        written[0] += len(chunk)
                _within_budget(dest, written, files)
    except rarfile.Error as exc:
        raise ArchiveError("Tệp RAR hỏng, có mật khẩu hoặc thiếu UnRAR") from exc


def _extract_7z(src: Path, dest: Path) -> None:
    try:
        import py7zr
    except ImportError as exc:  # pragma: no cover - dependency installed by setup
        raise ArchiveError("Thiếu thư viện py7zr để đọc tệp 7z") from exc
    try:
        with py7zr.SevenZipFile(src, mode="r") as bundle:
            names = [name for name in bundle.getnames() if _safe_member(name)]
            if not names:
                return
            bundle.extract(path=dest, targets=names)
    except py7zr.exceptions.PasswordRequired as exc:
        raise ArchiveError("Tệp 7z có mật khẩu, không hỗ trợ") from exc
    except Exception as exc:  # py7zr raises several format-specific errors
        raise ArchiveError("Tệp 7z hỏng hoặc không hợp lệ") from exc


def _extract_zstd(data: bytes) -> bytes:
    """Decompress a zstd frame, using whichever zstd binding is available."""
    try:
        import backports.zstd as zstd
    except ImportError:
        try:
            import zstandard
        except ImportError as exc:  # pragma: no cover - dependency installed by setup
            raise ArchiveError("Thiếu thư viện zstd để đọc tệp .zst") from exc
        return zstandard.ZstdDecompressor().decompress(data, max_output_size=MAX_EXTRACT_BYTES)
    try:
        return zstd.decompress(data)
    except zstd.ZstdError as exc:
        raise ArchiveError("Tệp zstd hỏng hoặc không hợp lệ") from exc


def _write_single(dest: Path, name: str, data: bytes) -> None:
    if len(data) > MAX_EXTRACT_BYTES:
        raise ArchiveError("Tệp nén giải nén ra quá lớn")
    target = dest / name
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(data)


def _single_name(src: Path, suffix: str) -> str:
    name = src.name[: -len(suffix)] if suffix else src.name + ".out"
    if not name:
        name = src.stem or "extracted.txt"
    if not is_text_file(Path(name)):
        name = f"{name}.txt"
    return name


def _extract_stream(src: Path, dest: Path, suffix: str) -> None:
    raw = src.read_bytes()
    try:
        if suffix == ".gz":
            data = gzip.decompress(raw)
        elif suffix in (".bz2", ".tbz", ".tbz2"):
            data = bz2.decompress(raw)
        elif suffix in (".xz", ".txz", ".lzma"):
            data = lzma.decompress(raw)
        elif suffix in (".zst", ".zstd", ".tzst"):
            data = _extract_zstd(raw)
        elif suffix == ".br":
            try:
                import brotli
            except ImportError as exc:  # pragma: no cover - dependency installed by setup
                raise ArchiveError("Thiếu thư viện brotli để đọc tệp .br") from exc
            data = brotli.decompress(raw)
        else:  # pragma: no cover - unreachable
            raise ArchiveError(f"Không hỗ trợ định dạng nén {suffix}")
    except ArchiveError:
        raise
    except Exception as exc:
        raise ArchiveError(f"Tệp nén {suffix} hỏng hoặc không hợp lệ") from exc
    _write_single(dest, _single_name(src, suffix), data)


def extract_archive(src: Path, dest: Path) -> None:
    """Extract *src* into *dest*, picking a reader from the file suffix."""
    dest.mkdir(parents=True, exist_ok=True)
    suffix = archive_suffix(src)
    if not suffix:
        raise ArchiveError(f"Không nhận ra định dạng nén của {src.name}")
    if suffix == ".zip":
        _extract_zip(src, dest)
    elif suffix == ".7z":
        _extract_7z(src, dest)
    elif suffix == ".rar":
        _extract_rar(src, dest)
    elif suffix in (".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz", ".tar.zst", ".tzst"):
        _extract_tar(src, dest)
    else:
        _extract_stream(src, dest, suffix)


def _decode_text(raw: bytes) -> str:
    for encoding in ("utf-8-sig", "utf-16", "utf-8"):
        try:
            return raw.decode(encoding)
        except UnicodeDecodeError:
            continue
    return raw.decode("latin-1", "ignore")


def session_strings(raw: bytes) -> list[str]:
    """Return Telethon session strings found in a text blob.

    Lines may be one string each, or several separated by spaces/commas, so the
    parser scans for long base64 tokens instead of trusting the line layout.
    Deduplicates while keeping the original order.
    """
    seen: set[str] = set()
    out: list[str] = []
    for token in _SESSION_TOKEN.findall(_decode_text(raw)):
        if token in seen:
            continue
        seen.add(token)
        out.append(token)
    return out


def find_sources(root: Path, depth: int = 0) -> list[Path]:
    """List .session and text files under *root*, expanding nested archives."""
    found: list[Path] = []
    try:
        entries = sorted(p for p in root.iterdir() if p.is_file())
    except OSError:
        return found
    for path in entries:
        if path.suffix.lower() == ".session":
            found.append(path)
        elif is_text_file(path):
            found.append(path)
        elif is_archive(path) and depth < MAX_ARCHIVE_DEPTH:
            nested = root / f"_nested_{path.stem}"
            try:
                extract_archive(path, nested)
            except ArchiveError:
                found.append(path)
                continue
            found.extend(find_sources(nested, depth + 1))
    return found


def cleanup_tree(path: Path, attempts: int = 5) -> None:
    """Remove a temp extraction tree, tolerating Windows file locks."""
    import time

    for i in range(attempts):
        try:
            shutil.rmtree(path)
            return
        except FileNotFoundError:
            return
        except OSError:
            if i == attempts - 1:
                return
            time.sleep(0.1 * (i + 1))


def _scan_text_file(path: str) -> list[str]:
    """Read one text file and return its session strings (runs in a process)."""
    try:
        return session_strings(Path(path).read_bytes())
    except OSError:
        return []


def _extract_archive_job(args: tuple[str, str]) -> str:
    """Extract one archive to a directory; returns an error message or ''."""
    src, dest = args
    try:
        extract_archive(Path(src), Path(dest))
        return ""
    except ArchiveError as exc:
        return str(exc)


async def scan_text_files(paths: list[Path]) -> list[str]:
    """Collect session strings from many text files using every CPU core.

    Reading and regex scanning is pure CPU work, so it runs in a process pool
    sized to the core count; the event loop only awaits the results. One bad
    file never aborts the scan.
    """
    if not paths:
        return []
    total = 0
    for path in paths:
        try:
            total += path.stat().st_size
        except OSError:
            continue
    if total <= PARALLEL_SCAN_BYTES or len(paths) == 1:
        found: list[str] = []
        for path in paths:
            found.extend(_scan_text_file(str(path)))
        return found

    workers = min(os.cpu_count() or 1, len(paths))
    loop = asyncio.get_running_loop()
    # A process pool needs a picklable entrypoint; the module-level function is.
    executor = ProcessPoolExecutor(max_workers=workers)
    try:
        tasks = [loop.run_in_executor(executor, _scan_text_file, str(p)) for p in paths]
        found = []
        for result in await asyncio.gather(*tasks, return_exceptions=True):
            if isinstance(result, list):
                found.extend(result)
            elif isinstance(result, BaseException):
                continue
        return found
    except Exception:  # pragma: no cover - blocked/denied subprocess environments
        found = []
        for path in paths:
            found.extend(_scan_text_file(str(path)))
        return found
    finally:
        executor.shutdown(wait=False, cancel_futures=True)


async def extract_archives_parallel(jobs: list[tuple[Path, Path]]) -> list[str]:
    """Decompress several archives at once, one worker process per core.

    Decompression is CPU bound, so running a single archive at a time leaves
    every core but one idle. Each archive runs in its own process; failures are
    returned as messages instead of raising.
    """
    if not jobs:
        return []
    loop = asyncio.get_running_loop()
    workers = max(1, min(os.cpu_count() or 1, len(jobs)))
    executor = ProcessPoolExecutor(max_workers=workers)
    try:
        tasks = [
            loop.run_in_executor(executor, _extract_archive_job, (str(src), str(dest)))
            for src, dest in jobs
        ]
        results = await asyncio.gather(*tasks, return_exceptions=True)
    except Exception:  # pragma: no cover - subprocess unavailable: extract inline
        results = []
        for src, dest in jobs:
            results.append(_extract_archive_job((str(src), str(dest))))
    finally:
        executor.shutdown(wait=False, cancel_futures=True)
    out: list[str] = []
    for result in results:
        if isinstance(result, BaseException):
            out.append(str(result)[:300])
        else:
            out.append(result)
    return out

