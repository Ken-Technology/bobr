# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The SDK's errors: each carries the six fields of R4."""

from __future__ import annotations

# The final codes: bobr's answers that end a call for good. An answer with one is never the gateway being down,
# with or without X-Bobr-Call-Id, and is never retryable: falling back would send the prompt to a vendor that does
# not meet the call's requirement, or on the app's key in place of the tenant's.
PRIVACY_UNMET = "privacy_unmet"  # no vendor of the model meets the call's privacy requirement
PICK_NOT_ALLOWED = "pick_not_allowed"  # the picked model is not on the operation's allow-list
TENANT_KEY_REQUIRED = "tenant_key_required"  # the model runs only on a tenant's own key, and the tenant has none
TENANT_KEY_REJECTED = "tenant_key_rejected"  # the vendor refused the tenant's own key
FINAL_CODES: frozenset[str] = frozenset({PRIVACY_UNMET, PICK_NOT_ALLOWED, TENANT_KEY_REQUIRED, TENANT_KEY_REJECTED})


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


class InvalidOption(Error, ValueError):
    """invalid: an option the SDK refuses before anything is sent (a privacy region, a pick's scope)."""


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
