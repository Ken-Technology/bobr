# bobr

bobr is an open-source, self-hosted control plane for AI calls, written in Go. Every AI call from your apps goes through one gateway. A registry says which model each named operation runs, with variants for A/B tests, and each model carries a route: ordered tiers of vendors with weights, limits and fallback rules. A ledger records one row per vendor attempt, so you can see what every call cost and why it went where it did. Changes to the registry are audited and can be reverted.

**Status:** Not released yet.

## Build

You need `make`, `curl` (or `wget`) and a C compiler for the race detector. You do not need Go: the Makefile installs the pinned Go toolchain into your home folder.

```sh
make build        # builds bin/bobr
bin/bobr version  # prints "bobr dev"
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for tests, the layout and the rules.

## License

Apache-2.0. See [LICENSE](LICENSE).
