# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""client.batch: batch jobs (R19). A caller creates a job with one operation and a deadline, adds rows (each one
request with the caller's custom_id), starts it, waits, and reads the results by cursor.

A job has no fallback: it needs bobr to track its vendor batches, so when bobr is down every method raises
GatewayUnreachable (status 0), sends nothing to any vendor and queues no ledger row. Each request is sent once
(R13). Jobs and results are bobr's JSON as sent.
"""

# The classes run their client's core loop on its state.
# pyright: reportPrivateUsage=false

from __future__ import annotations

import asyncio
import time
from collections.abc import AsyncIterator, Awaitable, Callable, Iterator, Sequence
from typing import TYPE_CHECKING, Any

from bobr._core import batch as core
from bobr._types import BatchAdded, BatchJob, BatchRow, BatchRowResult

if TYPE_CHECKING:
    from bobr._async_client import AsyncClient
    from bobr._client import Client

sleep: Callable[[float], None] = time.sleep
"""What BatchJobHandle.wait sleeps with. Tests replace it."""

async_sleep: Callable[[float], Awaitable[None]] = asyncio.sleep
"""What AsyncBatchJobHandle.wait sleeps with, so cancelling the task stops the wait. Tests replace it."""


def _spec(
    operation: str,
    *,
    within: str | None,
    deadline: str | None,
    lanes: Sequence[str] | None,
    escalate: str | None,
    max_cost_usd: float | None,
    confidence: float | None,
    max_concurrency: int | None,
    **extra: Any,
) -> dict[str, Any]:
    """The job spec on the wire, each argument that is not None in snake_case."""
    return core.spec(
        operation,
        within=within,
        deadline=deadline,
        lanes=lanes,
        escalate=escalate,
        max_cost_usd=max_cost_usd,
        confidence=confidence,
        max_concurrency=max_concurrency,
        **extra,
    )


class Batch:
    """client.batch: submit, open, plan and get a batch job."""

    def __init__(self, client: Client) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"Batch(url={self._client.url!r})"  # never the key

    def submit(
        self,
        operation: str,
        rows: Sequence[BatchRow],
        *,
        within: str | None = None,
        deadline: str | None = None,
        lanes: Sequence[str] | None = None,
        escalate: str | None = None,
        max_cost_usd: float | None = None,
        confidence: float | None = None,
        max_concurrency: int | None = None,
        page_rows: int = core.MAX_PAGE_ROWS,
    ) -> BatchJobHandle:
        """Create a job, add rows in pages of at most page_rows rows (1 to 10,000) and 32 MiB, in order, and start it.

        within: how long the job may take from its start, such as "4h" (5m to 168h); not with deadline (RFC 3339).
        lanes: sync, flex, batch; None means all. escalate: "never" (bobr's default when None: a late job finishes
        late and cheap) or "auto" (needs max_cost_usd). When an add or the start fails, the job is cancelled once
        with the reason "submit failed" and the first error is raised. A row whose custom_id is already in the job
        is skipped and counted, not an error.
        """
        job_spec = _spec(
            operation,
            within=within,
            deadline=deadline,
            lanes=lanes,
            escalate=escalate,
            max_cost_usd=max_cost_usd,
            confidence=confidence,
            max_concurrency=max_concurrency,
        )
        job, sums = self._client._run(core.submit(self._client._state, job_spec, rows, page_rows=page_rows))
        return BatchJobHandle(self._client, job, sums.added, sums.skipped)

    def open(
        self,
        operation: str,
        *,
        within: str | None = None,
        deadline: str | None = None,
        lanes: Sequence[str] | None = None,
        escalate: str | None = None,
        max_cost_usd: float | None = None,
        confidence: float | None = None,
        max_concurrency: int | None = None,
        min_chunk_rows: int | None = None,
        max_wait_s: int | None = None,
    ) -> BatchJobHandle:
        """Create an open job and start it: rows go in with add() until close().

        min_chunk_rows: the rows a chunk waits for (bobr's default 1,000). max_wait_s: the longest the oldest queued
        row waits, in seconds (bobr's default 300). When the start fails, the draft is cancelled once with the
        reason "open failed" and the start's error is raised.
        """
        job_spec = _spec(
            operation,
            within=within,
            deadline=deadline,
            lanes=lanes,
            escalate=escalate,
            max_cost_usd=max_cost_usd,
            confidence=confidence,
            max_concurrency=max_concurrency,
            open=True,
            min_chunk_rows=min_chunk_rows,
            max_wait_s=max_wait_s,
        )
        return BatchJobHandle(self._client, self._client._run(core.open_job(self._client._state, job_spec)))

    def plan(
        self,
        operation: str,
        rows: Sequence[BatchRow],
        *,
        within: str | None = None,
        deadline: str | None = None,
        lanes: Sequence[str] | None = None,
        escalate: str | None = None,
        max_cost_usd: float | None = None,
        confidence: float | None = None,
        max_concurrency: int | None = None,
    ) -> dict[str, Any]:
        """Which lane and vendor would run each row (up to 10,000), at what estimated cost: bobr's BatchPlan as it
        came. bobr stores nothing."""
        job_spec = _spec(
            operation,
            within=within,
            deadline=deadline,
            lanes=lanes,
            escalate=escalate,
            max_cost_usd=max_cost_usd,
            confidence=confidence,
            max_concurrency=max_concurrency,
        )
        return self._client._run(core.plan(self._client._state, job_spec, rows))

    def get(self, job_id: str) -> BatchJobHandle:
        """Read a job. A call key that did not create it gets 404 not_found."""
        return BatchJobHandle(self._client, self._client._run(core.get(self._client._state, job_id)))


class BatchJobHandle:
    """One batch job: its id, the last job bobr answered, and the methods on it."""

    id: str
    job: BatchJob  # the last job bobr answered
    added: int  # submit's sums; 0 for open and get
    skipped: int

    def __init__(self, client: Client, job: BatchJob, added: int = 0, skipped: int = 0) -> None:
        self._client = client
        self.id = job.get("id", "")  # the core checked it
        self.job = job
        self.added = added
        self.skipped = skipped

    def __repr__(self) -> str:
        return f"BatchJobHandle(id={self.id!r}, state={self.job.get('state')!r})"

    def add(self, rows: Sequence[BatchRow], *, page_rows: int = core.MAX_PAGE_ROWS) -> BatchAdded:
        """Add rows to an open job in pages, as submit does, and return the sums."""
        return self._client._run(core.add(self._client._state, self.id, rows, page_rows=page_rows))

    def close(self) -> BatchJob:
        """Stop an open job from taking rows; it runs the rows it has."""
        return self._keep(self._client._run(core.close(self._client._state, self.id)))

    def cancel(self, reason: str | None = None) -> BatchJob:
        """Cancel the job, with the reason when one is given."""
        return self._keep(self._client._run(core.cancel(self._client._state, self.id, reason)))

    def refresh(self) -> BatchJob:
        """Read the job again."""
        return self._keep(self._client._run(core.get(self._client._state, self.id)))

    def wait(self, *, first_delay: float = 1.0, max_delay: float = 30.0) -> BatchJob:
        """Read the job after first_delay seconds, then after each wait doubled up to max_delay, until it is
        completed or canceled, and return it. A failed read raises and is not retried (R13)."""
        delay: float | None = None
        while True:
            delay = core.next_delay(delay, first_delay, max_delay)
            sleep(delay)
            job = self.refresh()
            if job.get("state") in core.ENDED:
                return job

    def results(self, *, state: str | None = None, limit: int = core.MAX_RESULTS) -> Iterator[BatchRowResult]:
        """Every row result in the order bobr sent them, read in pages of limit (1 to 1,000) by next_cursor. Without
        state, bobr sends only finished rows. A bad limit raises ValueError here, before anything is sent."""
        core.check_limit(limit)
        return self._results(state, limit)

    def _results(self, state: str | None, limit: int) -> Iterator[BatchRowResult]:
        after: str | None = None
        while True:
            gen = core.results_page(self._client._state, self.id, row_state=state, limit=limit, after=after)
            rows, after = self._client._run(gen)
            yield from rows
            if not after:
                return

    def _keep(self, job: BatchJob) -> BatchJob:
        self.job = job
        return job


class AsyncBatch:
    """AsyncClient.batch: Batch, awaited."""

    def __init__(self, client: AsyncClient) -> None:
        self._client = client

    def __repr__(self) -> str:
        return f"AsyncBatch(url={self._client.url!r})"  # never the key

    async def submit(
        self,
        operation: str,
        rows: Sequence[BatchRow],
        *,
        within: str | None = None,
        deadline: str | None = None,
        lanes: Sequence[str] | None = None,
        escalate: str | None = None,
        max_cost_usd: float | None = None,
        confidence: float | None = None,
        max_concurrency: int | None = None,
        page_rows: int = core.MAX_PAGE_ROWS,
    ) -> AsyncBatchJobHandle:
        """Create a job, add the rows in pages, and start it: Batch.submit, awaited."""
        job_spec = _spec(
            operation,
            within=within,
            deadline=deadline,
            lanes=lanes,
            escalate=escalate,
            max_cost_usd=max_cost_usd,
            confidence=confidence,
            max_concurrency=max_concurrency,
        )
        job, sums = await self._client._run(core.submit(self._client._state, job_spec, rows, page_rows=page_rows))
        return AsyncBatchJobHandle(self._client, job, sums.added, sums.skipped)

    async def open(
        self,
        operation: str,
        *,
        within: str | None = None,
        deadline: str | None = None,
        lanes: Sequence[str] | None = None,
        escalate: str | None = None,
        max_cost_usd: float | None = None,
        confidence: float | None = None,
        max_concurrency: int | None = None,
        min_chunk_rows: int | None = None,
        max_wait_s: int | None = None,
    ) -> AsyncBatchJobHandle:
        """Create an open job and start it: Batch.open, awaited."""
        job_spec = _spec(
            operation,
            within=within,
            deadline=deadline,
            lanes=lanes,
            escalate=escalate,
            max_cost_usd=max_cost_usd,
            confidence=confidence,
            max_concurrency=max_concurrency,
            open=True,
            min_chunk_rows=min_chunk_rows,
            max_wait_s=max_wait_s,
        )
        return AsyncBatchJobHandle(self._client, await self._client._run(core.open_job(self._client._state, job_spec)))

    async def plan(
        self,
        operation: str,
        rows: Sequence[BatchRow],
        *,
        within: str | None = None,
        deadline: str | None = None,
        lanes: Sequence[str] | None = None,
        escalate: str | None = None,
        max_cost_usd: float | None = None,
        confidence: float | None = None,
        max_concurrency: int | None = None,
    ) -> dict[str, Any]:
        """bobr's BatchPlan for these rows: Batch.plan, awaited."""
        job_spec = _spec(
            operation,
            within=within,
            deadline=deadline,
            lanes=lanes,
            escalate=escalate,
            max_cost_usd=max_cost_usd,
            confidence=confidence,
            max_concurrency=max_concurrency,
        )
        return await self._client._run(core.plan(self._client._state, job_spec, rows))

    async def get(self, job_id: str) -> AsyncBatchJobHandle:
        """Read a job: Batch.get, awaited."""
        return AsyncBatchJobHandle(self._client, await self._client._run(core.get(self._client._state, job_id)))


class AsyncBatchJobHandle:
    """One batch job of an AsyncClient: BatchJobHandle, awaited. results() is an async generator."""

    id: str
    job: BatchJob  # the last job bobr answered
    added: int  # submit's sums; 0 for open and get
    skipped: int

    def __init__(self, client: AsyncClient, job: BatchJob, added: int = 0, skipped: int = 0) -> None:
        self._client = client
        self.id = job.get("id", "")  # the core checked it
        self.job = job
        self.added = added
        self.skipped = skipped

    def __repr__(self) -> str:
        return f"AsyncBatchJobHandle(id={self.id!r}, state={self.job.get('state')!r})"

    async def add(self, rows: Sequence[BatchRow], *, page_rows: int = core.MAX_PAGE_ROWS) -> BatchAdded:
        """Add rows to an open job in pages: BatchJobHandle.add, awaited."""
        return await self._client._run(core.add(self._client._state, self.id, rows, page_rows=page_rows))

    async def close(self) -> BatchJob:
        """Stop an open job from taking rows: BatchJobHandle.close, awaited."""
        return self._keep(await self._client._run(core.close(self._client._state, self.id)))

    async def cancel(self, reason: str | None = None) -> BatchJob:
        """Cancel the job: BatchJobHandle.cancel, awaited."""
        return self._keep(await self._client._run(core.cancel(self._client._state, self.id, reason)))

    async def refresh(self) -> BatchJob:
        """Read the job again: BatchJobHandle.refresh, awaited."""
        return self._keep(await self._client._run(core.get(self._client._state, self.id)))

    async def wait(self, *, first_delay: float = 1.0, max_delay: float = 30.0) -> BatchJob:
        """Wait for the job to end: BatchJobHandle.wait with asyncio.sleep, so cancelling the task stops it."""
        delay: float | None = None
        while True:
            delay = core.next_delay(delay, first_delay, max_delay)
            await async_sleep(delay)
            job = await self.refresh()
            if job.get("state") in core.ENDED:
                return job

    def results(self, *, state: str | None = None, limit: int = core.MAX_RESULTS) -> AsyncIterator[BatchRowResult]:
        """Every row result, by cursor: BatchJobHandle.results as an async generator (async for r in
        job.results()). A bad limit raises ValueError here, before anything is sent."""
        core.check_limit(limit)
        return self._results(state, limit)

    async def _results(self, state: str | None, limit: int) -> AsyncIterator[BatchRowResult]:
        after: str | None = None
        while True:
            gen = core.results_page(self._client._state, self.id, row_state=state, limit=limit, after=after)
            rows, after = await self._client._run(gen)
            for r in rows:
                yield r
            if not after:
                return

    def _keep(self, job: BatchJob) -> BatchJob:
        self.job = job
        return job
