# Vidi console experiment

Branch: `codex/ui-refresh-experiments`

A calm operations workspace built around a graphite sidebar, restrained green accents, neutral surfaces, compact typography, and consistent controls. Color carries status; primary actions use a strong monochrome treatment.

## What changed

- Grouped, role-aware navigation with a persistent hide/show preference, mobile dialog, and searchable page switcher (`Ctrl K` / `⌘ K`). Search, theme, and a disconnected-only reconnect indicator live in the sidebar footer. The redundant top bar and workspace identity card are removed; Logout lives on Account.
- An overview with linked summary metrics, network activity beside the attention queue, and an interactive pie breakdown with hover/focus highlighting and reduced-motion support. Top domains use consistently padded cells and percentages of all queries in the selected range. Existing category filtering and DNS stream controls remain available.
- Denser incident rows with contextual VPN recovery, an overflow menu, and a shared detail drawer that also opens directly from Overview attention. The drawer puts remediation before evidence and collapses notification controls while preserving acknowledgement, recovery, settings, history, and mute semantics.
- A student identity header and query-backed Overview, Devices, Activity, Policies, and Alerts tabs using existing endpoints. Today metrics use the existing daily DNS window; device status stays based on reported evidence.
- Compact category policy rows with binary global switches and inherit/on/off student selects. Meaningful developer and inherited-state context remains visible without duplicating the selected state.
- Refreshed students, enrollment, access controls, account, and login. Destructive student, group, enrollment, device, schedule, domain, teacher, and passkey actions use shared overflow menus and retain confirmation flows.
- Tighter shared header spacing, consistent surfaces and controls, keyboard-accessible tabs and menus, and native modal dialogs with Escape handling and focus return. Device Detail uses the selected application theme for text contrast.
- Light and dark themes, English and Turkish copy, visible keyboard focus, a skip link, reduced motion support, and responsive chart geometry.
- Fixed the account language selector so a choice updates the interface immediately and persists across reloads.

## Review locally

From this worktree's `dashboard` directory:

```sh
npm ci
npm run preview:ui
```

Open `http://127.0.0.1:5178`. The standalone preview uses sample data and an in-memory API. It binds to loopback, disables environment-file loading and Vite environment exposure, and never proxies to a real backend. It is not included in the production application. Restarting resets sample changes.

The preview covers overview, students and groups, student tabs and schedules, incident filtering/details/acknowledgement, enrollment QR/link details, category controls, teacher actions, and account language/theme. VPN recovery and enrollment mutations only update sample memory. Add `?role=dev` to inspect developer navigation, or `?role=teacher` to return. Developer service pages and physical device actions require the real development backend; unsupported sample actions fail visibly. The preview deliberately has no device WebSocket connection.

Use `npm run dev` with the existing development gateway configuration to exercise real services. Login retains the existing password and passkey flows.

## Validation

`npm run build` runs the unit suite, service-worker syntax check, Vue type checking, and production compilation. Focused rendered-component tests cover menu keyboard behavior and focus return, modal dismissal, alert action isolation and drawer opening, endpoint scoping, student query tabs, confirmed deletion, and global/student policy payloads.

Browser review uses sample data in the in-app Chromium browser. Overview, Alerts and its drawer, Student Detail, Blocks, Enrollment and its QR/link detail, Students, Teachers, Account, and Device Detail were reviewed in light and dark themes. Responsive checks at 375, 768, 1280, and 1536 pixels cover the primary operational layouts, tabs, filters, drawer, menus, KPI strip, policy grid, and enrollment table. Wide data tables and tab bars intentionally scroll within their containers.

## Scope and follow-ups

This branch changes dashboard presentation and local preview/test tooling only. Backend code, API contracts, authorization, alert severity/mute rules, policy semantics, and enrollment security behavior are not intentionally changed. The shared visual tokens also apply to existing service pages; those operational workflows retain their structure. Production services, real device recovery, live WebSocket behavior, and other browser engines remain integration checks for a connected development environment.
