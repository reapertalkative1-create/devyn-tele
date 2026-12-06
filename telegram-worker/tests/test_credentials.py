"""Tests for runtime API credential persistence and masking."""

from __future__ import annotations

from pathlib import Path

from devyn_worker.config import Settings
from devyn_worker.telegram import (
    _has_saved_api,
    _load_api_credentials,
    _mask_hash,
    _save_api_credentials,
    _safe_bool,
)


def make_settings(tmp_path: Path, api_id: int = 0, api_hash: str = "") -> Settings:
    return Settings(
        addr="127.0.0.1:8090",
        token="tok",
        api_id=api_id,
        api_hash=api_hash,
        session_dir=tmp_path / "telegram-sessions",
        max_targets=10,
        default_delay_ms=10,
    )


def test_env_is_used_when_nothing_saved(tmp_path: Path) -> None:
    settings = make_settings(tmp_path, api_id=111, api_hash="envhash")
    assert _load_api_credentials(settings) == (111, "envhash")
    assert _has_saved_api(settings) is False


def test_saved_credentials_override_env(tmp_path: Path) -> None:
    settings = make_settings(tmp_path, api_id=111, api_hash="envhash")
    _save_api_credentials(settings, 222, "savedhash")
    assert _has_saved_api(settings) is True
    assert _load_api_credentials(settings) == (222, "savedhash")


def test_corrupt_file_falls_back_to_env(tmp_path: Path) -> None:
    settings = make_settings(tmp_path, api_id=111, api_hash="envhash")
    path = settings.session_dir.parent / "telegram-credentials.json"
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("{not json", encoding="utf-8")
    assert _load_api_credentials(settings) == (111, "envhash")


def test_mask_hash_hides_middle() -> None:
    masked = _mask_hash("0123456789abcdef0123456789abcdef")
    assert masked.startswith("0123")
    assert masked.endswith("cdef")
    assert "*" in masked
    assert _mask_hash("") == ""


def test_safe_bool_handles_sync_values_and_errors() -> None:
    assert _safe_bool(lambda: True) is True
    assert _safe_bool(lambda: False) is False

    def boom() -> bool:
        raise RuntimeError("nope")

    assert _safe_bool(boom) is False
