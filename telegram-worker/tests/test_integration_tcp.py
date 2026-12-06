"""Integration test: run the real worker HTTP app over TCP with a fake service."""

from __future__ import annotations

import socket

import pytest
from aiohttp import ClientSession

from devyn_worker.api import create_app
from devyn_worker.config import Settings
from devyn_worker.telegram import AuthState, ForwardJob


class FakeService:
    def status(self):
        return {"ok": True, "configured": True, "connected": True, "authorized": False,
                "activeSessions": 0, "connectedSessions": 1,
                "username": "", "userId": 0, "lastError": "chưa đăng nhập"}

    def config(self):
        return {"configured": True, "apiId": 1, "apiHash": "abcd****wxyz", "source": "env", "fromEnv": True}

    async def set_config(self, api_id: int, api_hash: str):
        return self.config()

    def sessions(self):
        return []

    async def add_session_string(self, session_string: str, session_id: str = "") -> AuthState:
        return AuthState(stage="ready", session_id="s2", username="imported", user_id=2)

    async def send_code(self, phone: str, session_id: str) -> AuthState:
        return AuthState(stage="code_sent", phone=phone, need_code=True, session_id="s1")

    async def sign_in(self, code: str, session_id: str) -> AuthState:
        return AuthState(stage="ready", session_id="s1", username="devyn", user_id=1)

    async def password(self, password: str, session_id: str) -> AuthState:
        return AuthState(stage="ready", session_id="s1", username="devyn", user_id=1)

    async def logout(self, session_id: str = "") -> None:
        return None

    async def start_forward(self, job: ForwardJob) -> ForwardJob:
        job.status = "completed"
        job.done = len(job.targets)
        return job

    def forward_status(self, job_id: str) -> ForwardJob:
        return ForwardJob(job_id=job_id, session_id="s1", source="@s", targets=[])

    async def cancel_forward(self, job_id: str) -> bool:
        return True


def _free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


@pytest.mark.asyncio
async def test_worker_over_real_tcp() -> None:
    from aiohttp.test_utils import TestServer

    from pathlib import Path

    settings = Settings(
        addr="127.0.0.1:0", token="tok", api_id=1, api_hash="h",
        session_dir=Path("."), max_targets=10, default_delay_ms=5,
    )
    app = create_app(settings, FakeService())
    server = TestServer(app, host="127.0.0.1", port=_free_port())
    await server.start_server()
    base = f"http://{server.host}:{server.port}"
    headers = {"Authorization": "Bearer tok"}
    try:
        async with ClientSession() as http:
            async with http.get(f"{base}/health") as resp:
                assert resp.status == 200
                assert (await resp.json())["ok"] is True

            async with http.get(f"{base}/status", headers=headers) as resp:
                assert resp.status == 200
                assert (await resp.json())["authorized"] is False

            async with http.post(
                f"{base}/auth/send-code", json={"phone": "+84900000000"}, headers=headers
            ) as resp:
                assert resp.status == 200
                assert (await resp.json())["needCode"] is True

            async with http.post(
                f"{base}/auth/sign-in", json={"code": "12345", "sessionId": "s1"}, headers=headers
            ) as resp:
                body = await resp.json()
                assert body["stage"] == "ready"

            async with http.post(
                f"{base}/forward",
                json={"jobId": "j1", "source": "@s", "targets": ["@a"]},
                headers=headers,
            ) as resp:
                assert (await resp.json())["status"] == "completed"
    finally:
        await server.close()
