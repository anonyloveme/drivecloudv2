# STORY-003 — Share a file and collect the link

**Ideal path:** 3 steps (select file → share → copy link).
Evidence: `STORY-003-screens/z01-share-dialog.png`, `01-shared-list.png`, `02-share-invalid.png`; `ShareDialog.vue`.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | 3 actual: ⋮ → "Create Share Link" → dialog opens with link already populated → Copy. Matches ideal. | measured |
| Decisions | None forced; password protection exists but is collapsed (`v-if="!shareLink && !file?.share_token"` block holds the toggle). | measured |
| Re-entry | None — link is server-generated and prefilled. | measured |
| Confirmations | None (correct). | measured |
| Dead ends | Dialog closes to the list. Acceptable. | measured |
| Hesitations | **"Create Share Link" appears twice**: once as the menu item that opens the dialog, and again as a link *inside* the already-populated dialog. | measured |

## Take-away Pass

Dialog contents: file name, **Share link** + Copy, **Direct link** + Copy, one link-style action, Close.

- Two links (share + direct) are both shown at full weight. For most users the page link is the one to send; the direct link is a power feature.
- The trailing link-style action uses the i18n key `share_link` → renders **"Create Share Link"** but is actually an `<a target="_blank">` that opens the share page. **Wrong label for the action** — a real defect, not taste.

**One primary action?** No. There are two equally-weighted Copy buttons (share + direct) and a third link-styled control below them. Nothing tells the user "copy this one".

## The Simpler Version
1. Select file → Share.
2. Dialog shows **one** link with a dominant **Copy** button.
3. "Direct link" moves behind an "Advanced" disclosure; the open-in-new-tab affordance becomes an icon next to the link, labelled *Open* (not "Create Share Link").

## Clarity Issues
- `share_link` key reused for two different meanings (create vs open). Needs a distinct `share_open` label.
- "Direct link" is jargon without explanation for a non-technical user.

Verdict: **acceptable** with two concrete defects to fix (duplicate label, competing Copy buttons).
