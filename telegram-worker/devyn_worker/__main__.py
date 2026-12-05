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
    logging.getLogger("devyn.worker").info(
        "telegram worker on %s:%s (telegram configured=%s)", host, port, settings.configured
    )
    if not settings.configured:
        logging.getLogger("devyn.worker").warning(
            "DEVYN_TG_API_ID / DEVYN_TG_API_HASH chưa cấu hình; các thao tác Telegram sẽ trả 503"
        )
    service = TelethonService(settings)
    web.run_app(
        create_app(settings, service),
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
