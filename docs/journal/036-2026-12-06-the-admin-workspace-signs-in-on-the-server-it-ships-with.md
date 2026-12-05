# 036. The admin workspace signs in on the server it ships with (2026-12-06)

## Context

The React shell expected a session at `/api/admin/me`. The server on main mounted the admin API behind the bearer gate and had no session route. Opening the workspace stopped at a failed session check before an operator could reach a screen.

## Decision

Retain the session flow for deployments that expose it. If the session endpoint returns 404 or 405, accept an admin token in a password field. Check the bundle listing before opening the console. The existing status endpoint distinguishes an installation-wide token from a bundle-restricted token.

## Consequence

The binary can serve its workspace using its own authentication gate. The token lives in the loaded page and a reload requires entering it again. Bundle-restricted access opens the catalogue and search. Installation-wide data is fetched only for users who can open those screens.

## Evidence

The routes are registered in `internal/api/admin.go`. The sign-in decision is in `internal/adminui/ui/src/app.jsx`; request credentials are applied in `api.js`. Run `node --test internal/adminui/auth.test.mjs` to check token validation, sign-out and late unauthorized responses. The [workspace design notes](../../internal/adminui/DESIGN.md) record the browser checks.
