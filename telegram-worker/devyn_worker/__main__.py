"""Worker entrypoint: `python -m devyn_worker`."""

from __future__ import annotations

import asyncio
import logging
import sys

from aiohttp import web

from .api import create_app
from .config import load_settings
from .telegram import TelethonService


def main() -> int:
    logging.basicConfig(
        level=logging.INFO,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
        stream=sys.stdout,
    )
    settings = load_settings()
    host, _, port = settings.addr.rpartition(":")
    if not host:
        host, port = "127.0.0.1", settings.addr
    log = logging.getLogger("devyn.worker")
    log.info(
        "telegram worker on %s:%s (telegram configured=%s)", host, port, settings.configured
    )
    # Telethon's AES falls back to pure Python unless cryptg is importable. The
    # C extension releases the GIL, so encryption of every forward runs on its
    # own core instead of competing with the asyncio loop.
    try:
        import cryptg  # noqa: F401
    except Exception:  # pragma: no cover - optional speed-up
        log.warning("cryptg khong co; Telethon se dung pyaes (cham hon tren nhieu nhan)")
    else:
        log.info("cryptg san sang (ma hoa Telethon chay ngoai GIL)")
    if not settings.configured:
        logging.getLogger("devyn.worker").warning(
            "DEVYN_TG_API_ID / DEVYN_TG_API_HASH chưa cấu hình; các thao tác Telegram sẽ trả 503"
        )
    service = TelethonService(settings)
    app = create_app(settings, service)

    async def _startup(_: web.Application) -> None:
        hydrate = getattr(service, "hydrate", None)
        if hydrate is not None:
            await hydrate()

    app.on_startup.append(_startup)
    web.run_app(
        app,
        host=host,
        port=int(port),
        print=None,
        access_log=None,
    )
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except KeyboardInterrupt:
        raise SystemExit(0)
