# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""httpx transports that send an OpenAI client's chat completions through bobr, and every other request as it came.

A chat completion goes to bobr unchanged. Only when the gateway is down (R5) does the transport make the
client's direct call (R8) and answer it in the OpenAI format, so an app that keeps the official OpenAI client
gets the same fallback as the native client. It never retries (R13).
"""

# The transport runs its client's core loop and shares its state.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import contextlib
import json
import time
import zlib
from collections.abc import AsyncIterator, Awaitable, Callable, Iterator
from typing import TYPE_CHECKING, Any, cast

import httpx

from bobr._client import _UNSENDABLE, _messages, _no_answer, _response
from bobr._core import call as core
from bobr._core import fallback, tenancy
from bobr._core.call import CallRequest
from bobr._core.sse import SSEDecoder
from bobr._errors import Error, GatewayUnreachable, VendorError
from bobr._prompts import Prompt
from bobr._types import Message, Result, Usage

if TYPE_CHECKING:
    from bobr._async_client import AsyncClient
    from bobr._client import Client

_CHAT = "/v1/chat/completions"


def _chat_url(base: str) -> httpx.URL:
    """The chat completions URL of a client whose URL is base (no trailing slash)."""
    return httpx.URL(base + _CHAT)


def _is_chat(request: httpx.Request, chat: httpx.URL) -> bool:
    """Whether request is a POST to the client's own chat completions URL. The query is ignored."""
    u = request.url
    return request.method == "POST" and (u.scheme, u.host, u.port, u.path) == (
        chat.scheme,
        chat.host,
        chat.port,
        chat.path,
    )


def _down(answer: httpx.Response | Exception) -> bool:
    """R5 by the core's own test: no answer that is not a timeout, or a 502, 503 or 504 with no X-Bobr-Call-Id
    whose body, once read, holds no final code."""
    if isinstance(answer, httpx.Response):
        try:
            body = answer.content
        except httpx.ResponseNotRead:
            body = b""
        return core.gateway_down(_response(answer, body))
    if isinstance(answer, _UNSENDABLE):  # it never went out: never a gateway that is down, as in the client
        return False
    return isinstance(answer, httpx.TransportError) and core.gateway_down(_no_answer(answer))


def _refused(url: str, what: str) -> GatewayUnreachable:
    return GatewayUnreachable("gateway_unreachable", f"bobr at {url} is down, and {what}", status=0)


def _body(request: httpx.Request) -> dict[str, Any] | None:
    """The request's JSON body when it is an object with a messages list of objects, else None."""
    try:
        body: object = json.loads(request.content)
    except (ValueError, RecursionError):
        return None
    if not isinstance(body, dict):
        return None
    messages: object = cast(dict[str, Any], body).get("messages")
    if not isinstance(messages, list) or not all(isinstance(m, dict) for m in cast(list[object], messages)):
        return None
    return cast(dict[str, Any], body)


def _int(value: object) -> int | None:
    return value if isinstance(value, int) and not isinstance(value, bool) else None


def _str(value: object) -> str | None:
    return value if isinstance(value, str) and value else None


def _uncarried(body: dict[str, Any]) -> str | None:
    """What in body a direct call cannot carry, or None. The direct call sends each message's role and content,
    the model, max tokens, temperature and reasoning effort (R8): without the rest, a JSON-mode request would get
    free text and a tool-calling history a vendor's 400, with no error from bobr."""
    for field in ("tools", "tool_choice", "functions", "function_call"):
        if body.get(field) is not None:
            return field
    response_format: object = body.get("response_format")
    if response_format is not None and response_format != {"type": "text"}:  # text is what a direct call gives
        return "response_format"
    if body.get("n") not in (None, 1):
        return "n other than 1"
    for m in cast(list[dict[str, Any]], body["messages"]):
        for field in ("tool_calls", "function_call"):
            if m.get(field):
                return f"a message with {field}"
        if m.get("role") in ("tool", "function"):
            return f"a message with role {m['role']}"
    return None


def _call_from(request: httpx.Request, url: str, *, direct: bool = True) -> CallRequest:
    """The call a chat completion request makes: its X-Bobr-* headers and its JSON body (item 6).

    Raises GatewayUnreachable when it names no operation or its body cannot be read, sending nothing; for a
    direct call, also when its body uses what a direct call cannot carry.
    """
    h = request.headers  # names in any case
    operation = h.get("x-bobr-operation", "")
    if not operation:
        raise _refused(url, "the request names no operation: send bobr.headers(operation) with it")
    body = _body(request)
    if body is None:
        raise _refused(url, "the request's body cannot be read: it is not a JSON object with a messages list")
    uncarried = _uncarried(body) if direct else None
    if uncarried is not None:
        raise _refused(url, f"the request uses {uncarried}, which a direct call cannot carry")
    temperature: object = body.get("temperature")
    if isinstance(temperature, bool) or not isinstance(temperature, (int, float)):
        temperature = None
    thinking = _str(body.get("reasoning_effort"))
    max_tokens = _int(body.get("max_tokens"))
    try:  # the direct call looks up the config resolved for exactly this pick and privacy (R7)
        privacy = tenancy.privacy_from_header(h.get("x-bobr-privacy", ""))
    except Error:
        raise _refused(url, "the request's X-Bobr-Privacy cannot be read, so no direct call could meet it") from None
    variables: object = body.get("bobr_variables")  # P7: an OpenAI client sends it with extra_body
    if variables is not None and not isinstance(variables, dict):
        raise _refused(url, "the request's body cannot be read: its bobr_variables is not a JSON object")
    name, _, version = h.get("x-bobr-prompt", "").rpartition("@")  # P7: <name>@<version>, for the row
    ok = bool(name) and version.isascii() and version.isdigit() and len(version) < 16
    prompt = Prompt(name, int(version), "", False) if ok else None
    return CallRequest(
        operation,
        _messages(cast(list[Message], body["messages"])),
        model=_str(body.get("model")),
        max_tokens=max_tokens if max_tokens is not None else _int(body.get("max_completion_tokens")),
        temperature=temperature,
        thinking="max" if thinking == "xhigh" else thinking,
        tenant=h.get("x-bobr-tenant") or None,
        entity=h.get("x-bobr-entity") or None,
        unit=h.get("x-bobr-unit") or None,
        session=h.get("x-bobr-session") or None,
        variant=h.get("x-bobr-variant") or None,
        run=h.get("x-bobr-run") or None,
        traceparent=h.get("traceparent") or None,
        pick=h.get("x-bobr-pick") or None,
        privacy=privacy,
        variables=cast(dict[str, Any], variables) if variables is not None else None,
        prompt=prompt,
    )


def _scope(request: httpx.Request, url: str) -> CallRequest | None:
    """The call for the refresh after a success; None when it cannot be read (the post still runs)."""
    try:
        return _call_from(request, url, direct=False)  # bobr carried the whole body: its scope is all R7 needs
    except Error:
        return None


def _wants_stream(request: httpx.Request) -> bool:
    body = _body(request)
    return body is not None and body.get("stream") is True


def _cost_text(usd: float) -> str:
    """A cost with up to 9 decimals and no trailing zeros; "0" for zero."""
    text = f"{usd:.9f}".rstrip("0").rstrip(".")
    return "0" if text in ("", "-0") else text


def _usage(u: Usage) -> dict[str, Any]:
    """The six counts as an OpenAI usage object that R10 reads back to the same six (long writes in writes)."""

    def n(name: str) -> int:
        value: object = cast(dict[str, object], u).get(name)
        return value if isinstance(value, int) else 0

    writes = n("cache_write_tokens") + n("cache_write_long_tokens")
    prompt = n("input_tokens") + n("cache_read_tokens") + writes
    completion = n("output_tokens") + n("reasoning_tokens")
    return {
        "prompt_tokens": prompt,
        "completion_tokens": completion,
        "total_tokens": prompt + completion,
        "prompt_tokens_details": {"cached_tokens": n("cache_read_tokens"), "cache_write_tokens": writes},
        "completion_tokens_details": {"reasoning_tokens": n("reasoning_tokens")},
    }


def _answer(result: Result, stream: bool) -> httpx.Response:
    """A direct call's Result as an OpenAI chat completion (items 7 and 8): JSON, or a short event stream."""
    headers = {
        "Content-Type": "text/event-stream" if stream else "application/json",
        "X-Bobr-Call-Id": result.call_id,
        "X-Bobr-Vendor": result.vendor,
        "X-Bobr-Model": result.model,
        "X-Bobr-Variant": result.variant,
        "X-Bobr-Trace-Id": result.trace_id,  # the direct row's trace id (R15)
    }
    if result.cost_usd is not None:
        headers["X-Bobr-Cost"] = _cost_text(result.cost_usd)
    headers["X-Bobr-Fell-Back"] = "true" if result.fell_back else "false"
    headers["Bobr-Via"] = "direct"
    top = {"id": f"chatcmpl-{result.call_id}", "created": int(time.time()), "model": result.model}
    finish_reason = result.finish_reason or None
    if not stream:
        message = {"role": "assistant", "content": result.text}
        body = {
            **top,
            "object": "chat.completion",
            "choices": [{"index": 0, "message": message, "finish_reason": finish_reason}],
            "usage": _usage(result.usage),
        }
        content = json.dumps(body).encode()
    else:
        chunk: dict[str, Any] = {**top, "object": "chat.completion.chunk"}
        text: dict[str, Any] = {
            **chunk,
            "choices": [{"index": 0, "delta": {"role": "assistant", "content": result.text}, "finish_reason": None}],
        }
        last: dict[str, Any] = {
            **chunk,
            "choices": [{"index": 0, "delta": {}, "finish_reason": finish_reason}],
            "usage": _usage(result.usage),
        }
        content = f"data: {json.dumps(text)}\n\ndata: {json.dumps(last)}\n\ndata: [DONE]\n\n".encode()
    return httpx.Response(200, headers=httpx.Headers(headers, encoding="utf-8"), content=content)


def _vendor_error_answer(err: VendorError) -> httpx.Response:
    """A direct call the vendor answered with an error status, as that status (item 9)."""
    headers = {"Content-Type": "application/json", "x-should-retry": "false", "Bobr-Via": "direct"}
    if err.call_id:
        headers["X-Bobr-Call-Id"] = err.call_id
    body = {"error": {"code": "vendor_error", "type": "vendor_error", "message": err.message}}
    return httpx.Response(err.status, headers=headers, content=json.dumps(body).encode())


def _has_status(err: Error) -> bool:
    """Whether err is a vendor's answer the official client reads as an error status: not 0, not 2xx."""
    return isinstance(err, VendorError) and err.status > 0 and not 200 <= err.status < 300


_AS_TRANSPORT_ERROR: dict[type[Error], type[Error]] = {}


def _transport_error(err: Error, request: httpx.Request) -> Error:
    """err as an instance of its own class and of httpx.TransportError, with the same six fields.

    The official client wraps only httpx's request errors as APIConnectionError (with the error as its
    __cause__); any other exception would escape it unwrapped. This one is both, so the app's except
    clauses for the OpenAI client and for bobr.Error both see it.
    """
    cls = type(err)
    sub = _AS_TRANSPORT_ERROR.get(cls)
    if sub is None:
        sub = cast(type[Error], type(cls.__name__, (cls, httpx.TransportError), {"__doc__": cls.__doc__}))
        _AS_TRANSPORT_ERROR[cls] = sub
    out = sub(
        err.code,
        err.message,
        status=err.status,
        retry_after_ms=err.retry_after_ms,
        call_id=err.call_id,
        retryable=err.retryable,
    )
    cast(httpx.TransportError, out).request = request
    return out.with_traceback(err.__traceback__)


def _unsendable(request: httpx.Request, name: str) -> httpx.LocalProtocolError:
    """The error for a request httpx would not send, as the client's loop gives it: only the class name of
    httpx's error, whose message may hold a header value (a key). Raise it after the except clause."""
    return httpx.LocalProtocolError(f"the request could not be sent as given ({name})", request=request)


_INFLATE = {"gzip": zlib.MAX_WBITS | 16, "deflate": zlib.MAX_WBITS}
"""The zlib window bits of each Content-Encoding the transport reads an event stream through, as httpx reads it."""


class _Ending:
    """Whether a 200 body from bobr ended as a success: read to its end, or for an event stream up to its
    data: [DONE] line with no error chunk before it (R3). The official client stops reading at [DONE].

    The body comes as sent, before httpx decodes it for the app. An event stream a proxy gzipped or deflated
    is read through zlib; under any other encoding it is read like any other body, to its end.
    """

    def __init__(self, response: httpx.Response) -> None:
        sse = response.headers.get("content-type", "").startswith("text/event-stream")
        encoding = response.headers.get("content-encoding", "").strip().lower()
        if encoding in ("", "identity"):
            self._inflate = None
        elif encoding in _INFLATE:
            self._inflate = zlib.decompressobj(_INFLATE[encoding])
        else:
            self._inflate, sse = None, False
        self._decoder = SSEDecoder() if sse else None
        self._done = False
        self._failed = False

    @property
    def ok(self) -> bool:
        return self._done and not self._failed

    def saw(self, chunk: bytes) -> None:
        """Watch one chunk of the body as it goes to the app."""
        if self._decoder is None or self._done or self._failed:
            return
        try:
            if self._inflate is not None:
                chunk = self._inflate.decompress(chunk)
            self._payloads(self._decoder.feed(chunk))
        except (Error, zlib.error):  # a line longer than the decoder takes, or a body zlib cannot read
            self._failed = True

    def end(self) -> None:
        """The body was read to its end."""
        if self._decoder is None:
            self._done = True
        elif not (self._done or self._failed):
            try:
                tail = self._decoder.feed(self._inflate.flush()) if self._inflate is not None else []
            except (Error, zlib.error):
                self._failed = True
                return
            self._payloads(tail + self._decoder.end())  # an event stream that ends before [DONE] is no success

    def _payloads(self, payloads: list[str]) -> None:
        for payload in payloads:
            if payload == "[DONE]":
                self._done = True
                return
            if '"error"' in payload and _error_chunk(payload):
                self._failed = True
                return


def _error_chunk(payload: str) -> bool:
    try:
        chunk: object = json.loads(payload)
    except (ValueError, RecursionError):
        return False
    return isinstance(chunk, dict) and isinstance(cast(dict[str, object], chunk).get("error"), dict)


class _AfterBody(httpx.SyncByteStream):
    """A 200 body from bobr that runs after() once, when it is closed after a successful end."""

    def __init__(self, inner: httpx.SyncByteStream, ending: _Ending, after: Callable[[], None]) -> None:
        self._inner = inner
        self._ending = ending
        self._after = after
        self._closed = False

    def __iter__(self) -> Iterator[bytes]:
        for chunk in self._inner:
            self._ending.saw(chunk)
            yield chunk
        self._ending.end()

    def close(self) -> None:
        if self._closed:
            return
        self._closed = True
        try:
            self._inner.close()
        finally:
            if self._ending.ok:
                with contextlib.suppress(Exception):  # bookkeeping never fails the call (constraint 12)
                    self._after()


class _AsyncAfterBody(httpx.AsyncByteStream):
    """The async _AfterBody."""

    def __init__(self, inner: httpx.AsyncByteStream, ending: _Ending, after: Callable[[], Awaitable[None]]) -> None:
        self._inner = inner
        self._ending = ending
        self._after = after
        self._closed = False

    async def __aiter__(self) -> AsyncIterator[bytes]:
        async for chunk in self._inner:
            self._ending.saw(chunk)
            yield chunk
        self._ending.end()

    async def aclose(self) -> None:
        if self._closed:
            return
        self._closed = True
        try:
            await self._inner.aclose()
        finally:
            if self._ending.ok:
                with contextlib.suppress(Exception):
                    await self._after()


def _via_gateway(
    response: httpx.Response, request: httpx.Request, stream: httpx.SyncByteStream | httpx.AsyncByteStream | None
) -> httpx.Response:
    """bobr's answer with Bobr-Via: gateway, and for a 200 the given body stream in place of its own."""
    response.headers["Bobr-Via"] = "gateway"
    if stream is None:
        return response
    return httpx.Response(
        response.status_code, headers=response.headers, stream=stream, extensions=response.extensions, request=request
    )


class BobrTransport(httpx.BaseTransport):
    """Sends chat completions through a Client, with its fallback, and passes every other request to inner."""

    def __init__(self, client: Client, inner: httpx.BaseTransport | None = None) -> None:
        self._client = client
        self._inner = inner or httpx.HTTPTransport()
        self._chat = _chat_url(client.url)

    def __repr__(self) -> str:
        return f"BobrTransport(url={self._client.url!r})"  # never a key

    def handle_request(self, request: httpx.Request) -> httpx.Response:
        """Answer one request."""
        if not _is_chat(request, self._chat):
            return self._inner.handle_request(request)
        request.read()  # the body stays the same bytes for bobr, and is readable for a direct call
        try:
            response = self._inner.handle_request(request)
        except _UNSENDABLE as e:
            refused = type(e).__name__
        except httpx.TransportError as e:
            if not _down(e):
                raise  # a timeout: the gateway may still be calling the vendor
            return self._direct(request)
        else:
            if _down(response):
                with contextlib.suppress(Exception):
                    response.read()
                if not _down(response):  # its body holds a final code: bobr's own error, never a fallback (R5)
                    return _via_gateway(response, request, None)
                response.close()
                return self._direct(request)
            if response.status_code != 200:
                return _via_gateway(response, request, None)
            inner = cast(httpx.SyncByteStream, response.stream)
            body = _AfterBody(inner, _Ending(response), lambda: self._after(request))
            return _via_gateway(response, request, body)
        raise _unsendable(request, refused)

    def close(self) -> None:
        self._inner.close()

    def _after(self, request: httpx.Request) -> None:
        """What the native client runs after a successful call: R7's refresh, then R11's post."""
        client = self._client
        client._run(core.after_success(client._state, _scope(request, client.url)))

    def _direct(self, request: httpx.Request) -> httpx.Response:
        """R8's direct call through the client's core, answered in the OpenAI format."""
        client = self._client
        try:
            req = _call_from(request, client.url)
            result = client._run(fallback.direct_call(client._state, req))
        except Error as e:
            if _has_status(e):
                return _vendor_error_answer(cast(VendorError, e))
            raise _transport_error(e, request) from None
        return _answer(result, _wants_stream(request))


class AsyncBobrTransport(httpx.AsyncBaseTransport):
    """Sends chat completions through an AsyncClient, with its fallback, and passes every other request to inner."""

    def __init__(self, client: AsyncClient, inner: httpx.AsyncBaseTransport | None = None) -> None:
        self._client = client
        self._inner = inner or httpx.AsyncHTTPTransport()
        self._chat = _chat_url(client.url)

    def __repr__(self) -> str:
        return f"AsyncBobrTransport(url={self._client.url!r})"  # never a key

    async def handle_async_request(self, request: httpx.Request) -> httpx.Response:
        """Answer one request."""
        if not _is_chat(request, self._chat):
            return await self._inner.handle_async_request(request)
        await request.aread()
        try:
            response = await self._inner.handle_async_request(request)
        except _UNSENDABLE as e:
            refused = type(e).__name__
        except httpx.TransportError as e:
            if not _down(e):
                raise
            return await self._direct(request)
        else:
            if _down(response):
                with contextlib.suppress(Exception):
                    await response.aread()
                if not _down(response):
                    return _via_gateway(response, request, None)
                await response.aclose()
                return await self._direct(request)
            if response.status_code != 200:
                return _via_gateway(response, request, None)
            inner = cast(httpx.AsyncByteStream, response.stream)
            body = _AsyncAfterBody(inner, _Ending(response), lambda: self._after(request))
            return _via_gateway(response, request, body)
        raise _unsendable(request, refused)

    async def aclose(self) -> None:
        await self._inner.aclose()

    async def _after(self, request: httpx.Request) -> None:
        client = self._client
        await client._run(core.after_success(client._state, _scope(request, client.url)))

    async def _direct(self, request: httpx.Request) -> httpx.Response:
        client = self._client
        try:
            req = _call_from(request, client.url)
            result = await client._run(fallback.direct_call(client._state, req))
        except Error as e:
            if _has_status(e):
                return _vendor_error_answer(cast(VendorError, e))
            raise _transport_error(e, request) from None
        return _answer(result, _wants_stream(request))
