# Web app

The bobr web app: sign in, then see spend, the registry and the calls. It is React and TypeScript, built by Vite, and talks to the server only through the API in `api/openapi.yaml`. `make web` builds it into `static/app`, and the next `make build` embeds it in the binary, which serves it at `/`.

You need Node 24 (`.node-version`) and pnpm; `packageManager` in `package.json` pins its version.

| Command | What it does |
| -- | -- |
| `pnpm install` | Installs the pinned packages. |
| `pnpm demo` | Runs the app on invented fixtures, no server needed. `?fixture=signed-out`, `?fixture=key` and `?fixture=no-me` pick other sign-in states. |
| `BOBR_URL=http://127.0.0.1:<port> pnpm dev` | Runs the app against a real bobr. |
| `pnpm gen:api` | Regenerates `src/api/schema.ts` from `api/openapi.yaml`. Never edit that file by hand. |
| `pnpm typecheck` | Type-checks. |
| `pnpm vitest run <path>` | Runs the tests under a path. |
| `pnpm build` | Builds into `static/app`. `make web` runs it. |

## Layout

| Path | What it holds |
| -- | -- |
| `src/api/` | The API client and the generated types. |
| `src/session/` | Signing in, by single sign-on or by API key. |
| `src/shell/` | The frame: sidebar, routing, themes, the phone's bar. |
| `src/ui/` | The component kit and the filter bar. |
| `src/lib/` | `useApi` and `format.ts`, the only place screens format numbers and times. |
| `src/screens/<name>/` | One folder per screen: `index.tsx` exports `screens` and, for a sidebar line, `nav` (see `docs/web.md`); `fixtures.ts` may export `fixtures`. The shell finds them; add a screen without editing shared files. |
| `src/fixtures/` | The fixtures `pnpm demo` and the tests answer requests from. |
| `static/index.html` | The page a binary built without the app serves. |
| `embed.go` | Embeds `static` and serves it. |
