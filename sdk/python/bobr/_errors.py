# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The SDK's errors: each carries the six fields of R4."""

from __future__ import annotations


class Error(Exception):
    """Every SDK error: the six fields of R4."""

    def __init__(
        self,
        code: str,
        message: str,
        *,
        status: int = 0,
        retry_after_ms: int = 0,
        call_id: str = "",
        retryable: bool = False,
    ) -> None:
        super().__init__(f"{code}: {message}")
        self.code = code
        self.message = message
        self.status = status
        self.retry_after_ms = retry_after_ms
        self.call_id = call_id
        self.retryable = retryable


class GatewayUnreachable(Error):
    """gateway_unreachable: bobr gave no answer, and no direct call could be made."""


class VendorError(Error):
    """vendor_error: a direct call failed."""


class Timeout(Error):
    """timeout: the timeout passed before the response headers (R6)."""


class StreamError(Error):
    """stream_error, or the code of an error chunk: a stream broke (R3)."""


class BadResponse(Error):
    """bad_response: a 200 answer that is not a JSON object."""


class APIError(Error):
    """Any error answer from bobr (R4)."""


class AuthError(APIError):
    """401 or 403."""


class RateLimited(APIError):
    """429."""


class InvalidRequest(APIError):
    """400, 404 or 422."""


class UpstreamError(APIError):
    """502, 503 or 504."""


def api_error(
    code: str,
    message: str,
    *,
    status: int,
    retry_after_ms: int = 0,
    call_id: str = "",
    retryable: bool = False,
) -> APIError:
    """The APIError subclass for status, with the six fields of R4."""
    cls = _BY_STATUS.get(status, APIError)
    return cls(code, message, status=status, retry_after_ms=retry_after_ms, call_id=call_id, retryable=retryable)


_BY_STATUS: dict[int, type[APIError]] = {
    400: InvalidRequest,
    401: AuthError,
    403: AuthError,
    404: InvalidRequest,
    422: InvalidRequest,
    429: RateLimited,
    502: UpstreamError,
    503: UpstreamError,
    504: UpstreamError,
}
"""The APIError subclass of each status that has one."""
