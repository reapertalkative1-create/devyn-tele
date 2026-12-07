"""HTTP API exposed to the Go backend."""

from __future__ import annotations

import hmac
import logging
from typing import Any

from aiohttp import web

from .config import Settings
from .errors import BadRequest, WorkerError
from .telegram import ForwardJob, TelegramService

log = logging.getLogger("devyn.worker.api")


def _json(payload: Any, status: int = 200) -> web.Response:
    return web.json_response(payload, status=status)


def _bearer_ok(request: web.Request, token: str) -> bool:
    if not token:
        return True
    header = request.headers.get("Authorization", "")
    if not header.startswith("Bearer "):
        return False
    return hmac.compare_digest(header[7:].strip(), token)


def _int(data: dict[str, Any], key: str, default: int = 0) -> int:
    try:
        return int(data.get(key, default) or default)
    except (TypeError, ValueError):
        return default


async def _body(request: web.Request) -> dict[str, Any]:
    if request.can_read_body:
        try:
            data = await request.json()
        except Exception as exc:  # malformed JSON
            raise BadRequest("JSON không hợp lệ") from exc
        if isinstance(data, dict):
            return data
    return {}


SETTINGS_KEY: web.AppKey[Settings] = web.AppKey("settings", Settings)
SERVICE_KEY: web.AppKey[TelegramService] = web.AppKey("service", TelegramService)


def create_app(settings: Settings, service: TelegramService) -> web.Application:
    app = web.Application(client_max_size=256 * 1024)
    app[SETTINGS_KEY] = settings
    app[SERVICE_KEY] = service

    @web.middleware
    async def guard(request: web.Request, handler):
        if request.path == "/health":
            return await handler(request)
        if not _bearer_ok(request, settings.token):
            return _json({"code": "unauthorized", "message": "Sai worker token"}, 401)
        return await handler(request)

    @web.middleware
    async def errors(request: web.Request, handler):
        try:
            return await handler(request)
        except WorkerError as exc:
            return _json(
                {"code": exc.code, "message": exc.message, "retryAfter": exc.retry_after},
                exc.status,
            )
        except web.HTTPException:
            raise
        except Exception as exc:  # pragma: no cover - unexpected
            log.exception("unhandled worker error on %s", request.path)
            return _json({"code": "internal_error", "message": str(exc)[:300]}, 500)

    app.middlewares.append(errors)
    app.middlewares.append(guard)

    async def health(_: web.Request) -> web.Response:
        configured = bool(service.status().get("configured", settings.configured))
        return _json({"ok": True, "configured": configured, "version": "1.0.0"})

    async def status(_: web.Request) -> web.Response:
        return _json(service.status())

    async def get_config(_: web.Request) -> web.Response:
        return _json(service.config())

    async def set_config(request: web.Request) -> web.Response:
        data = await _body(request)
        api_id = _int(data, "apiId")
        api_hash = str(data.get("apiHash", "")).strip()
        return _json(await service.set_config(api_id, api_hash))

    async def sessions(_: web.Request) -> web.Response:
        return _json({"sessions": service.sessions()})

    async def add_session(request: web.Request) -> web.Response:
        data = await _body(request)
        session_string = str(data.get("sessionString", "")).strip()
        session_id = str(data.get("sessionId", "")).strip()
        state = await service.add_session_string(session_string, session_id)
        return _json(state.to_json())

    async def import_session_files(request: web.Request) -> web.Response:
        data = await _body(request)
        results = await service.import_session_files(
            str(data.get("directory", "")),
            _int(data, "limit", 500) or 500,
        )
        return _json(
            {
                "results": results,
                "imported": sum(1 for r in results if r.get("ok")),
                "failed": sum(1 for r in results if not r.get("ok")),
                "total": len(results),
            }
        )

    async def send_code(request: web.Request) -> web.Response:
        data = await _body(request)
        state = await service.send_code(str(data.get("phone", "")), str(data.get("sessionId", "")))
        return _json(state.to_json())

    async def sign_in(request: web.Request) -> web.Response:
        data = await _body(request)
        state = await service.sign_in(str(data.get("code", "")), str(data.get("sessionId", "")))
        return _json(state.to_json())

    async def password(request: web.Request) -> web.Response:
        data = await _body(request)
        state = await service.password(str(data.get("password", "")), str(data.get("sessionId", "")))
        return _json(state.to_json())

    async def logout(request: web.Request) -> web.Response:
        data = await _body(request)
        await service.logout(str(data.get("sessionId", "")))
        return _json({"ok": True})

    async def start_forward(request: web.Request) -> web.Response:
        data = await _body(request)
        targets = [str(t) for t in (data.get("targets") or []) if str(t).strip()]
        if not targets:
            raise BadRequest("Danh sách nhóm đích trống", code="invalid_targets")
        if len(targets) > settings.max_targets:
            raise BadRequest(
                f"Tối đa {settings.max_targets} nhóm mỗi tác vụ", code="too_many_targets"
            )
        job = ForwardJob(
            job_id=str(data.get("jobId") or ""),
            session_id=str(data.get("sessionId", "")),
            source=str(data.get("source", "")),
            targets=targets,
            fetch_last=_int(data, "fetchLast"),
            message_ids=[_int({"v": v}, "v") for v in (data.get("messageIds") or [])],
            join=bool(data.get("joinTargets")),
            drop_author=bool(data.get("dropAuthor")),
            silent=bool(data.get("silent")),
            stop_on_error=bool(data.get("stopOnError")),
            delay_ms=_int(data, "delayMs", settings.default_delay_ms),
            max_per_minute=_int(data, "maxPerMinute", 20) or 20,
        )
        if not job.job_id:
            raise WorkerError("Thiếu jobId", code="bad_request")
        started = await service.start_forward(job)
        return _json(started.to_json())

    async def forward_status(request: web.Request) -> web.Response:
        job = service.forward_status(request.match_info["jobId"])
        return _json(job.to_json())

    async def cancel_forward(request: web.Request) -> web.Response:
        ok = await service.cancel_forward(request.match_info["jobId"])
        return _json({"ok": ok})

    app.router.add_get("/health", health)
    app.router.add_get("/status", status)
    app.router.add_get("/config", get_config)
    app.router.add_put("/config", set_config)
    app.router.add_get("/sessions", sessions)
    app.router.add_post("/sessions/import", add_session)
    app.router.add_post("/sessions/import-files", import_session_files)
    app.router.add_post("/auth/send-code", send_code)
    app.router.add_post("/auth/sign-in", sign_in)
    app.router.add_post("/auth/password", password)
    app.router.add_post("/auth/logout", logout)
    app.router.add_post("/forward", start_forward)
    app.router.add_get("/forward/{jobId}", forward_status)
    app.router.add_delete("/forward/{jobId}", cancel_forward)
    return app
