"""Peer reference parsing shared by resolve and forward code."""

from __future__ import annotations

import re
from dataclasses import dataclass

_USERNAME = re.compile(r"^@?([A-Za-z][A-Za-z0-9_]{3,31})$")
_INVITE = re.compile(r"^(?:https?://)?t(?:elegram)?\.me/(?:\+|\bjoinchat/)([A-Za-z0-9_-]{8,})$", re.I)
_TME = re.compile(r"^(?:https?://)?t(?:elegram)?\.me/(?:s/)?([A-Za-z][A-Za-z0-9_]{3,31})/?$", re.I)


@dataclass(frozen=True, slots=True)
class PeerRef:
    """A parsed Telegram peer reference."""

    raw: str
    username: str = ""
    invite: str = ""
    numeric_id: int = 0

    @property
    def is_invite(self) -> bool:
        return bool(self.invite)


def parse_ref(raw: str) -> PeerRef:
    """Parse @username, t.me/username, t.me/+hash and numeric ids."""
    value = (raw or "").strip()
    if not value:
        raise ValueError("Tham chiếu nhóm trống")

    invite = _INVITE.match(value)
    if invite:
        return PeerRef(raw=value, invite=invite.group(1))

    link = _TME.match(value)
    if link:
        return PeerRef(raw=value, username=link.group(1))

    username = _USERNAME.match(value)
    if username:
        return PeerRef(raw=value, username=username.group(1))

    if value.lstrip("-").isdigit():
        return PeerRef(raw=value, numeric_id=int(value))

    raise ValueError(f"Không hiểu tham chiếu: {value}")
