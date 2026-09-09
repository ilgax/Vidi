# Vidi console experiment

Branch: `codex/ui-refresh-experiments`

A calm operations workspace built around a graphite sidebar, restrained green accents, neutral surfaces, compact typography, and consistent controls. Color carries status; primary actions use a strong monochrome treatment.

## What changed

- Grouped, role-aware navigation with icons, account controls, a mobile dialog, and a searchable page switcher (`Ctrl K` / `⌘ K`).
- An overview with linked summary metrics, network activity beside the attention queue, proportional breakdowns, and the existing DNS stream controls.
- A compact incident queue with optional advanced filters, preserving acknowledgement, recovery, settings, history, and detail workflows.
- Refreshed students, enrollment, access controls, and login. Shared surfaces and controls also apply throughout the other dashboard pages.
- Light and dark themes, English and Turkish copy, visible keyboard focus, a skip link, reduced motion support, and responsive chart geometry.
- Fixed the account language selector so a choice updates the interface immediately and persists across reloads.

## Review locally

From this worktree's `dashboard` directory:

```sh
npm ci
npm run preview:ui
```

Open `http://127.0.0.1:5178`. The standalone preview uses sample data and an in-memory API. It binds to loopback, disables environment-file loading and Vite environment exposure, and never proxies to a real backend. It is not included in the production application. Restarting resets sample changes.

The preview covers overview, students and groups, incident filtering/details/acknowledgement, enrollment, category controls, and account language/theme. Add `?role=dev` to inspect developer navigation, or `?role=teacher` to return. Developer service pages and physical device actions require the real development backend; unsupported sample actions fail visibly. The preview deliberately has no device WebSocket connection.

Use `npm run dev` with the existing development gateway configuration to exercise real services. Login retains the existing password and passkey flows.

## Validation

`npm run build` runs the unit suite, service-worker syntax check, Vue type checking, and production compilation. Browser checks use sample data and cover light/dark themes, desktop/mobile layout, navigation search, student filtering, alert filtering/details/acknowledgement, and localized controls. Production services and physical device recovery are outside this UI experiment's validation.
