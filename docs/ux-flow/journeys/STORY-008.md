# STORY-008 — Admin creates a user account

**Ideal path:** 3 steps (Users → Create account → copy temp password).
Evidence: `STORY-008-screens/01-users-list.png`, `settings-*`; `UsersView.vue`; `child_accounts` schema.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | 3: Users → "Create account" → enter username → temp password shown with Copy. Matches ideal. | measured |
| Decisions | None beyond username. Per-user toggles (WebDAV / API / S3) exist in the schema but are **not** asked at creation — good progressive disclosure. | measured |
| Re-entry | None. | measured |
| Confirmations | None (correct). Password reset shows a new temp password in-place with Copy. | measured |
| Dead ends | Success is an inline panel with the temp password + Copy + warning (`toast_temp_password`). Good continuation. | measured |
| Hesitations | **No quota/size limit per user exists at all** (v1 had none either; `child_accounts` has no quota column). An admin who expects "give this user 10 GB" finds nothing. | measured |

## Take-away Pass

- Header: title + count, **Create account** (primary), **Refresh**. Refresh is redundant (list invalidates on mutation) but harmless.
- Table columns: username, date, file count, size. Enough for an admin glance.
- Temp-password panel is well handled (inline, copyable, amber warning) — a genuinely good detail.

**One primary action?** Yes — Create account.

## The Simpler Version
1. Users → Create account.
2. Type a username.
3. Copy the generated password.

Already minimal. Only genuine addition would be an optional per-user storage cap, and that is a **product decision plus backend schema change**, not a UX simplification — explicitly out of scope since v2 must keep v1's algorithms.

## Clarity Issues
- "Create account" vs "Users" — consistent. No drift found here.

Verdict: **minimal**.
