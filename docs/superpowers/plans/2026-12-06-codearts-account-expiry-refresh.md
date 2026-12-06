# CodeArts Account Expiry Auto Refresh Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Show the current CodeArts credential expiry in the admin account list and refresh that list every 30 seconds while the account page is open.

**Architecture:** Add an optional provider capability that returns the current expiry for a provider account ID. CodeArts resolves the ID against its in-memory session and reads expiry under the same per-session lock used by refresh. The admin list overlays the live expiry when available and falls back to stored account metadata. The Vue page starts a 30-second account-list timer while the account route is active and clears it when leaving or unmounting.

**Tech Stack:** Go, `net/http`, provider interfaces, Vue 3 Composition API, TypeScript.

**Spec:** `docs/superpowers/specs/2026-12-06-codearts-account-expiry-refresh-design.md`

## Global Constraints

- Return only non-sensitive expiry metadata from the provider capability.
- Reuse the per-session lock used by credential refresh for concurrent expiry reads.
- Use stored account metadata as a fallback when the provider cannot provide a live expiry.
- Poll every 30 seconds only while the account page is active.
- Do not change STS expiry policy, credential persistence, or OAuth lifecycle.

## Review Focus

- Missing provider registration or unmatched account IDs must preserve stored account metadata. Test this fallback in the account handler test.
- CodeArts account IDs must match the IDs already returned by `CredentialIDs`. Test lookup by the generated ID in the CodeArts provider test.
- OAuth-backed CodeArts account IDs must remain stable across STS key rotation. Test the original ID against the refreshed session using its `login-<initial-id>.json` path.
- Disabled accounts must remain disabled even when a live expiry is returned. Test the overlay behavior in the account handler test.
- Permanent credentials must remain marked permanent with no expiry countdown. Test that live lookup reports no temporary expiry for permanent credentials.
- Route changes and component unmount must clear the polling timer. Run the frontend type check and inspect the timer cleanup logic.

---

### Task 1: Expose current provider credential expiry

**Files:**
- Modify: `internal/provider/provider.go`
- Modify: `internal/provider/codearts/codearts.go`
- Test: `internal/provider/codearts/refresh_test.go`

**Interfaces:**
- Produce optional interface `CredentialExpiryProvider` with method `CredentialExpiry(id string) (time.Time, bool)`.
- CodeArts returns the live session expiry for a matching `CredentialIDs()` value. A permanent credential returns zero time and `true`. An unmatched ID returns zero time and `false`.

- [x] **Step 1: Write failing CodeArts lookup tests**

Add tests for a matching temporary session returning its current expiry, the expiry changing to the renewed value after `ensureFresh`, the OAuth account ID remaining stable when the AK rotates, a matching permanent session returning zero expiry, and an unknown ID returning `ok == false`.

- [x] **Step 2: Run the targeted tests and verify they fail**

Run: `docker run --rm -v "E:/develop/dsh_all2api_workspace/all2api:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts -run TestCredentialExpiry -count=1`

Expected: FAIL because the provider capability does not exist yet.

- [x] **Step 3: Implement the optional capability**

Add the interface to `internal/provider/provider.go`. Implement ID lookup on CodeArts. Preserve OAuth account IDs from the `login-<initial-id>.json` path across credential rotation, and retain the existing AK-derived ID for sessions without that filename pattern. Read `ExpiresAt` while holding the same lock returned by `lockFor(s)` in `refresh.go`.

- [x] **Step 4: Run the targeted tests and verify they pass**

Run: `docker run --rm -v "E:/develop/dsh_all2api_workspace/all2api:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts -run TestCredentialExpiry -count=1`

Expected: PASS.

### Task 2: Overlay live expiry in account list

**Files:**
- Modify: `internal/httpapi/admin/accounts.go`
- Test: `internal/httpapi/admin/admin_test.go`

**Interfaces:**
- Consume `provider.CredentialExpiryProvider` from Task 1 through `Handler.registry`.
- The account response shape remains unchanged. For an enabled matching account, use the live expiry before computing status and remaining seconds. Preserve `disabled` status for disabled accounts.

- [x] **Step 1: Write failing account handler tests**

Add a fake provider implementing `CredentialExpiryProvider` and assert that a newer live expiry overrides an older stored expiry. Also assert that an unavailable lookup uses stored expiry and a disabled account remains disabled.

- [x] **Step 2: Run the targeted tests and verify they fail**

Run: `docker run --rm -v "E:/develop/dsh_all2api_workspace/all2api:/src" -w /src golang:1.22-alpine go test ./internal/httpapi/admin -run TestListAccountsLiveExpiry -count=1`

Expected: FAIL because the account handler currently only reads persisted metadata.

- [x] **Step 3: Implement the live expiry overlay**

For each account, look up its provider in the registry. When it implements `CredentialExpiryProvider` and returns `ok == true`, replace the parsed expiry before calling `accountStatus`. Keep the current fallback and disabled-account status behavior.

- [x] **Step 4: Run the targeted tests and verify they pass**

Run: `docker run --rm -v "E:/develop/dsh_all2api_workspace/all2api:/src" -w /src golang:1.22-alpine go test ./internal/httpapi/admin -run TestListAccountsLiveExpiry -count=1`

Expected: PASS.

### Task 3: Refresh account list while its page is open

**Files:**
- Modify: `frontend/src/App.vue`

**Interfaces:**
- Reuse `loadAccounts()` and the existing `page` route ref.
- Refresh interval: 30,000 milliseconds.

- [x] **Step 1: Add route-scoped refresh timer**

Use a Vue watcher on `page` to start one interval when the route becomes `accounts`, clear it when leaving that route, and clear any remaining interval on component unmount. The interval calls `loadAccounts()` every 30,000 milliseconds.

- [x] **Step 2: Run the frontend check**

Run: `pnpm --dir frontend check`

Expected: PASS with no TypeScript or Vue errors.

### Task 4: Full verification and deployment

**Files:**
- No additional files.

- [x] **Step 1: Run the required Go checks**

Run: `docker run --rm -v "E:/develop/dsh_all2api_workspace/all2api:/src" -w /src golang:1.22-alpine go test ./...`

Expected: PASS.

Run: `docker run --rm -v "E:/develop/dsh_all2api_workspace/all2api:/src" -w /src golang:1.22-alpine go vet ./...`

Expected: PASS.

- [x] **Step 2: Check patch formatting**

Run: `git diff --check`

Expected: PASS with no whitespace errors.

- [x] **Step 3: Build and restart the local container**

Run: `docker compose build` then `docker compose up -d`.

Expected: image builds, container becomes healthy, and `/healthz` returns HTTP 200.
