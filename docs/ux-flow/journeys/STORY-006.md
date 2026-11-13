# STORY-006 — Log in as admin

**Ideal path:** 2 steps (username, password).
Evidence: `STORY-006-screens/01-login-empty.png`, `02-login-filled.png`, `03-after-login.png`.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | 2 actual. Matches ideal. | measured |
| Decisions | None. | measured |
| Re-entry | Username not remembered between sessions (no prefill of last username). Minor. | suspected |
| Confirmations | None. | measured |
| Dead ends | Success lands on Files. Correct. | measured |
| Hesitations | Passkeys are supported by the backend (`PasskeysSection.vue`, `passkey.go`) — a "Sign in with passkey" affordance on the login screen would remove both steps for returning users. | suspected — not confirmed on the captured login screen |

## Take-away Pass

- Two fields + one submit. Minimal.
- Any "forgot password" affordance would be a dead end (admin reset is a CLI flag `-resetpass`, not a link) — verify it is absent rather than broken.

**One primary action?** Yes — the submit button.

## The Simpler Version
1. Username + password, or
2. Passkey / biometric.

No step reduction possible beyond adding the passkey path. This journey is clean.

## Clarity Issues
- None observed.

Verdict: **minimal**.
