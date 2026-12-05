"""Telegram account operations built on Telethon.

The module imports Telethon lazily so the HTTP layer and tests can run on
machines where Telethon is not installed (integration tests use a fake).
"""

from __future__ import annotations

import asyncio
import logging
import re
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Protocol

from .config import Settings
from .errors import BadRequest, FloodWait, NotConfigured, NotFound, TelegramUnavailable, Unauthorized
from .peers import PeerRef, parse_ref

log = logging.getLogger("devyn.worker.telegram")

_FLOOD_WAIT = re.compile(r"(?:FLOOD|FLOOD_PREMIUM_WAIT|SLOWMODE_WAIT).*?(\d+)", re.I)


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
class PeerInfo:
    id: int = 0
    title: str = ""
    username: str = ""
    kind: str = "group"
    member_count: int = 0
    joined: bool = False

    def to_json(self) -> dict[str, Any]:
        return {
            "id": self.id,
            "title": self.title,
            "username": self.username,
            "kind": self.kind,
            "memberCount": self.member_count,
            "joined": self.joined,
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
    async def send_code(self, phone: str, session_id: str) -> AuthState: ...
    async def sign_in(self, code: str, session_id: str) -> AuthState: ...
    async def password(self, password: str, session_id: str) -> AuthState: ...
    async def logout(self) -> None: ...
    async def resolve(self, ref: str) -> PeerInfo: ...
    async def start_forward(self, job: ForwardJob) -> ForwardJob: ...
    def forward_status(self, job_id: str) -> ForwardJob: ...
    async def cancel_forward(self, job_id: str) -> bool: ...


class TelethonService:
    """Real Telegram integration backed by Telethon."""

    def __init__(self, settings: Settings) -> None:
        self._settings = settings
        self._client: Any = None
        self._pending: dict[str, Any] = {}
        self._auth = AuthState()
        self._jobs: dict[str, ForwardJob] = {}
        self._lock = asyncio.Lock()

    # -- helpers ---------------------------------------------------------
    def _require_config(self) -> None:
        if not self._settings.configured:
            raise NotConfigured(
                "Chưa cấu hình DEVYN_TG_API_ID / DEVYN_TG_API_HASH. "
                "Lấy tại https://my.telegram.org rồi chạy lại install.bat."
            )

    def _session_path(self, session_id: str) -> Path:
        name = (session_id or "default").strip()
        if not re.fullmatch(r"[A-Za-z0-9_.-]{1,64}", name):
            raise BadRequest("Session ID không hợp lệ")
        return self._settings.session_dir / f"{name}.session"

    async def _ensure_client(self, session_id: str = "") -> Any:
        self._require_config()
        from telethon import TelegramClient  # local import keeps startup cheap

        if self._client is None:
            sid = session_id or (self._auth.session_id if self._auth.session_id else "default")
            path = self._session_path(sid)
            path.parent.mkdir(parents=True, exist_ok=True)
            client = TelegramClient(str(path), self._settings.api_id, self._settings.api_hash)
            await client.connect()
            self._client = client
        return self._client

    def _load_auth(self, client: Any) -> None:
        try:
            me = getattr(client, "_self_user", None)
        except Exception:  # pragma: no cover - defensive
            me = None
        if me is not None:
            self._auth.stage = "ready"
            self._auth.username = getattr(me, "username", "") or ""
            self._auth.user_id = int(getattr(me, "id", 0) or 0)

    # -- status ----------------------------------------------------------
    def status(self) -> dict[str, Any]:
        connected = bool(self._client and getattr(self._client, "is_connected", lambda: False)())
        authorized = bool(self._client and getattr(self._client, "is_user_authorized", lambda: False)())
        return {
            "ok": True,
            "configured": self._settings.configured,
            "connected": connected,
            "authorized": authorized,
            "username": self._auth.username,
            "userId": self._auth.user_id,
            "lastError": self._auth.last_error,
        }

    # -- auth ------------------------------------------------------------
    async def send_code(self, phone: str, session_id: str) -> AuthState:
        phone = (phone or "").strip()
        if len(phone) < 6:
            raise BadRequest("Số điện thoại không hợp lệ")
        sid = session_id or f"acct-{int(time.time())}"
        self._require_config()
        from telethon import TelegramClient

        path = self._session_path(sid)
        path.parent.mkdir(parents=True, exist_ok=True)
        async with self._lock:
            if self._client is not None and self._auth.session_id != sid:
                try:
                    await self._client.disconnect()
                except Exception:  # pragma: no cover
                    pass
                self._client = None
            client = TelegramClient(str(path), self._settings.api_id, self._settings.api_hash)
            try:
                await client.connect()
                if await client.is_user_authorized():
                    me = await client.get_me()
                    self._client = client
                    self._auth = AuthState(
                        stage="ready",
                        phone=phone,
                        session_id=sid,
                        username=getattr(me, "username", "") or "",
                        user_id=int(getattr(me, "id", 0) or 0),
                    )
                    return self._auth
                sent = await client.send_code_request(phone)
                self._client = client
                self._pending[sid] = sent.phone_code_hash
                self._auth = AuthState(
                    stage="code_sent", phone=phone, need_code=True, session_id=sid
                )
                return self._auth
            except Exception as exc:
                self._auth.last_error = str(exc)[:300]
                raise _translate(exc) from exc

    async def sign_in(self, code: str, session_id: str) -> AuthState:
        code = (code or "").strip().replace(" ", "").replace("-", "")
        if not code.isdigit():
            raise BadRequest("Mã đăng nhập chỉ gồm chữ số")
        sid = session_id or self._auth.session_id
        if not sid or sid not in self._pending:
            raise BadRequest("Chưa yêu cầu gửi mã cho phiên này")
        client = await self._ensure_client(sid)
        try:
            await client.sign_in(
                phone=self._auth.phone, code=code, phone_code_hash=self._pending[sid]
            )
        except Exception as exc:
            if type(exc).__name__ == "SessionPasswordNeededError":
                self._auth.stage = "password_needed"
                self._auth.need_code = False
                self._auth.need_password = True
                return self._auth
            self._auth.last_error = str(exc)[:300]
            raise _translate(exc) from exc
        return await self._finish_login(sid)

    async def password(self, password: str, session_id: str) -> AuthState:
        if not password:
            raise BadRequest("Cần nhập mật khẩu 2FA")
        sid = session_id or self._auth.session_id
        client = await self._ensure_client(sid)
        try:
            await client.sign_in(password=password)
        except Exception as exc:
            self._auth.last_error = str(exc)[:300]
            raise _translate(exc) from exc
        return await self._finish_login(sid)

    async def _finish_login(self, sid: str) -> AuthState:
        client = self._client
        me = await client.get_me()
        self._pending.pop(sid, None)
        self._auth = AuthState(
            stage="ready",
            phone=self._auth.phone,
            session_id=sid,
            username=getattr(me, "username", "") or "",
            user_id=int(getattr(me, "id", 0) or 0),
        )
        log.info("telegram login ok user=%s", self._auth.username or self._auth.user_id)
        return self._auth

    async def logout(self) -> None:
        async with self._lock:
            if self._client is not None:
                try:
                    await self._client.log_out()
                except Exception:  # pragma: no cover
                    pass
                try:
                    await self._client.disconnect()
                except Exception:  # pragma: no cover
                    pass
            self._client = None
            self._pending.clear()
            self._auth = AuthState()

    # -- peers -----------------------------------------------------------
    async def resolve(self, ref: str) -> PeerInfo:
        try:
            parsed = parse_ref(ref)
        except ValueError as exc:
            raise BadRequest(str(exc)) from exc
        client = await self._ensure_client()
        try:
            entity = await self._entity(client, parsed)
            return _peer_info(entity, parsed)
        except Exception as exc:
            raise _translate(exc) from exc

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
        client = await self._ensure_client(job.session_id)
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
            for outcome in job.outcomes:
                if job.status == "canceled":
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
                        return
                finally:
                    await budget.wait(job.delay_ms)
            job.status = "failed" if job.failed and not job.done else "completed"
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
    """Sliding per-minute limiter plus inter-target delay."""

    __slots__ = ("_limit", "_stamps")

    def __init__(self, per_minute: int) -> None:
        self._limit = max(1, per_minute)
        self._stamps: list[float] = []

    async def wait(self, delay_ms: int) -> None:
        now = time.monotonic()
        self._stamps = [s for s in self._stamps if now - s < 60]
        pause = max(0.0, delay_ms / 1000)
        if len(self._stamps) >= self._limit:
            pause = max(pause, 60 - (now - self._stamps[0]))
        if pause > 0:
            await asyncio.sleep(pause)
        self._stamps.append(time.monotonic())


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


def _peer_info(entity: Any, parsed: PeerRef) -> PeerInfo:
    kind = "group"
    name = type(entity).__name__
    if name in {"Channel", "Chat"}:
        if getattr(entity, "broadcast", False):
            kind = "channel"
        elif getattr(entity, "megagroup", False):
            kind = "group"
        else:
            kind = "invite" if parsed.is_invite else "group"
    return PeerInfo(
        id=int(getattr(entity, "id", 0) or 0),
        title=getattr(entity, "title", "") or getattr(entity, "username", "") or parsed.raw,
        username=getattr(entity, "username", "") or parsed.username,
        kind=kind,
        member_count=int(getattr(entity, "participants_count", 0) or 0),
        joined=not getattr(entity, "left", False),
    )
