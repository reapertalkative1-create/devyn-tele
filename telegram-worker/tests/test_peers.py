"""Unit tests for peer reference parsing."""

from __future__ import annotations

import pytest

from devyn_worker.peers import parse_ref


@pytest.mark.parametrize(
    ("raw", "username"),
    [
        ("@itviet", "itviet"),
        ("itviet", "itviet"),
        ("https://t.me/itviet", "itviet"),
        ("t.me/itviet", "itviet"),
        ("https://telegram.me/itviet/", "itviet"),
        ("t.me/s/itviet", "itviet"),
    ],
)
def test_parse_username_forms(raw: str, username: str) -> None:
    ref = parse_ref(raw)
    assert ref.username == username
    assert not ref.is_invite


@pytest.mark.parametrize(
    "raw", ["https://t.me/+AbCdEfGhIj", "t.me/joinchat/AbCdEfGhIj", "t.me/+AbCdEfGhIj"]
)
def test_parse_invite_links(raw: str) -> None:
    ref = parse_ref(raw)
    assert ref.is_invite
    assert ref.invite == "AbCdEfGhIj"


def test_parse_numeric_id() -> None:
    ref = parse_ref("-1001234567890")
    assert ref.numeric_id == -1001234567890


@pytest.mark.parametrize("raw", ["", "   ", "hello world", "t.me/", "@", "###"])
def test_parse_rejects_garbage(raw: str) -> None:
    with pytest.raises(ValueError):
        parse_ref(raw)
