"""Tests for the concurrent forward path: parallel targets and the rate limiter."""

from __future__ import annotations

import asyncio
import time
from typing import Any

import pytest

from devyn_worker.telegram import (
    ForwardJob,
    TargetOutcome,
    TelethonService,
    _MinuteBudget,
    _forward_concurrency,
)
from devyn_worker.config import Settings


class FakeClient:
    """Minimal TelegramClient stand-in that records concurrent deliveries."""

    def __init__(self, duration: float = 0.05, fail: set[str] | None = None) -> None:
        self.duration = duration
        self.fail = fail or set()
        self.active = 0
        self.peak = 0
        self.calls: list[str] = []
        self.joined: list[str] = []

    async def forward_messages(self, target: Any, _message: Any, **_kw: Any) -> None:
        name = getattr(target, "name", str(target))
        self.active += 1
        self.peak = max(self.peak, self.active)
        try:
            await asyncio.sleep(self.duration)
            if name in self.fail:
                raise RuntimeError(f"cannot send to {name}")
            self.calls.append(name)
        finally:
            self.active -= 1


class FakeEntity:
    def __init__(self, name: str) -> None:
        self.name = name
        self.left = False


def make_service(tmp_path) -> TelethonService:
    settings = Settings(
        addr="127.0.0.1:8090",
        token="tok",
        api_id=123,
        api_hash="0123456789abcdef0123456789abcdef",
        session_dir=tmp_path / "telegram-sessions",
        max_targets=100,
        default_delay_ms=0,
    )
    return TelethonService(settings)


def patch_entities(service: TelethonService, client: FakeClient) -> None:
    async def fake_entity(_client: Any, ref: Any) -> FakeEntity:
        return FakeEntity("@" + (ref.username or ref.raw.lstrip("@")))

    async def fake_messages(_client: Any, _source: Any, _job: Any) -> list[Any]:
        return ["msg"]

    service._entity = fake_entity  # type: ignore[assignment]
    service._collect_messages = fake_messages  # type: ignore[assignment]


def build_job(targets: list[str], **opts: Any) -> ForwardJob:
    return ForwardJob(
        job_id="devyn-1",
        session_id="acct",
        source="@source",
        targets=targets,
        delay_ms=0,
        max_per_minute=1000,
        **opts,
    )


async def test_targets_are_delivered_in_parallel(tmp_path) -> None:
    client = FakeClient(duration=0.05)
    service = make_service(tmp_path)
    patch_entities(service, client)

    targets = [f"@target{i}" for i in range(8)]
    job = build_job(targets)
    job.outcomes = [TargetOutcome(target=t) for t in targets]
    await TelethonService._run_forward(service, client, job)

    assert job.status == "completed"
    assert job.done == len(targets)
    assert client.peak > 1, "targets were delivered serially"
    assert sorted(client.calls) == sorted(targets)


async def test_stop_on_error_cancels_remaining_targets(tmp_path) -> None:
    client = FakeClient(duration=0.01, fail={"@badname"})
    service = make_service(tmp_path)
    patch_entities(service, client)

    targets = ["@badname", *[f"@target{i}" for i in range(20)]]
    job = build_job(targets, stop_on_error=True)
    job.outcomes = [TargetOutcome(target=t) for t in targets]
    await TelethonService._run_forward(service, client, job)

    assert job.status == "failed"
    assert job.failed >= 1
    settled = sum(1 for o in job.outcomes if o.status != "pending")
    assert settled == len(targets), "every target must end in a final state"
    assert any(o.status == "canceled" for o in job.outcomes)
    assert "@badname" not in client.calls


async def test_cancel_marks_job_and_outcomes(tmp_path) -> None:
    client = FakeClient(duration=0.2)
    service = make_service(tmp_path)
    patch_entities(service, client)

    targets = [f"@target{i}" for i in range(6)]
    job = build_job(targets)
    job.outcomes = [TargetOutcome(target=t) for t in targets]
    task = asyncio.create_task(TelethonService._run_forward(service, client, job))
    await asyncio.sleep(0.05)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
    assert job.status == "canceled"


def test_forward_concurrency_scales_with_cores(monkeypatch) -> None:
    monkeypatch.delenv("DEVYN_FORWARD_CONCURRENCY", raising=False)
    monkeypatch.setattr("devyn_worker.telegram._cpu_count", lambda: 4)
    assert _forward_concurrency() == 8
    monkeypatch.setattr("devyn_worker.telegram._cpu_count", lambda: 1)
    assert _forward_concurrency() == 2
    monkeypatch.setattr("devyn_worker.telegram._cpu_count", lambda: 64)
    assert _forward_concurrency() == 16

    monkeypatch.setenv("DEVYN_FORWARD_CONCURRENCY", "3")
    assert _forward_concurrency() == 3
    monkeypatch.setenv("DEVYN_FORWARD_CONCURRENCY", "999")
    assert _forward_concurrency() == 64
    monkeypatch.setenv("DEVYN_FORWARD_CONCURRENCY", "junk")
    monkeypatch.setattr("devyn_worker.telegram._cpu_count", lambda: 4)
    assert _forward_concurrency() == 8


async def test_minute_budget_respects_limit_under_concurrency() -> None:
    budget = _MinuteBudget(per_minute=2)
    started = time.monotonic()
    await asyncio.gather(*(budget.wait(0) for _ in range(2)))
    assert time.monotonic() - started < 0.5

    # The third reservation must wait for the first slot to age out.
    third = asyncio.create_task(budget.wait(0))
    await asyncio.sleep(0.05)
    assert not third.done(), "budget let a third target through immediately"
    third.cancel()
    with pytest.raises(asyncio.CancelledError):
        await third


async def test_minute_budget_honours_inter_target_delay() -> None:
    budget = _MinuteBudget(per_minute=1000)
    started = time.monotonic()
    await asyncio.gather(*(budget.wait(40) for _ in range(3)))
    assert time.monotonic() - started >= 0.04
