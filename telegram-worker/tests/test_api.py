"""Integration tests for the worker HTTP API using a fake Telegram service."""

from __future__ import annotations

import pytest
from aiohttp.test_utils import TestClient, TestServer

from devyn_worker.api import create_app
from devyn_worker.config import Settings
from devyn_worker.errors import FloodWait
from devyn_worker.telegram import AuthState, ForwardJob, PeerInfo


class FakeService:
    def __init__(self) -> None:
        self.jobs: dict[str, ForwardJob] = {}
        self.logged_out = False

    def status(self):
        return {"ok": True, "configured": True, "connected": True, "authorized": True,
                "username": "devyn", "userId": 42, "lastError": ""}

    async def send_code(self, phone: str, session_id: str) -> AuthState:
        return AuthState(stage="code_sent", phone=phone, need_code=True, session_id="sess-1")

    async def sign_in(self, code: str, session_id: str) -> AuthState:
        if code == "11111":
            raise FloodWait(17)
        return AuthState(stage="ready", session_id="sess-1", username="devyn", user_id=42)

    async def password(self, password: str, session_id: str) -> AuthState:
        return AuthState(stage="ready", session_id="sess-1", username="devyn", user_id=42)

    async def logout(self) -> None:
        self.logged_out = True

    async def resolve(self, ref: str) -> PeerInfo:
        return PeerInfo(id=7, title=f"Title {ref}", username=ref.lstrip("@"), kind="channel", member_count=10)

    async def start_forward(self, job: ForwardJob) -> ForwardJob:
        job.status = "completed"
        job.done = len(job.targets)
        self.jobs[job.job_id] = job
        return job

    def forward_status(self, job_id: str) -> ForwardJob:
        return self.jobs[job_id]

    async def cancel_forward(self, job_id: str) -> bool:
        self.jobs[job_id].status = "canceled"
        return True


def make_settings(token: str = "secret") -> Settings:
    from pathlib import Path

    return Settings(
        addr="127.0.0.1:8090", token=token, api_id=1, api_hash="hash",
        session_dir=Path("."), max_targets=5, default_delay_ms=10,
    )


@pytest.fixture()
async def client() -> TestClient:
    service = FakeService()
    app = create_app(make_settings(), service)
    server = TestServer(app)
    test_client = TestClient(server)
    await test_client.start_server()
    test_client.service = service  # type: ignore[attr-defined]
    yield test_client
    await test_client.close()


@pytest.mark.asyncio
async def test_health_is_public(client: TestClient) -> None:
    response = await client.get("/health")
    assert response.status == 200
    body = await response.json()
    assert body["configured"] is True


@pytest.mark.asyncio
async def test_requires_bearer_token(client: TestClient) -> None:
    response = await client.get("/status")
    assert response.status == 401


@pytest.mark.asyncio
async def test_status_with_token(client: TestClient) -> None:
    response = await client.get("/status", headers={"Authorization": "Bearer secret"})
    assert response.status == 200
    assert (await response.json())["username"] == "devyn"


@pytest.mark.asyncio
async def test_flood_wait_maps_to_429(client: TestClient) -> None:
    response = await client.post(
        "/auth/sign-in",
        json={"code": "11111", "sessionId": "sess-1"},
        headers={"Authorization": "Bearer secret"},
    )
    assert response.status == 429
    body = await response.json()
    assert body["code"] == "flood_wait"
    assert body["retryAfter"] == 17


@pytest.mark.asyncio
async def test_resolve_and_forward(client: TestClient) -> None:
    headers = {"Authorization": "Bearer secret"}
    resolved = await client.post("/peers/resolve", json={"ref": "@abc"}, headers=headers)
    assert resolved.status == 200
    assert (await resolved.json())["username"] == "abc"

    started = await client.post(
        "/forward",
        json={"jobId": "devyn-1", "source": "@src", "targets": ["@a", "@b"], "fetchLast": 2},
        headers=headers,
    )
    assert started.status == 200
    body = await started.json()
    assert body["status"] == "completed"
    assert body["done"] == 2

    polled = await client.get("/forward/devyn-1", headers=headers)
    assert (await polled.json())["status"] == "completed"


@pytest.mark.asyncio
async def test_forward_rejects_empty_targets(client: TestClient) -> None:
    response = await client.post(
        "/forward",
        json={"jobId": "x", "source": "@src", "targets": []},
        headers={"Authorization": "Bearer secret"},
    )
    assert response.status == 400


@pytest.mark.asyncio
async def test_logout_toggles_service(client: TestClient) -> None:
    response = await client.post("/auth/logout", json={}, headers={"Authorization": "Bearer secret"})
    assert response.status == 200
    assert client.service.logged_out is True  # type: ignore[attr-defined]
