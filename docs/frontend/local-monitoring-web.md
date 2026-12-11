# Local Monitoring Web

The React/TypeScript client in `apps/web` owns presentation and browser interaction. Go owns registration rules, durable state and availability policy; Rust owns bounded execution. Web consumes the thirteen monitoring operations in `contracts/openapi/public.yaml` through its same-origin `/api` gateway, plus the session operations (`/auth/login|logout|me`); admin user experiences are a follow-up.

`app -> pages -> features -> entities -> shared` is enforced by `scripts/ci/check-web-architecture.mjs`. Features/entities expose entrypoints, generated wire types stay in the monitor adapter, and browser imports cannot reach Node or `server`. The separate Node runtime uses only standard-library modules and serves Vite manifest assets with CSP and no inline scripts.

## Users administration (admins only)

The `/users` page lists operator users with roles and enabled state, creates users (username/password/role), changes roles via per-row selects, enables/disables accounts, and deletes users behind an explicit two-step confirmation. The navigation entry renders only for admin identities and direct navigation as a non-admin shows an admin-required panel without any user read being issued; the API enforces the same boundary (403) and the last-admin/self-delete protections, whose conflict messages (duplicate username, last admin) surface inline in the page.

## Session guard and login

On load and on every navigation the app resolves `GET /auth/me`: anonymous visitors are redirected to `/login`, authenticated operators bounce away from it, and an expired session returns to login on the next navigation. The login form posts to `POST /auth/login` and surfaces only generic credential errors (401) or throttle guidance (429). The sidebar shows the signed-in username and role with a Log out action. Viewer sessions are read-only in the UI (create/edit/scheduling/delete affordances hidden); the API enforces the same boundary server-side with 403s.

## Console panel shell

The app frame is a single-operator console: a left sidebar (brand, Console navigation — Monitors list, an anchor to the create form, the cross-monitor Incidents page, the System status page, and, for admin identities only, the Users page — plus the session block and the Local workspace label) beside the main content, collapsing to a top bar on narrow viewports. Routes are `/` and `/monitors` (the same monitors list page), `/incidents` (currently open incidents across all monitors), `/system` (deployment status snapshot), `/users` (admin-only user administration), and `/monitors/{id}` (detail). There are no placeholder sections: navigation only links to surfaces backed by real API operations. The detail page organizes its sections behind tabs — Overview (summary, availability/latest snapshots, target edit, scheduling), History, Incidents, and Settings (deletion) — with the standard tablist keyboard pattern (arrows/Home/End, automatic activation) and lazy mounting of the History, Incidents, and Settings panels on first activation.

The registration page preserves target text, prevents duplicate pending submissions and navigates only after a valid `201`. Rejected input can be corrected. An uncertain creation explicitly warns that the Monitor may have been created and that retry can duplicate it; it never retries automatically. Reopening uses a Monitor ID or saved `/monitors/{id}` URL, with native back/forward/reload support. No browser inventory is persisted.

The detail page verifies Monitor first, then reads availability and raw execution independently. It preserves `204` versus `unknown/no_result`, separate CheckIDs, absent versus zero duration, textual reasons and UTC timestamps. `Snapshot; refresh to reassess` explains that no browser clock/polling changes the verdict. Refresh clears old cards; current Monitor errors hide them. Cancellation/generation checks prevent older responses from replacing current state.

Web proxies POST collection, GET inventory/Monitor/latest-result/availability/history/open-incidents/system-status, PATCH monitor-target edits, and the identity routes (POST `/api/auth/login|logout`, GET `/api/auth/me`, `/api/admin/users*`) to fixed `http://api:8080`. Only the `uptime_lab_session` cookie is forwarded upstream and only its `Set-Cookie` comes back downstream; the gateway injects no credential for browser traffic — the browser session (or the machine bearer for non-browser clients) authenticates every request. Only collection GET accepts canonical limit/cursor once each and at most128 raw query bytes; POST/PATCH/resource queries remain rejected. Exact Host/Origin and GET-body checks,16KiB headers,64KiB requests,256KiB responses and5/10/10s gateway deadlines remain in force; browser waiting stays12s. Internal routes, redirects, environment proxies and forwarded credentials are blocked. Responses use no-store. Logs exclude targets, cursors and raw queries.

The gateway also maps only GET/PUT scheduling and PATCH on the bare Monitor resource. Every mutation requires the exact local Origin; PUT keeps its own 1024-byte cap with UTF-8-only JSON and no content encoding, and PATCH buffers bodies at the 16384-byte edit budget with creation-mirrored JSON media handling before forwarding. Unfinished PUT closes with 408 before upstream work. Creation retains its 64KiB budget.

## Detail scheduling control

After a Monitor is known, one independent scheduling read enables explicit Pause or Resume. Loading, read-error, writing and uncertain states disable mutation. Evidence refresh does not restart scheduling or abort its current write. Session/abort fences prevent obsolete responses after navigation; no polling or optimistic state is used. Inventory makes no scheduling calls.

Only a valid 200 matching the requested state confirms a write. Known 400/404/413/415 requires a fresh read; transport/timeout/5xx/malformed or mismatched responses remain uncertain. PUT is never retried automatically. "Refresh scheduling state" obtains a current snapshot; it does not prove that a lost write was cancelled or cannot commit later. Concurrent clients are last-committed-write wins. The control explains: "Pausing stops new claims. Already claimed checks may still complete."

The container runs as `10001:10001` with read-only storage and compiled assets/server only. Canonical Compose publishes no port. The explicit local override publishes Web on loopback only; it is not a remote-release contract. See [local development](../devops/local-development.md) and [verification](../testing/local-monitoring-web.md).

## Detail target edit control

The detail page composes a `features/edit-monitor-target` control only while the Monitor is known, before the scheduling control. "Edit target" opens a form prefilled with the current target; saving sends one `PATCH` through the mutation boundary, never retries automatically, and keeps at most one edit in flight. A rejected edit returns to the form with the rejection message and the entered value preserved; a saved edit updates the displayed target through the parent refresh path ("Target updated."). Transport or 5xx failures show an uncertain outcome resolved only by the explicit "Refresh monitor state" read: the monitor's persisted target decides between "Target updated." and the closed form. The closed-form section states that editing replaces the probe target on the same Monitor identity while registration time and recorded evidence stay untouched.

## Detail deletion control

The detail page composes a `features/delete-monitor` control only while the Monitor is known. Deleting requires an explicit confirmation step ("Delete monitor" reveals "Delete permanently" / "Cancel"), runs one mutation at a time, never retries automatically, and treats a valid `204` and a known `404` alike as deleted. Transport or 5xx failures show an uncertain outcome with an explicit "Refresh monitor state" resolution: a follow-up read returning 404 resolves the uncertainty as deleted, a 200 as not deleted. A confirmed deletion navigates back to the monitors list (`/monitors`), where the inventory no longer lists the Monitor.

## Detail history section

The detail page composes a `features/monitor-history` section only while the Monitor is known. It reads one bounded terminal-only history page on Monitor success, with explicit Refresh and Next-page traversal mirroring the inventory start-page behaviour: one in-flight read, stale responses fenced after navigation or refresh, no polling, and no coupling to the scheduling or deletion controls. Rows render the existing result vocabulary with UTC completion instants; an empty history renders as a successful empty page, distinct from a read error.

## Inventory on the monitors list page

A newly mounted monitors list page loads one20-row inventory page. Next replaces it; Refresh returns to the first page; Retry uses the attempted cursor. Pending reads clear old rows and abort/generation guards suppress stale completions. Exact targets wrap as escaped text without outbound links. The decoder checks the existing string field and preserves Go-accepted text without imposing WHATWG URL policy. ID, UTC creation time and native local detail links remain usable by keyboard and modified clicks. List rows make no health/detail requests.

First-page and cursor-page empty messages differ; a failed read remains an error. Only the closed approved oversized500 receives fixed client copy; arbitrary server details are hidden. That first-item error blocks older traversal without truncation or skipping. Creation and UUID reopen remain usable. No cursor history/localStorage, backward stack, polling, automatic POST retry or ownership boundary is introduced.
