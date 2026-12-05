"""Devyn Telegram worker.

Thin Telegram integration layer used by the Go backend. It is deliberately
small: authenticate with a user account, resolve peers, and forward messages
from a source channel to already-authorised targets.
"""

__version__ = "1.0.0"
