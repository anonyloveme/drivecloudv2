# STORY-002 — Find and download a file

**Ideal path:** 3 steps (open Files → locate file → download).
Evidence: `STORY-002-screens/01-files-list.png`, `x01-files.png`, `y01-row-menu.png`, `02-media-view.png`; `FileTable.vue`, `FileToolbar.vue`.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | 3–4 actual: open Files → scan/search → open row menu (⋮) → Download. Matches ideal, +1 for the hidden menu. | measured |
| Decisions | Two download paths: row menu "Download" vs selecting a row then toolbar "Download". User must choose. | measured |
| Re-entry | None. | measured |
| Confirmations | None (correct). | measured |
| Dead ends | None; download starts immediately. | measured |
| Hesitations | The row actions button is **opacity-0 until hover** on desktop; on touch/`max-lg` it is visible. A first-time mouse user may not discover it. | measured |

## Take-away Pass

- **Two download doors** (row ⋮ menu and selection toolbar). Both work, both are legitimate (single vs bulk), but the row menu also carries Download — so single-file download exists twice.
- **Sortable column headers** (filename/size/type/date) — useful for find, keep.
- **Grid view** — alternate layout with the same actions; adds a toggle and a second code path, no new capability.

**One primary action?** On a populated list: no single primary; the file row itself is the target. Acceptable for a browse screen.

## The Simpler Version
1. Open Files.
2. Type in search, or click a row.
3. Click **Download** in the toolbar (bulk-capable) — or keep the ⋮ menu as the "more" surface but remove Download from it, since the toolbar already covers it.

Concrete changes:
- Keep the ⋮ menu for Rename / Share / Delete; drop **Download** from it (redundant with toolbar) *or* keep Download in the menu and make the toolbar selection the only bulk path. Pick one canonical single-file path.
- Make the ⋮ affordance always visible at reduced opacity (not 0) so discovery doesn't depend on hover.

## Clarity Issues
- Toolbar download is icon + label hidden under `sm:` (`hidden sm:inline`), so on narrow widths the download button is an unlabeled icon.

Verdict: **acceptable**.
