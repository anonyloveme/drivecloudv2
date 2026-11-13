# STORY-004 — Recover a deleted file from Trash

**Ideal path:** 3 steps (open Trash → select file → Restore).
Evidence: `STORY-004-screens/01-trash.png`; `TrashView.vue`.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | 3 actual on desktop: Trash → select row → Restore. Matches ideal. | measured |
| Decisions | None. | measured |
| Re-entry | None. | measured |
| Confirmations | Restore has **no** confirmation (correct, it's undoable). Permanent delete and Empty Trash are destructive and should confirm. | suspected — code shows a `deleteTarget` dialog exists; not walked to completion |
| Dead ends | Empty Trash state not captured; code path exists (`t('trash_desc')` + refresh). | suspected |
| Hesitations | Header carries **four** actions: Restore, Delete permanently, Empty Trash, Refresh — all same weight, two of them destructive-red next to a safe one. | measured |

## Take-away Pass

- **Restore / Delete permanently / Empty Trash / Refresh** all sit in a row. Refresh is utility, Empty Trash is a global destructive action; stacking them beside per-row Restore invites misclicks.
- Selection count is appended to each label (`Restore (2)`), which duplicates the selection indicator.
- Refresh button is arguably removable — the view invalidates on mutation; a manual refresh is a fallback only.

**One primary action?** No. Restore should dominate when rows are selected; Empty Trash should be visually separated (menu or danger zone).

## The Simpler Version
1. Open Trash.
2. Select the file.
3. Click **Restore**.

Changes:
- Order and weight: **Restore** primary, **Delete permanently** danger-secondary, **Empty Trash** moved to an overflow menu or a separated danger zone on the right.
- Drop the trailing "(n)" from all three labels; the selection chip already says "n selected".
- Hide **Refresh** when auto-invalidation is in place.

## Clarity Issues
- "Empty Trash" vs "Delete permanently" are two different destructive scopes placed adjacently with no visual separation — the easiest way to destroy everything by accident.

Verdict: **acceptable** (flow is minimal; the header action row is risky).
