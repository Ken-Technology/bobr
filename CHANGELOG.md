# Changelog

Changes not in a release yet. Each release's notes on GitHub list the pull requests it holds.

## Unreleased

### Added

- **Stream deadlines per route entry.** Two optional route vendor fields bound streamed calls, and only those: calls that are not streamed ignore them.
  - `first_token_ms`: when a streamed attempt sends no content (text or a tool call delta) within it, bobr cancels the vendor's request and the attempt fails with kind `timeout`, before anything went to the caller. The entry's `on` rule for `timeout` decides what comes next, as for any timeout: by default the next vendor or tier runs, and the caller gets its stream. A `retry` rule retries the entry first, and the time each try took counts toward `retry_ms`. It must be below the entry's `timeout_ms` when both are set.
  - `idle_ms`: once a streamed attempt sent its first content, a gap between two chunks longer than this ends the stream with a `timeout` error event. No other vendor runs, since part of the answer already went out.
  - Both take 0 (none) to 3600000. A cut attempt is a row with error kind `timeout` and a message that names the field, in the call's attempts, its trace and `bobr_attempts_total`; its usage is only what the vendor reported. Both round-trip through export and apply, and the app's route view shows them.

  ```yaml
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, timeout_ms: 60000, first_token_ms: 3000, idle_ms: 15000}
    - vendors:
        - {vendor: fake-b, vendor_model: small-1}
  ```

  See [Bound a slow stream](docs/concepts/models-vendors-and-routes.md#bound-a-slow-stream).
