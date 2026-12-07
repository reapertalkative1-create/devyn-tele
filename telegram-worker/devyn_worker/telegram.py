"""Telegram account operations built on Telethon.

The module imports Telethon lazily so the HTTP layer and tests can run on
machines where Telethon is not installed (integration tests use a fake).
"""

from __future__ import annotations

import asyncio
import json
import logging
import os
import re
import tempfile
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Protocol

from . import archives
from .config import Settings
from .errors import (
    BadRequest,
    FloodWait,
    NotConfigured,
    NotFound,
    TelegramUnavailable,
    Unauthorized,
    WorkerError,
)
from .peers import PeerRef, parse_ref

log = logging.getLogger("devyn.worker.telegram")

_FLOOD_WAIT = re.compile(r"(?:FLOOD|FLOOD_PREMIUM_WAIT|SLOWMODE_WAIT).*?(\d+)", re.I)

# Bulk import: verifying one session opens a Telegram connection, so the work is
# network bound rather than CPU bound. Scale both the verification semaphore and
# the thread pool that decompresses archives with the machine's core count, so
# every core participates instead of one core doing all the work.
_IMPORT_FILE_TIMEOUT = 60.0


def _cpu_count() -> int:
    return max(1, os.cpu_count() or 1)


def _io_workers() -> int:
    return max(2, min(32, _cpu_count() * 2))


def _import_concurrency() -> int:
    """Parallel session verifications: cores * 8, capped, env-overridable."""
    try:
        override = int(os.environ.get("DEVYN_IMPORT_CONCURRENCY", "0") or 0)
    except ValueError:
        override = 0
    if override > 0:
        return max(1, min(override, 256))
    return max(8, min(64, _cpu_count() * 8))


def _forward_concurrency() -> int:
    """Parallel target deliveries inside one job: cores * 2, capped.

    Forwarding is network bound, but several sockets in flight keep the loop,
    the TLS layer and the AES cipher busy on more than one core. Defaults to the
    core count so a machine with more cores finishes a job proportionally
    faster; ``DEVYN_FORWARD_CONCURRENCY`` overrides it (Telegram flood limits
    are per account, so keep it modest for big target lists).
    """
    try:
        override = int(os.environ.get("DEVYN_FORWARD_CONCURRENCY", "0") or 0)
    except ValueError:
        override = 0
    if override > 0:
        return max(1, min(override, 64))
    return max(2, min(16, _cpu_count() * 2))


def _import_failure(src: Path, error: str) -> dict[str, Any]:
    return {
        "sessionId": src.stem,
        "source": str(src),
        "ok": False,
        "authorized": False,
        "username": "",
        "userId": 0,
        "phone": src.stem,
        "error": error[:300],
        "sessionString": "",
    }


def _string_failure(index: int, value: str, error: str) -> dict[str, Any]:
    return {
        "sessionId": f"string-{index}",
        "source": f"SS #{index}",
        "ok": False,
        "authorized": False,
        "username": "",
        "userId": 0,
        "phone": "",
        "error": error[:300],
        "sessionString": value,
    }


def _import_snapshot(job: dict[str, Any]) -> dict[str, Any]:
    """Return a job snapshot without the background task handle."""
    return {k: v for k, v in job.items() if k != "task"}


def _is_flood(exc: Exception) -> int:
    """Return the flood-wait seconds encoded in a Telethon error, else 0."""
    match = _FLOOD_WAIT.search(str(exc))
    if match:
        return max(1, int(match.group(1)))
    name = type(exc).__name__
    if "Flood" in name:
        seconds = getattr(exc, "seconds", 0)
        return max(1, int(seconds or 30))
    return 0


def _translate(exc: Exception) -> Exception:
    text = str(exc)
    name = type(exc).__name__
    wait = _is_flood(exc)
    if wait:
        return FloodWait(wait)
    if "AuthKeyUnregistered" in name or "SessionRevoked" in name or "UserDeactivated" in name:
        return Unauthorized("Phiên Telegram không còn hiệu lực, hãy đăng nhập lại")
    if "PhoneCodeInvalid" in name:
        return BadRequest("Mã đăng nhập không đúng")
    if "PhoneCodeExpired" in name:
        return BadRequest("Mã đăng nhập đã hết hạn, hãy gửi lại")
    if "PasswordHashInvalid" in name:
        return BadRequest("Mật khẩu 2FA không đúng")
    if "UsernameNotOccupied" in name or "UsernameInvalid" in name or "ChannelInvalid" in name:
        return NotFound("Không tìm thấy nhóm/kênh này")
    if "ChannelPrivate" in name or "ChatAdminRequired" in name or "ChatWriteForbidden" in name:
        return BadRequest("Tài khoản không có quyền gửi vào nhóm/kênh này")
    if "ApiIdInvalid" in name:
        return BadRequest("API ID/Hash không hợp lệ")
    log.warning("unmapped telegram error %s: %s", name, text)
    return TelegramUnavailable(f"Lỗi Telegram: {text[:200]}")


def _is_file_lock(exc: BaseException) -> bool:
    """Windows raises WinError 32/33 when a SQLite session file is still open."""
    return isinstance(exc, PermissionError) or getattr(exc, "winerror", 0) in (32, 33)


def _remove_quietly(path: Path, attempts: int = 5) -> bool:
    """Delete a file, tolerating the short Windows window where SQLite still
    holds the handle after the client disconnects."""
    for i in range(attempts):
        try:
            path.unlink(missing_ok=True)
            return True
        except OSError:
            if i == attempts - 1:
                return False
            time.sleep(0.05 * (i + 1))
    return False


def _read_session_file(src: Path) -> tuple[int, str, int, bytes] | None:
    """Read dc id/address/port/auth key from a Telethon .session SQLite file.

    Telethon bumps its on-disk schema between releases (v7 has five columns,
    newer builds add tmp_auth_key), so opening the file with the installed
    Telethon would fail. Reading the columns by name works for both and lets
    us rebuild a session the current library can open.
    """
    import sqlite3

    try:
        uri = f"file:{src.as_posix()}?mode=ro"
        con = sqlite3.connect(uri, uri=True, timeout=5)
    except Exception:
        return None
    try:
        row = con.execute(
            "select dc_id, server_address, port, auth_key from sessions limit 1"
        ).fetchone()
    except Exception:
        return None
    finally:
        try:
            con.close()
        except Exception:  # pragma: no cover - best effort
            pass
    if not row:
        return None
    dc_id, address, port, key = row
    if not key or not address or not dc_id:
        return None
    return int(dc_id), str(address), int(port or 443), bytes(key)


def _session_string(dc_id: int, address: str, port: int, key: bytes) -> str:
    """Encode dc/address/port/auth key as a Telethon StringSession string."""
    import base64
    import ipaddress
    import struct

    ip = ipaddress.ip_address(address).packed
    payload = struct.pack(f">B{len(ip)}sH256s", int(dc_id), ip, int(port or 443), key)
    return "1" + base64.urlsafe_b64encode(payload).decode("ascii")


def _installed_session_version() -> int:
    """Schema version the installed Telethon writes (0 when unavailable)."""
    try:
        from telethon.sessions import sqlite as telethon_sqlite

        return int(getattr(telethon_sqlite, "CURRENT_VERSION", 0) or 0)
    except Exception:  # pragma: no cover - defensive
        return 0


def _session_schema_version(src: Path) -> int:
    """Return the on-disk Telethon session schema version, or 0 if unreadable."""
    import sqlite3

    try:
        con = sqlite3.connect(f"file:{src.as_posix()}?mode=ro", uri=True, timeout=5)
    except Exception:
        return 0
    try:
        row = con.execute("select version from version").fetchone()
    except Exception:
        return 0
    finally:
        try:
            con.close()
        except Exception:  # pragma: no cover - best effort
            pass
    try:
        return int(row[0]) if row else 0
    except (TypeError, ValueError):
        return 0


def _rewrite_session_file(dest: Path, data: tuple[int, str, int, bytes]) -> bool:
    """Rewrite a session file in the installed Telethon's schema.

    Session files created by a newer Telethon (schema v8) cannot be opened by
    an older one (v7 expects five columns), and a session dir may hold files
    from either. Reading dc/address/port/auth key by column name and writing a
    fresh file lets the current library open it again.
    """
    from telethon.crypto import AuthKey
    from telethon.sessions import SQLiteSession

    dc_id, address, port, key = data
    for suffix in ("", "-journal", "-wal", "-shm"):
        _remove_quietly(Path(f"{dest}{suffix}"), attempts=10)
    session = None
    try:
        session = SQLiteSession(str(dest))
        session.set_dc(int(dc_id), str(address), int(port or 443))
        session.auth_key = AuthKey(key)
        session.save()
        return True
    except Exception as exc:  # pragma: no cover - defensive
        log.warning("cannot rewrite session %s: %s", dest.name, exc)
        return False
    finally:
        if session is not None:
            try:
                session.close()
            except Exception:  # pragma: no cover - best effort
                pass


def _credentials_path(settings: Settings) -> Path:
    return settings.session_dir.parent / "telegram-credentials.json"


def _load_api_credentials(settings: Settings) -> tuple[int, str]:
    """Return runtime API credentials, preferring the saved JSON over .env."""
    try:
        raw = _credentials_path(settings).read_text(encoding="utf-8")
        data = json.loads(raw)
        api_id = int(data.get("apiId") or 0)
        api_hash = str(data.get("apiHash") or "").strip()
        if api_id > 0 and api_hash:
            return api_id, api_hash
    except (OSError, ValueError, TypeError):
        pass
    return settings.api_id, settings.api_hash


def _save_api_credentials(settings: Settings, api_id: int, api_hash: str) -> None:
    path = _credentials_path(settings)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(
        json.dumps({"apiId": api_id, "apiHash": api_hash}, indent=2),
        encoding="utf-8",
    )
    try:
        os.chmod(path, 0o600)
    except OSError:  # pragma: no cover - platform dependent
        pass


def _has_saved_api(settings: Settings) -> bool:
    try:
        return _credentials_path(settings).is_file()
    except OSError:  # pragma: no cover - best effort
        return False


def _mask_hash(api_hash: str) -> str:
    value = (api_hash or "").strip()
    if not value:
        return ""
    if len(value) <= 8:
        return "*" * len(value)
    return f"{value[:4]}{'*' * (len(value) - 8)}{value[-4:]}"


def _safe_bool(check: Any) -> bool:
    """Evaluate a maybe-async predicate like client.is_user_authorized()."""
    try:
        result = check() if callable(check) else check
    except Exception:  # pragma: no cover - client unavailable
        return False
    if asyncio.iscoroutine(result):
        result.close()
        return False
    return bool(result)


@dataclass(slots=True)
class AuthState:
    stage: str = "idle"
    phone: str = ""
    need_code: bool = False
    need_password: bool = False
    session_id: str = ""
    username: str = ""
    user_id: int = 0
    last_error: str = ""

    def to_json(self) -> dict[str, Any]:
        return {
            "stage": self.stage,
            "phone": self.phone,
            "needCode": self.need_code,
            "needPassword": self.need_password,
            "sessionId": self.session_id,
            "username": self.username,
            "userId": self.user_id,
            "lastError": self.last_error,
        }


@dataclass(slots=True)
class TargetOutcome:
    target: str
    status: str = "pending"
    forwarded: int = 0
    error: str = ""

    def to_json(self) -> dict[str, Any]:
        return {
            "target": self.target,
            "status": self.status,
            "forwarded": self.forwarded,
            "error": self.error,
        }


@dataclass(slots=True)
class ForwardJob:
    job_id: str
    session_id: str
    source: str
    targets: list[str]
    fetch_last: int = 0
    message_ids: list[int] = field(default_factory=list)
    join: bool = False
    drop_author: bool = False
    silent: bool = False
    stop_on_error: bool = False
    delay_ms: int = 4000
    max_per_minute: int = 20
    status: str = "running"
    done: int = 0
    failed: int = 0
    outcomes: list[TargetOutcome] = field(default_factory=list)
    error: str = ""
    task: asyncio.Task | None = field(default=None, repr=False)

    def to_json(self) -> dict[str, Any]:
        return {
            "jobId": self.job_id,
            "status": self.status,
            "done": self.done,
            "failed": self.failed,
            "error": self.error,
            "targets": [o.to_json() for o in self.outcomes],
        }


class TelegramService(Protocol):
    def status(self) -> dict[str, Any]: ...
    def config(self) -> dict[str, Any]: ...
    async def set_config(self, api_id: int, api_hash: str) -> dict[str, Any]: ...
    def sessions(self) -> list[dict[str, Any]]: ...
    async def add_session_string(self, session_string: str, session_id: str = "") -> AuthState: ...
    async def import_session_files(self, directory: str, limit: int = 1000) -> list[dict[str, Any]]: ...
    async def start_import_session_files(
        self, directory: str, limit: int = 1000, cleanup_path: Path | None = None
    ) -> dict[str, Any]: ...
    def import_job(self, job_id: str) -> dict[str, Any]: ...
    async def send_code(self, phone: str, session_id: str) -> AuthState: ...
    async def sign_in(self, code: str, session_id: str) -> AuthState: ...
    async def password(self, password: str, session_id: str) -> AuthState: ...
    async def logout(self, session_id: str = "") -> None: ...
    async def start_forward(self, job: ForwardJob) -> ForwardJob: ...
    def forward_status(self, job_id: str) -> ForwardJob: ...
    async def cancel_forward(self, job_id: str) -> bool: ...


class TelethonService:
    """Real Telegram integration backed by Telethon.

    One TelegramClient is kept per session id so several accounts can stay
    logged in at the same time. The API ID/Hash can be supplied at runtime,
    persisted next to the sessions, and override the .env values once set.
    """

    def __init__(self, settings: Settings) -> None:
        self._settings = settings
        self._clients: dict[str, Any] = {}
        self._pending: dict[str, Any] = {}
        self._phases: dict[str, dict[str, Any]] = {}
        self._auth = AuthState()
        self._jobs: dict[str, ForwardJob] = {}
        self._import_jobs: dict[str, dict[str, Any]] = {}
        self._temp_dirs: list[Path] = []
        self._upload_files: list[Path] = []
        self._lock = asyncio.Lock()
        self._api = _load_api_credentials(settings)

    # -- credentials -----------------------------------------------------
    def config(self) -> dict[str, Any]:
        api_id, api_hash = self._api
        return {
            "configured": bool(api_id > 0 and api_hash),
            "apiId": api_id,
            "apiHash": _mask_hash(api_hash),
            "source": "saved" if _has_saved_api(self._settings) else ("env" if self._settings.configured else "none"),
            "fromEnv": self._settings.configured,
        }

    async def set_config(self, api_id: int, api_hash: str) -> dict[str, Any]:
        api_hash = (api_hash or "").strip()
        if api_id <= 0:
            raise BadRequest("API ID phải là số dương")
        if len(api_hash) < 16 or len(api_hash) > 64:
            raise BadRequest("API Hash không hợp lệ (32 ký tự hex từ my.telegram.org)")
        if not re.fullmatch(r"[0-9a-fA-F]+", api_hash):
            raise BadRequest("API Hash chỉ gồm ký tự hex")
        if (api_id, api_hash) == self._api:
            return self.config()
        async with self._lock:
            await self._disconnect_all()
            self._api = (api_id, api_hash)
            _save_api_credentials(self._settings, api_id, api_hash)
            self._phases.clear()
            self._pending.clear()
            self._auth = AuthState()
        log.info("telegram api credentials updated api_id=%s", api_id)
        return self.config()

    def _require_config(self) -> None:
        api_id, api_hash = self._api
        if not (api_id > 0 and api_hash):
            raise NotConfigured(
                "Chưa cấu hình API ID/Hash. Nhập tại trang Tài khoản (lấy ở my.telegram.org)."
            )

    def _session_path(self, session_id: str) -> Path:
        name = (session_id or "default").strip()
        if not re.fullmatch(r"[A-Za-z0-9_.-]{1,64}", name):
            raise BadRequest("Session ID không hợp lệ")
        return self._settings.session_dir / f"{name}.session"

    def _new_client(self, sid: str) -> Any:
        from telethon import TelegramClient  # local import keeps startup cheap

        path = self._session_path(sid)
        path.parent.mkdir(parents=True, exist_ok=True)
        api_id, api_hash = self._api
        return TelegramClient(str(path), api_id, api_hash)

    async def _client_for(self, sid: str) -> Any:
        client = self._clients.get(sid)
        if client is None:
            client = self._new_client(sid)
            self._clients[sid] = client
        if not client.is_connected():
            await client.connect()
        return client

    async def _disconnect_session(self, sid: str) -> None:
        client = self._clients.pop(sid, None)
        if client is None:
            return
        try:
            await client.disconnect()
        except Exception:  # pragma: no cover - best effort
            pass
        # disconnect() leaves the SQLiteSession handle open, which keeps the
        # file locked on Windows and blocks repairing/removing it.
        session = getattr(client, "session", None)
        close = getattr(session, "close", None)
        if callable(close):
            try:
                close()
            except Exception:  # pragma: no cover - best effort
                pass

    async def _disconnect_all(self) -> None:
        for sid in list(self._clients):
            await self._disconnect_session(sid)

    async def hydrate(self) -> None:
        """Reconnect stored sessions at startup so live status survives restarts."""
        api_id, api_hash = self._api
        if not (api_id > 0 and api_hash):
            return
        try:
            files = sorted(self._settings.session_dir.glob("*.session"))
        except OSError:
            return
        for path in files:
            sid = path.stem
            if sid in self._phases:
                continue
            # Repair before constructing the client: Telethon opens the file in
            # its constructor, and a failed open leaves the handle locked, which
            # would block the rewrite on Windows.
            self._repair_if_outdated(path)
            try:
                client = await self._client_for(sid)
                authorized = await client.is_user_authorized()
                username, user_id = "", 0
                if authorized:
                    me = await client.get_me()
                    username = getattr(me, "username", "") or ""
                    user_id = int(getattr(me, "id", 0) or 0)
                self._set_phase(sid, authorized=authorized, username=username, userId=user_id)
            except Exception as exc:  # pragma: no cover - one bad session must not stop startup
                log.warning("cannot hydrate session %s: %s", sid, exc)
                await self._disconnect_session(sid)

    def _repair_if_outdated(self, path: Path) -> bool:
        """Rewrite a session file only when the installed Telethon can't open it.

        Newer builds write a schema (v8 adds ``tmp_auth_key``) that an older
        Telethon cannot unpack, and unpacking fails outright instead of
        upgrading. Files at or below the installed version are left alone:
        Telethon upgrades its own older schemas.
        """
        installed = _installed_session_version()
        if installed <= 0:
            return False
        version = _session_schema_version(path)
        if version <= installed:
            return False
        return self._repair_session_file(path)

    def _repair_session_file(self, path: Path) -> bool:
        """Rebuild a stored session file the installed Telethon can open.

        Older builds wrote schema v8 files with a ``tmp_auth_key`` column that
        Telethon 1.42 (v7) cannot unpack. The auth key is still readable by
        column name, so the file is rewritten in the current schema.
        """
        data = _read_session_file(path)
        if data is None:
            return False
        if not _rewrite_session_file(path, data):
            return False
        log.info("repaired session file %s for the installed Telethon", path.name)
        return True

    # -- sessions --------------------------------------------------------
    def _session_ids(self) -> list[str]:
        try:
            files = sorted(self._settings.session_dir.glob("*.session"))
        except OSError:
            files = []
        ids = [p.stem for p in files]
        for sid in self._phases:
            if sid not in ids:
                ids.append(sid)
        return ids

    def sessions(self) -> list[dict[str, Any]]:
        out: list[dict[str, Any]] = []
        for sid in self._session_ids():
            client = self._clients.get(sid)
            phase = self._phases.get(sid)
            known = phase is not None
            phase = phase or {}
            out.append(
                {
                    "sessionId": sid,
                    "known": known,
                    "connected": bool(client is not None and _safe_bool(client.is_connected)),
                    "authorized": bool(phase.get("authorized", False)),
                    "username": phase.get("username", ""),
                    "userId": phase.get("userId", 0),
                    "phone": phase.get("phone", ""),
                }
            )
        return out

    # -- status ----------------------------------------------------------
    def status(self) -> dict[str, Any]:
        api_id, api_hash = self._api
        configured = bool(api_id > 0 and api_hash)
        authorized = [sid for sid, p in self._phases.items() if p.get("authorized")]
        connected = [sid for sid, c in self._clients.items() if _safe_bool(c.is_connected)]
        primary_sid = self._auth.session_id or (authorized[0] if authorized else "")
        primary = self._phases.get(primary_sid, {})
        return {
            "ok": True,
            "configured": configured,
            "connected": bool(connected),
            "authorized": bool(authorized),
            "activeSessions": len(authorized),
            "connectedSessions": len(connected),
            "username": primary.get("username", self._auth.username),
            "userId": primary.get("userId", self._auth.user_id),
            "lastError": self._auth.last_error,
        }

    # -- auth ------------------------------------------------------------
    def _set_phase(self, sid: str, **fields: Any) -> dict[str, Any]:
        phase = self._phases.setdefault(sid, {"phone": "", "username": "", "userId": 0, "authorized": False})
        phase.update({k: v for k, v in fields.items() if v is not None})
        return phase

    def _state_for(self, sid: str, stage: str, **kw: Any) -> AuthState:
        phase = self._phases.get(sid) or {}
        self._auth = AuthState(
            stage=stage,
            phone=phase.get("phone", ""),
            session_id=sid,
            username=phase.get("username", ""),
            user_id=int(phase.get("userId", 0) or 0),
            **kw,
        )
        return self._auth

    async def add_session_string(self, session_string: str, session_id: str = "") -> AuthState:
        """Import a Telethon StringSession and persist it as a file session."""
        raw = (session_string or "").strip()
        if not raw:
            raise BadRequest("Session string trống")
        if len(raw) < 32:
            raise BadRequest("Session string quá ngắn, không hợp lệ")
        self._require_config()
        sid = (session_id or "").strip() or f"acct-{int(time.time() * 1000) % 10**10}"
        self._session_path(sid)
        from telethon import TelegramClient
        from telethon.sessions import StringSession

        api_id, api_hash = self._api
        async with self._lock:
            try:
                source = StringSession(raw)
                temp = TelegramClient(source, api_id, api_hash)
            except Exception as exc:
                raise BadRequest("Session string không hợp lệ") from exc
            try:
                await temp.connect()
                if not await temp.is_user_authorized():
                    raise BadRequest("Session string đã hết hiệu lực, hãy lấy lại")
                me = await temp.get_me()
                dest = self._new_client(sid)
                await dest.connect()
                dest.session.set_dc(source.dc_id, source.server_address, source.port)
                dest.session.auth_key = source.auth_key
                dest.session.save()
                self._clients[sid] = dest
            except Exception as exc:
                if isinstance(exc, BadRequest):
                    raise
                raise _translate(exc) from exc
            finally:
                try:
                    await temp.disconnect()
                except Exception:  # pragma: no cover
                    pass
            self._set_phase(
                sid,
                authorized=True,
                phone="",
                username=getattr(me, "username", "") or "",
                userId=int(getattr(me, "id", 0) or 0),
            )
            state = self._state_for(sid, "ready", need_code=False, need_password=False)
            log.info("telegram session imported sid=%s user=%s", sid, state.username or state.user_id)
            return state

    def _session_files(self, directory: str, limit: int) -> tuple[Path, list[Path]]:
        raw = (directory or "").strip().strip('"')
        if not raw:
            raise BadRequest("Đường dẫn thư mục trống")
        folder = Path(raw).expanduser()
        if not folder.is_absolute():
            raise BadRequest("Cần đường dẫn tuyệt đối tới thư mục hoặc tệp")
        if not folder.exists():
            raise BadRequest(f"Không tìm thấy đường dẫn: {raw}")
        self._require_config()
        try:
            if folder.is_file():
                files = [folder]
            else:
                files = sorted(p for p in folder.iterdir() if p.is_file())
        except OSError as exc:
            raise BadRequest(f"Không đọc được đường dẫn: {raw}") from exc
        if not files:
            raise BadRequest("Không có tệp .session, .txt hay tệp nén nào")
        cap = max(1, min(int(limit or 1000), 5000))
        return folder if folder.is_dir() else folder.parent, files[:cap]

    async def _collect_sources(self, folder: Path, files: list[Path]) -> tuple[list[Path], list[Path]]:
        """Split inputs into .session files and text files, expanding archives.

        Archives are decompressed in parallel across CPU cores and any archive
        nested inside another is expanded too, so a folder or a single archive
        can be handed over as-is.
        """
        session_paths: list[Path] = []
        text_paths: list[Path] = []
        archive_paths: list[Path] = []

        def classify(path: Path) -> None:
            if path.suffix.lower() == ".session":
                session_paths.append(path)
            elif archives.is_text_file(path):
                text_paths.append(path)
            elif archives.is_archive(path):
                archive_paths.append(path)

        for path in files:
            classify(path)

        if archive_paths:
            root = Path(tempfile.mkdtemp(prefix="devyn-import-"))
            jobs = [(src, root / f"a{i}") for i, src in enumerate(archive_paths)]
            errors = await archives.extract_archives_parallel(jobs)
            for (src, dest), error in zip(jobs, errors):
                if error:
                    log.warning("cannot extract archive %s: %s", src, error)
                    continue
                session_paths.extend(p for p in dest.rglob("*.session") if p.is_file())
                text_paths.extend(
                    p for p in dest.rglob("*")
                    if p.is_file() and archives.is_text_file(p)
                )
            self._temp_dirs.append(root)

        if not session_paths and not text_paths:
            raise BadRequest(
                "Không tìm thấy file .session hoặc file SS (.txt) trong đường dẫn/tệp nén"
            )
        return session_paths, text_paths

    async def _session_files_bulk(self, directory: str, limit: int) -> tuple[list[Path], list[str]]:
        folder, files = self._session_files(directory, limit)
        session_paths, text_paths = await self._collect_sources(folder, files)
        strings = await archives.scan_text_files(text_paths)
        # The same string may appear in several files; import it once.
        unique: list[str] = []
        seen: set[str] = set()
        for value in strings:
            if value not in seen:
                seen.add(value)
                unique.append(value)
        return session_paths, unique

    async def import_session_files(self, directory: str, limit: int = 1000) -> list[dict[str, Any]]:
        """Import every Telethon ``.session`` file and SS text file in *directory*."""
        session_paths, strings = await self._session_files_bulk(directory, limit)
        results: list[dict[str, Any]] = []
        for src in session_paths:
            results.append(await self._import_session_file_safe(src))
        for index, value in enumerate(strings, start=1):
            try:
                results.append(
                    await asyncio.wait_for(
                        self._import_string(value, index), timeout=_IMPORT_FILE_TIMEOUT
                    )
                )
            except asyncio.TimeoutError:
                results.append(_string_failure(index, value, "Quá thời gian chờ Telegram phản hồi"))
            except Exception as exc:
                results.append(_string_failure(index, value, _translate(exc).message[:300]))
        self._cleanup_temp()
        log.info("telegram imported %d/%d sources", sum(r["ok"] for r in results), len(results))
        return results

    async def start_import_session_files(
        self,
        directory: str,
        limit: int = 1000,
        cleanup_path: Path | None = None,
    ) -> dict[str, Any]:
        """Start a background bulk import and return its job snapshot.

        Verifying a session opens a Telegram connection, so a folder of many
        files easily outlives the backend's worker timeout. The work runs in
        the background and the caller polls the job instead.
        """
        session_paths, strings = await self._session_files_bulk(directory, limit)
        job_id = f"import-{int(time.time() * 1000) % 10**12}"
        job: dict[str, Any] = {
            "jobId": job_id,
            "directory": str(directory),
            "status": "running",
            "total": len(session_paths) + len(strings),
            "done": 0,
            "imported": 0,
            "failed": 0,
            "results": [],
            "error": "",
        }
        self._import_jobs[job_id] = job
        if cleanup_path is not None:
            self._upload_files.append(cleanup_path)
        job["task"] = asyncio.create_task(
            self._run_import(Path(str(directory)), session_paths, strings, job)
        )
        log.info(
            "telegram import job %s started: %d .session files, %d strings from %s",
            job_id, len(session_paths), len(strings), directory,
        )
        return _import_snapshot(job)

    def import_job(self, job_id: str) -> dict[str, Any]:
        job = self._import_jobs.get(job_id)
        if job is None:
            raise NotFound("Không tìm thấy tiến trình nhập session")
        return _import_snapshot(job)

    def _cleanup_temp(self) -> None:
        while self._temp_dirs:
            archives.cleanup_tree(self._temp_dirs.pop())
        while self._upload_files:
            self._upload_files.pop().unlink(missing_ok=True)

    async def _run_import(
        self,
        folder: Path,
        files: list[Path],
        strings: list[str],
        job: dict[str, Any],
    ) -> None:
        sem = asyncio.Semaphore(_import_concurrency())

        def record(entry: dict[str, Any]) -> None:
            job["results"].append(entry)
            job["done"] += 1
            job["imported"] += 1 if entry["ok"] else 0
            job["failed"] += 0 if entry["ok"] else 1

        async def one(src: Path) -> None:
            async with sem:
                try:
                    entry = await asyncio.wait_for(
                        self._import_session_file(src), timeout=_IMPORT_FILE_TIMEOUT
                    )
                except asyncio.TimeoutError:
                    entry = _import_failure(src, "Quá thời gian chờ Telegram phản hồi")
                except Exception as exc:  # pragma: no cover - defensive
                    log.warning("cannot import session file %s: %s", src, exc)
                    entry = _import_failure(src, _translate(exc).message[:300])
                record(entry)

        async def one_string(index: int, value: str) -> None:
            async with sem:
                try:
                    entry = await asyncio.wait_for(
                        self._import_string(value, index), timeout=_IMPORT_FILE_TIMEOUT
                    )
                except asyncio.TimeoutError:
                    entry = _string_failure(index, value, "Quá thời gian chờ Telegram phản hồi")
                except Exception as exc:  # pragma: no cover - defensive
                    log.warning("cannot import session string #%d: %s", index, exc)
                    entry = _string_failure(index, value, _translate(exc).message[:300])
                record(entry)

        try:
            await asyncio.gather(
                *(one(src) for src in files),
                *(one_string(i + 1, value) for i, value in enumerate(strings)),
            )
        except Exception as exc:  # pragma: no cover - defensive
            job["error"] = str(exc)[:300]
        finally:
            job["status"] = "completed"
            job["results"].sort(key=lambda item: item.get("source", ""))
            self._cleanup_temp()
            log.info(
                "telegram import job %s finished %d/%d sources from %s",
                job["jobId"], job["imported"], job["total"], folder,
            )

    async def _import_string(self, value: str, index: int) -> dict[str, Any]:
        """Verify one session string and register it as a worker session."""
        sid = f"acct-{int(time.time() * 1000) % 10**10}-{index}"
        entry: dict[str, Any] = {
            "sessionId": sid,
            "source": f"SS #{index}",
            "ok": False,
            "authorized": False,
            "username": "",
            "userId": 0,
            "phone": "",
            "error": "",
            "sessionString": value,
        }
        try:
            sid = await self._attach_session_string(value, sid)
        except Exception as exc:
            entry["error"] = (
                exc.message if isinstance(exc, WorkerError) else _translate(exc).message
            )[:300]
            return entry
        phone = (self._phases.get(sid) or {}).get("phone", "")
        username = (self._phases.get(sid) or {}).get("username", "")
        entry.update(
            sessionId=sid, ok=True, authorized=True,
            username=username, phone=phone,
        )
        return entry

    async def _attach_session_string(self, value: str, sid: str) -> str:
        from telethon import TelegramClient
        from telethon.sessions import StringSession

        api_id, api_hash = self._api
        try:
            source = StringSession(value)
        except Exception as exc:
            raise BadRequest("Session string không hợp lệ") from exc
        temp = TelegramClient(StringSession(StringSession.save(source)), api_id, api_hash)
        try:
            await temp.connect()
            if not await temp.is_user_authorized():
                raise Unauthorized("Phiên không còn hiệu lực")
            me = await temp.get_me()
            dest = self._new_client(sid)
            await dest.connect()
            dest.session.set_dc(source.dc_id, source.server_address, source.port)
            dest.session.auth_key = source.auth_key
            dest.session.save()
            self._clients[sid] = dest
        except Exception:
            await self._disconnect_session(sid)
            raise
        finally:
            try:
                await temp.disconnect()
            except Exception:  # pragma: no cover
                pass
        self._set_phase(
            sid,
            authorized=True,
            phone=str(getattr(me, "phone", "") or ""),
            username=getattr(me, "username", "") or "",
            userId=int(getattr(me, "id", 0) or 0),
        )
        return sid

    async def _import_session_file_safe(self, src: Path) -> dict[str, Any]:
        try:
            return await asyncio.wait_for(self._import_session_file(src), timeout=_IMPORT_FILE_TIMEOUT)
        except asyncio.TimeoutError:
            return _import_failure(src, "Quá thời gian chờ Telegram phản hồi")
        except Exception as exc:
            log.warning("cannot import session file %s: %s", src, exc)
            return _import_failure(src, _translate(exc).message[:300])

    async def _import_session_file(self, src: Path) -> dict[str, Any]:
        base = src.stem.strip()
        if not re.fullmatch(r"[A-Za-z0-9_.-]{1,64}", base):
            base = f"acct-{int(time.time() * 1000) % 10**10}"
        entry: dict[str, Any] = {
            "sessionId": base,
            "source": str(src),
            "ok": False,
            "authorized": False,
            "username": "",
            "userId": 0,
            "phone": src.stem.strip(),
            "error": "",
            "sessionString": "",
        }

        data = _read_session_file(src)
        if data is not None:
            dc_id, address, port, key = data
            try:
                entry["sessionString"] = _session_string(dc_id, address, port, key)
            except Exception:  # pragma: no cover - malformed address
                entry["sessionString"] = ""

        sid = base
        if sid in self._clients or (self._settings.session_dir / f"{sid}.session").exists():
            sid = self._fresh_session_id(base)

        ok, error, me = await self._attach_session_file(src, sid, data)
        if not ok and ("bị giữ" in error or "being used" in error):
            sid = self._fresh_session_id(base)
            ok, error, me = await self._attach_session_file(src, sid, data)
        if not ok:
            entry["error"] = error[:300]
            return entry
        phone = str(getattr(me, "phone", "") or "") or src.stem.strip()
        username = getattr(me, "username", "") or ""
        user_id = int(getattr(me, "id", 0) or 0)
        self._set_phase(sid, authorized=True, phone=phone, username=username, userId=user_id)
        entry.update(
            sessionId=sid, ok=True, authorized=True,
            username=username, userId=user_id, phone=phone,
        )
        return entry

    async def _attach_session_file(
        self,
        src: Path,
        sid: str,
        data: tuple[int, str, int, bytes] | None = None,
    ) -> tuple[bool, str, Any]:
        """Create a worker session *sid* from the auth key inside *src*."""
        dest = self._settings.session_dir / f"{sid}.session"
        try:
            if data is None:
                data = _read_session_file(src)
            if data is None:
                raise BadRequest("File không phải session Telethon hợp lệ")
            dc_id, address, port, key = data
            from telethon.crypto import AuthKey

            await self._disconnect_session(sid)
            dest.parent.mkdir(parents=True, exist_ok=True)
            if dest.exists():
                if not _remove_quietly(dest, attempts=10):
                    raise BadRequest(f"File session đang bị giữ bởi tiến trình khác: {dest.name}")
            client = self._new_client(sid)
            self._clients[sid] = client
            session = getattr(client, "session", None)
            if session is not None:
                session.set_dc(dc_id, address, port)
                session.auth_key = AuthKey(key)
                session.save()
            await client.connect()
            if not await client.is_user_authorized():
                raise Unauthorized("Phiên không còn hiệu lực")
            return True, "", await client.get_me()
        except Exception as exc:
            await self._disconnect_session(sid)
            for suffix in ("", "-journal", "-wal", "-shm"):
                _remove_quietly(Path(f"{dest}{suffix}"), attempts=10)
            if isinstance(exc, WorkerError):
                return False, exc.message, None
            translated = _translate(exc)
            return False, getattr(translated, "message", str(translated)), None

    def _fresh_session_id(self, base: str) -> str:
        stem = base[:48].rstrip("._-") or "acct"
        for _ in range(6):
            sid = f"{stem}-{int(time.time() * 1000) % 10**9}"
            if sid not in self._clients and not (self._settings.session_dir / f"{sid}.session").exists():
                return sid
        return f"acct-{time.time_ns() % 10**12}"

    async def send_code(self, phone: str, session_id: str) -> AuthState:
        phone = (phone or "").strip()
        if len(phone) < 6:
            raise BadRequest("Số điện thoại không hợp lệ")
        sid = (session_id or "").strip() or f"acct-{int(time.time())}"
        self._session_path(sid)  # validate the id early
        self._require_config()
        async with self._lock:
            try:
                client = await self._client_for(sid)
                if await client.is_user_authorized():
                    me = await client.get_me()
                    self._set_phase(
                        sid,
                        phone=phone,
                        authorized=True,
                        username=getattr(me, "username", "") or "",
                        userId=int(getattr(me, "id", 0) or 0),
                    )
                    return self._state_for(sid, "ready", need_code=False)
                sent = await client.send_code_request(phone)
                self._pending[sid] = sent.phone_code_hash
                self._set_phase(sid, phone=phone, authorized=False)
                return self._state_for(sid, "code_sent", need_code=True)
            except Exception as exc:
                self._auth.last_error = str(exc)[:300]
                raise _translate(exc) from exc

    async def sign_in(self, code: str, session_id: str) -> AuthState:
        code = (code or "").strip().replace(" ", "").replace("-", "")
        if not code.isdigit():
            raise BadRequest("Mã đăng nhập chỉ gồm chữ số")
        sid = (session_id or self._auth.session_id or "").strip()
        if not sid or sid not in self._pending:
            raise BadRequest("Chưa yêu cầu gửi mã cho phiên này")
        client = await self._client_for(sid)
        phone = (self._phases.get(sid) or {}).get("phone", "")
        try:
            await client.sign_in(phone=phone, code=code, phone_code_hash=self._pending[sid])
        except Exception as exc:
            if type(exc).__name__ == "SessionPasswordNeededError":
                self._set_phase(sid, authorized=False)
                return self._state_for(sid, "password_needed", need_code=False, need_password=True)
            self._auth.last_error = str(exc)[:300]
            raise _translate(exc) from exc
        return await self._finish_login(sid)

    async def password(self, password: str, session_id: str) -> AuthState:
        if not password:
            raise BadRequest("Cần nhập mật khẩu 2FA")
        sid = (session_id or self._auth.session_id or "").strip()
        if not sid:
            raise BadRequest("Thiếu session đăng nhập")
        client = await self._client_for(sid)
        try:
            await client.sign_in(password=password)
        except Exception as exc:
            self._auth.last_error = str(exc)[:300]
            raise _translate(exc) from exc
        return await self._finish_login(sid)

    async def _finish_login(self, sid: str) -> AuthState:
        client = await self._client_for(sid)
        me = await client.get_me()
        self._pending.pop(sid, None)
        self._set_phase(
            sid,
            authorized=True,
            username=getattr(me, "username", "") or "",
            userId=int(getattr(me, "id", 0) or 0),
        )
        state = self._state_for(sid, "ready", need_code=False, need_password=False)
        log.info("telegram login ok session=%s user=%s", sid, state.username or state.user_id)
        return state

    async def logout(self, session_id: str = "") -> None:
        sid = (session_id or "").strip()
        async with self._lock:
            targets = [sid] if sid else list(self._clients) + [s for s in self._phases if s not in self._clients]
            for target in targets:
                client = self._clients.get(target)
                if client is not None:
                    try:
                        await client.log_out()
                    except Exception:  # pragma: no cover
                        pass
                await self._disconnect_session(target)
                self._pending.pop(target, None)
                self._phases.pop(target, None)
                if self._auth.session_id in ("", target):
                    self._auth = AuthState()
        log.info("telegram logout session=%s", sid or "all")

    # -- peers -----------------------------------------------------------
    async def _entity(self, client: Any, parsed: PeerRef) -> Any:
        if parsed.is_invite:
            from telethon.tl.functions.messages import CheckChatInviteRequest

            invite = await client(CheckChatInviteRequest(parsed.invite))
            chat = getattr(invite, "chat", None)
            if chat is None:
                raise BadRequest("Link mời đã hết hạn hoặc cần tham gia trước")
            return chat
        if parsed.username:
            return await client.get_entity(parsed.username)
        if parsed.numeric_id:
            return await client.get_entity(parsed.numeric_id)
        raise BadRequest(f"Không hiểu tham chiếu: {parsed.raw}")

    # -- forwarding ------------------------------------------------------
    async def start_forward(self, job: ForwardJob) -> ForwardJob:
        self._require_config()
        sid = (job.session_id or "").strip()
        if not sid:
            raise BadRequest("Thiếu session đăng nhập cho tác vụ")
        client = await self._client_for(sid)
        if not await client.is_user_authorized():
            raise Unauthorized("Tài khoản chưa đăng nhập Telegram")
        job.outcomes = [TargetOutcome(target=t) for t in job.targets]
        self._jobs[job.job_id] = job
        job.task = asyncio.create_task(self._run_forward(client, job))
        return job

    def forward_status(self, job_id: str) -> ForwardJob:
        job = self._jobs.get(job_id)
        if job is None:
            raise NotFound("Không tìm thấy tác vụ")
        return job

    async def cancel_forward(self, job_id: str) -> bool:
        job = self._jobs.get(job_id)
        if job is None:
            raise NotFound("Không tìm thấy tác vụ")
        if job.task and not job.task.done():
            job.task.cancel()
            job.status = "canceled"
            return True
        return False

    async def _run_forward(self, client: Any, job: ForwardJob) -> None:
        try:
            source = await self._entity(client, parse_ref(job.source))
            messages = await self._collect_messages(client, source, job)
            if not messages:
                job.status = "failed"
                job.error = "Không tìm thấy tin nhắn nguồn"
                return
            budget = _MinuteBudget(job.max_per_minute)
            limit = min(_forward_concurrency(), max(1, len(job.outcomes)))
            sem = asyncio.Semaphore(limit)

            async def deliver(outcome: TargetOutcome) -> None:
                async with sem:
                    if job.status == "canceled" or stop.is_set():
                        outcome.status = "canceled"
                        return
                    # Pace before sending so concurrent workers still respect
                    # the per-minute budget and the inter-target delay.
                    await budget.wait(job.delay_ms)
                    if job.status == "canceled" or stop.is_set():
                        outcome.status = "canceled"
                        return
                    try:
                        target = await self._entity(client, parse_ref(outcome.target))
                        if job.join and not _is_member(target):
                            try:
                                await client(functions_join(target))
                            except Exception as exc:  # join is best-effort
                                wait = _is_flood(exc)
                                if wait:
                                    raise FloodWait(wait) from exc
                        forwarder = functions_forward(client, source, target, messages, job)
                        forwarded = await forwarder
                        outcome.status = "completed"
                        outcome.forwarded = forwarded
                        job.done += 1
                    except asyncio.CancelledError:
                        outcome.status = "canceled"
                        job.status = "canceled"
                        raise
                    except Exception as exc:
                        outcome.status = "failed"
                        outcome.error = str(exc)[:300]
                        job.failed += 1
                        if job.stop_on_error:
                            job.status = "failed"
                            stop.set()

            stop = asyncio.Event()
            await asyncio.gather(*(deliver(o) for o in job.outcomes))
            if job.status == "canceled":
                pass
            elif stop.is_set() or (job.failed and not job.done):
                job.status = "failed"
            else:
                job.status = "completed"
        except asyncio.CancelledError:
            job.status = "canceled"
            raise
        except Exception as exc:
            job.status = "failed"
            job.error = str(exc)[:300]
        finally:
            log.info("forward %s finished status=%s done=%d failed=%d", job.job_id, job.status, job.done, job.failed)

    async def _collect_messages(self, client: Any, source: Any, job: ForwardJob) -> list[Any]:
        if job.message_ids:
            ids = [i for i in job.message_ids if i > 0][:100]
            if not ids:
                raise BadRequest("Danh sách ID tin nhắn không hợp lệ")
            fetched = await client.get_messages(source, ids=ids)
            return [m for m in fetched if m is not None]
        count = max(1, min(100, job.fetch_last or 1))
        fetched = await client.get_messages(source, limit=count)
        return list(reversed(fetched))


class _MinuteBudget:
    """Sliding per-minute limiter plus inter-target delay.

    Targets are delivered concurrently, so the limiter is guarded by a lock:
    the reservation is taken before sleeping, otherwise several coroutines wake
    at once and overshoot the per-minute budget.
    """

    __slots__ = ("_limit", "_stamps", "_lock")

    def __init__(self, per_minute: int) -> None:
        self._limit = max(1, per_minute)
        self._stamps: list[float] = []
        self._lock = asyncio.Lock()

    async def wait(self, delay_ms: int) -> None:
        async with self._lock:
            now = time.monotonic()
            self._stamps = [s for s in self._stamps if now - s < 60]
            pause = max(0.0, delay_ms / 1000)
            if len(self._stamps) >= self._limit:
                pause = max(pause, 60 - (now - self._stamps[0]))
            self._stamps.append(now + pause)
            resume_at = now + pause
        if pause > 0:
            await asyncio.sleep(max(0.0, resume_at - time.monotonic()))


def _is_member(entity: Any) -> bool:
    return bool(getattr(entity, "left", False) is False)


def functions_join(entity: Any) -> Any:
    from telethon.tl.functions.channels import JoinChannelRequest

    return JoinChannelRequest(entity)


def functions_forward(client: Any, source: Any, target: Any, messages: list[Any], job: ForwardJob) -> Any:
    return _forward(client, source, target, messages, job)


async def _forward(client: Any, source: Any, target: Any, messages: list[Any], job: ForwardJob) -> int:
    """Forward messages one by one; return how many succeeded."""
    sent = 0
    for message in messages:
        try:
            await client.forward_messages(
                target, message, silent=job.silent, drop_author=job.drop_author
            )
            sent += 1
        except Exception as exc:
            wait = _is_flood(exc)
            if wait:
                raise FloodWait(wait) from exc
            log.warning("forward message failed: %s", exc)
    if sent == 0:
        raise TelegramUnavailable("Không chuyển tiếp được tin nhắn nào")
    return sent
