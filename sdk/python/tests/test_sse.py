# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The text/event-stream decoder (R3): data: lines, line endings, the last line and the line limit."""

from __future__ import annotations

import pytest

from bobr._core import sse
from bobr._errors import StreamError

BODY = b'data: {"a":1}\n\ndata:{"b":2}\n: comment\nevent: x\nid: 1\nretry: 5\ndata:  two spaces\n'
PAYLOADS = ['{"a":1}', '{"b":2}', " two spaces"]


def feed_all(pieces: list[bytes]) -> list[str]:
    """Every payload one decoder gives for pieces fed in order, end() included."""
    d = sse.SSEDecoder()
    out: list[str] = []
    for piece in pieces:
        out += d.feed(piece)
    return out + d.end()


def test_data_lines() -> None:
    d = sse.SSEDecoder()
    assert d.feed(BODY) == PAYLOADS
    assert d.end() == []
    assert feed_all([b": comment\nevent: x\nid: 1\nretry: 5\n\n"]) == []
    assert feed_all([b"data:\n"]) == [""]  # an empty payload is still a payload
    assert feed_all([b"data\n", b"Data: x\n", b" data: x\n"]) == []  # not a data: line


def test_payload_utf8() -> None:
    text = "data: héllo ✓\n".encode()
    assert feed_all([text[i : i + 1] for i in range(len(text))]) == ["héllo ✓"]  # a character split across feeds
    assert feed_all([b"data: \xff\n"]) == ["�"]  # invalid bytes are replaced


def test_line_endings_split() -> None:
    assert feed_all([BODY[i : i + 1] for i in range(len(BODY))]) == PAYLOADS
    crlf = BODY.replace(b"\n", b"\r\n")
    assert feed_all([crlf]) == PAYLOADS
    assert feed_all([crlf[i : i + 1] for i in range(len(crlf))]) == PAYLOADS
    cr = BODY.replace(b"\n", b"\r")
    assert feed_all([cr]) == PAYLOADS
    assert feed_all([cr[i : i + 1] for i in range(len(cr))]) == PAYLOADS

    # A \r at the end of one feed and a \n at the start of the next are one ending, not an empty line between.
    d = sse.SSEDecoder()
    assert d.feed(b"data: a\r") == ["a"]  # a lone \r ends the line at once
    assert d.feed(b"\ndata: b\r\n") == ["b"]
    assert d.end() == []
    d = sse.SSEDecoder()
    assert d.feed(b"data: a\r") == ["a"]
    assert d.feed(b"\n") == []
    assert d.feed(b"\ndata: b\n") == ["b"]  # this \n is a blank line of its own

    # Only the \n right after the \r belongs to it.
    d = sse.SSEDecoder()
    assert d.feed(b"data: a\r") == ["a"]
    assert d.feed(b"data: b\n") == ["b"]


def test_end_without_newline() -> None:
    d = sse.SSEDecoder()
    assert d.feed(b"data: x\ndata: [DONE]") == ["x"]
    assert d.end() == ["[DONE]"]
    assert d.end() == []
    d = sse.SSEDecoder()
    assert d.feed(b": no data line") == []
    assert d.end() == []
    assert sse.SSEDecoder().end() == []


def test_long_line(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(sse, "MAX_LINE", 64)
    ok = b"data: " + b"x" * 58  # 64 bytes: the longest line
    assert feed_all([ok + b"\n"]) == ["x" * 58]
    assert feed_all([ok]) == ["x" * 58]
    long = b"data: " + b"x" * 59  # 65 bytes
    for pieces in ([long + b"\n"], [long], [long[i : i + 10] for i in range(0, len(long), 10)], [b"data: x\n" + long]):
        d = sse.SSEDecoder()
        with pytest.raises(StreamError) as err:
            for piece in pieces:
                d.feed(piece)
            d.end()
        assert (err.value.code, err.value.status) == ("stream_error", 200)
        assert err.value.message == "an event line is longer than 16 MiB"
    # A line with no ending raises while it grows, before it ends, so it cannot fill memory.
    d = sse.SSEDecoder()
    d.feed(b"x" * 64)
    with pytest.raises(StreamError):
        d.feed(b"x")
    # Many short lines in one feed are fine: the limit is per line.
    assert feed_all([b"data: a\n" * 100]) == ["a"] * 100
