"""Worker configuration loaded from environment variables only."""

from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path


def _env(key: str, default: str = "") -> str:
    return (os.environ.get(key) or default).strip()


def _env_int(key: str, default: int) -> int:
    try:
        return int(_env(key, str(default)))
    except ValueError:
        return default


def _load_dotenv() -> None:
    """Load the nearest .env without overwriting real environment variables."""
    candidates = [Path.cwd(), Path(__file__).resolve().parent.parent]
    for base in candidates:
        for parent in [base, *base.parents]:
            path = parent / ".env"
            if not path.is_file():
                continue
            try:
                for raw in path.read_text(encoding="utf-8").splitlines():
                    line = raw.strip()
                    if not line or line.startswith("#") or "=" not in line:
                        continue
                    key, value = line.split("=", 1)
                    key = key.strip().removeprefix("export ").strip()
                    value = value.strip().strip("\"'")
                    if key and key not in os.environ:
                        os.environ[key] = value
            except OSError:
                continue
            return


_load_dotenv()


@dataclass(frozen=True, slots=True)
class Settings:
    addr: str
    token: str
    api_id: int
    api_hash: str
    session_dir: Path
    max_targets: int
    default_delay_ms: int

    @property
    def configured(self) -> bool:
        return self.api_id > 0 and bool(self.api_hash)

    @property
    def upload_dir(self) -> Path:
        path = self.session_dir.parent / "uploads"
        path.mkdir(parents=True, exist_ok=True)
        return path

def load_settings() -> Settings:
    root = Path(_env("DEVYN_ROOT", str(Path(__file__).resolve().parent.parent.parent))) 
    session_dir = Path(_env("DEVYN_TG_SESSION_DIR", str(root / "data" / "telegram-sessions")))
    return Settings(
        addr=_env("DEVYN_WORKER_ADDR", "127.0.0.1:8090"),
        token=_env("DEVYN_WORKER_TOKEN", ""),
        api_id=_env_int("DEVYN_TG_API_ID", 0),
        api_hash=_env("DEVYN_TG_API_HASH", ""),
        session_dir=session_dir.resolve(),
        max_targets=max(1, _env_int("DEVYN_MAX_TARGETS", 200)),
        default_delay_ms=max(0, _env_int("DEVYN_DEFAULT_DELAY_MS", 4000)),
    )
