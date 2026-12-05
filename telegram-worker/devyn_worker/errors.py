"""Errors shared across the worker."""

from __future__ import annotations


class WorkerError(Exception):
    """Base error mapped to an HTTP response."""

    status = 500
    code = "worker_error"

    def __init__(self, message: str, *, code: str | None = None, retry_after: int = 0) -> None:
        super().__init__(message)
        self.message = message
        if code:
            self.code = code
        self.retry_after = retry_after


class BadRequest(WorkerError):
    status = 400
    code = "bad_request"


class Unauthorized(WorkerError):
    status = 401
    code = "unauthorized"


class NotFound(WorkerError):
    status = 404
    code = "not_found"


class FloodWait(WorkerError):
    status = 429
    code = "flood_wait"

    def __init__(self, seconds: int) -> None:
        super().__init__(f"Telegram yêu cầu chờ {seconds} giây", retry_after=seconds)


class TelegramUnavailable(WorkerError):
    status = 503
    code = "telegram_unavailable"


class NotConfigured(WorkerError):
    status = 503
    code = "telegram_not_configured"
