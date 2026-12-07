"""Integration tests for the worker HTTP API using a fake Telegram service."""

from __future__ import annotations

import pytest
from aiohttp.test_utils import TestClient, TestServer

from devyn_worker.api import create_app
from devyn_worker.config import Settings
from devyn_worker.errors import BadRequest, FloodWait, NotFound
from devyn_worker.telegram import AuthState, ForwardJob


class FakeService:
    def __init__(self) -> None:
        self.jobs: dict[str, ForwardJob] = {}
        self.logged_out = False
        self.logout_sessions: list[str] = []
        self.config_data = {
            "configured": True,
            "apiId": 1,
            "apiHash": "abcd********wxyz",
            "source": "env",
            "fromEnv": True,
        }

    def status(self):
        return {"ok": True, "configured": True, "connected": True, "authorized": True,
                "activeSessions": 1, "connectedSessions": 1,
                "username": "devyn", "userId": 42, "lastError": ""}

    def config(self):
        return dict(self.config_data)

    async def set_config(self, api_id: int, api_hash: str):
        self.config_data.update({"apiId": api_id, "source": "saved", "configured": True})
        return self.config()

    def sessions(self):
        return [{"sessionId": "sess-1", "connected": True, "authorized": True,
                 "username": "devyn", "userId": 42, "phone": "+84900000000"}]

    async def add_session_string(self, session_string: str, session_id: str = "") -> AuthState:
        if len(session_string) < 32:
            raise BadRequest("Session string quá ngắn, không hợp lệ")
        return AuthState(stage="ready", session_id="sess-2", username="imported", user_id=99)

    async def import_session_files(self, directory: str, limit: int = 500) -> list[dict]:
        if not directory.strip():
            raise BadRequest("Đường dẫn thư mục trống")
        return [
            {"sessionId": "sess-a", "source": directory + "/sess-a.session", "ok": True,
             "authorized": True, "username": "alpha", "userId": 1, "phone": "sess-a", "error": ""},
            {"sessionId": "sess-b", "source": directory + "/sess-b.session", "ok": False,
             "authorized": False, "username": "", "userId": 0, "phone": "sess-b", "error": "hết hiệu lực"},
        ]

    async def start_import_session_files(self, directory: str, limit: int = 1000, cleanup_path=None) -> dict:
        if not directory.strip():
            raise BadRequest("Đường dẫn thư mục trống")
        self.import_job_data = {
            "jobId": "import-1", "status": "running", "total": 2, "done": 1,
            "imported": 1, "failed": 0,
            "results": [
                {"sessionId": "sess-a", "source": directory + "/sess-a.session", "ok": True,
                 "authorized": True, "username": "alpha", "userId": 1, "phone": "sess-a",
                 "sessionString": "1AAA", "error": ""},
            ],
            "error": "",
        }
        return dict(self.import_job_data)

    def import_job(self, job_id: str) -> dict:
        if job_id != "import-1":
            raise NotFound("Không tìm thấy tiến trình nhập session")
        return dict(getattr(self, "import_job_data", {}))

    async def send_code(self, phone: str, session_id: str) -> AuthState:
        return AuthState(stage="code_sent", phone=phone, need_code=True, session_id="sess-1")

    async def sign_in(self, code: str, session_id: str) -> AuthState:
        if code == "11111":
            raise FloodWait(17)
        return AuthState(stage="ready", session_id="sess-1", username="devyn", user_id=42)

    async def password(self, password: str, session_id: str) -> AuthState:
        return AuthState(stage="ready", session_id="sess-1", username="devyn", user_id=42)

    async def logout(self, session_id: str = "") -> None:
        self.logged_out = True
        self.logout_sessions.append(session_id)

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
async def test_forward_lifecycle(client: TestClient) -> None:
    headers = {"Authorization": "Bearer secret"}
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
    response = await client.post(
        "/auth/logout", json={"sessionId": "sess-1"}, headers={"Authorization": "Bearer secret"}
    )
    assert response.status == 200
    assert client.service.logged_out is True  # type: ignore[attr-defined]
    assert client.service.logout_sessions == ["sess-1"]  # type: ignore[attr-defined]


@pytest.mark.asyncio
async def test_config_get_and_update(client: TestClient) -> None:
    headers = {"Authorization": "Bearer secret"}
    got = await client.get("/config", headers=headers)
    assert got.status == 200
    assert (await got.json())["source"] == "env"

    updated = await client.put(
        "/config", json={"apiId": 123, "apiHash": "0123456789abcdef0123456789abcdef"}, headers=headers
    )
    assert updated.status == 200
    body = await updated.json()
    assert body["source"] == "saved"
    assert body["apiId"] == 123


@pytest.mark.asyncio
async def test_sessions_listing(client: TestClient) -> None:
    response = await client.get("/sessions", headers={"Authorization": "Bearer secret"})
    assert response.status == 200
    body = await response.json()
    assert body["sessions"][0]["sessionId"] == "sess-1"
    assert body["sessions"][0]["authorized"] is True


@pytest.mark.asyncio
async def test_import_session_string(client: TestClient) -> None:
    headers = {"Authorization": "Bearer secret"}
    ok = await client.post(
        "/sessions/import",
        json={"sessionString": "x" * 64},
        headers=headers,
    )
    assert ok.status == 200
    body = await ok.json()
    assert body["stage"] == "ready"
    assert body["username"] == "imported"

    bad = await client.post("/sessions/import", json={"sessionString": "short"}, headers=headers)
    assert bad.status == 400


@pytest.mark.asyncio
async def test_import_session_files(client: TestClient) -> None:
    headers = {"Authorization": "Bearer secret"}
    started = await client.post(
        "/sessions/import-files",
        json={"directory": "C:/sessions"},
        headers=headers,
    )
    assert started.status == 200
    body = await started.json()
    assert body["jobId"] == "import-1"
    assert body["status"] == "running"
    assert body["total"] == 2

    polled = await client.get("/sessions/import-files/import-1", headers=headers)
    assert polled.status == 200
    job = await polled.json()
    assert job["done"] == 1
    assert job["results"][0]["sessionId"] == "sess-a"

    missing = await client.get("/sessions/import-files/nope", headers=headers)
    assert missing.status == 404

    bad = await client.post("/sessions/import-files", json={"directory": "  "}, headers=headers)
    assert bad.status == 400


@pytest.mark.asyncio
async def test_import_upload_accepts_multipart(client: TestClient) -> None:
    from aiohttp import FormData

    headers = {"Authorization": "Bearer secret"}
    form = FormData()
    form.add_field("file", b"PK\x03\x04payload", filename="bundle.zip", content_type="application/zip")
    started = await client.post("/sessions/import-upload", data=form, headers=headers)
    assert started.status == 200
    body = await started.json()
    assert body["jobId"] == "import-1"
    assert body["fileName"] == "bundle.zip"


@pytest.mark.asyncio
async def test_import_upload_requires_file(client: TestClient) -> None:
    headers = {"Authorization": "Bearer secret"}
    response = await client.post("/sessions/import-upload", data={}, headers=headers)
    assert response.status == 400
