# Web app

The bobr web app: sign in, then see what needs you, the agents, operations and models, the calls and their traces, the dashboards and alerts, the evals and the spend. It is React and TypeScript, built by Vite, and talks to the server only through the API in `api/openapi.yaml`. `make web` builds it into `static/app`, and the next `make build` embeds it in the binary, which serves it at `/`.

You need Node 24 (`.node-version`) and pnpm; `packageManager` in `package.json` pins its version.

| Command | What it does |
| -- | -- |
| `pnpm install` | Installs the pinned packages. |
| `pnpm demo` | Runs the app on invented fixtures, no server needed. In the page's query, before the `#`: `?theme=light` or `?theme=dark` picks the theme, `?fixture=signed-out`, `?fixture=key` and `?fixture=no-me` pick other sign-in states, and `?fixture=empty` shows a project with nothing in it. `#/kit` shows every shared part in each of its states. |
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
| `src/shell/` | The frame: the sidebar and its sections (`sections.ts`), Search, routing, old addresses that moved (`redirects.ts`), themes, the phone's bar. |
| `src/ui/` | The shared parts every screen is built from: `PageHeader`, `Toolbar`, `ListBody`, `DataTable`, `Peek`, `Sheet`, `ObjectEditor`, `StatusMark`, `EntityLink` and the rest. `<group>.kit.tsx` shows a group's parts on the kit page. |
| `src/styles/` | The tokens (`tokens.css`, the colors of both themes) and the shared parts' styles. A class is one name for the whole app: `classClash.test.ts` fails when a kit sheet and another sheet take the same one. |
| `src/kit/` | The kit page, `#/kit`, which only the demo has. |
| `src/lib/` | `useApi` and `format.ts`, the only place screens format numbers and times. |
| `src/screens/<name>/` | One folder per screen: `index.tsx` exports `screens`, the routes it draws; `fixtures.ts` may export `fixtures`. Three folders have no `index.tsx` and hold parts other screens draw: `analytics`, `capacity` and `settings`. The shell finds them; a screen becomes a tab with one line in `src/shell/sections.ts` (see `docs/web.md`). |
| `src/fixtures/` | The fixtures `pnpm demo` and the tests answer requests from, with each screen's own. |
| `src/test/` | The tests over the whole app: no editor opens on JSON (`everyEditor.test.tsx`, `noJsonForAPerson.test.ts`) and a linked name and an amount look one way everywhere (`oneLook.test.ts`). `render.tsx` draws a screen on the fixtures for a test. |
| `static/index.html` | The page a binary built without the app serves. |
| `embed.go` | Embeds `static` and serves it. |
