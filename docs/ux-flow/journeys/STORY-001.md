# STORY-001 — Upload a file and see it in the list

**Ideal path:** 2 steps (pick file → see it appear).
Evidence: `STORY-001-screens/01-files-list.png`, `x01-new-folder-dialog.png`, `x02-grid-view.png`, live server log for `POST /api/upload`.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | 2–3 actual: open Files → Upload (or drag-drop) → pick file → wait. Matches ideal. | measured |
| Decisions | None. No MIME/part/path decision asked — good. Destination is the current folder, implied. | measured |
| Re-entry | None. | measured |
| Confirmations | None for upload (correct: non-destructive). Folder-create dialog is the only confirm-style modal. | measured |
| Dead ends | Upload queue shows Done, but list needed a manual reload before the fix (see below). | measured |
| Hesitations | Three separate upload doors: hero "Upload", empty-state "Upload", drag-drop anywhere. | measured |

## Take-away Pass

Per screen (Files):
- **Sidebar storage meter** — removable for this journey (see STORY redundancy: shows a fabricated 74%).
- **Right rail Storage card** — duplicate of the hero's "N items · X B" for this journey; deferrable.
- **Grid/list toggle** — deferrable; default list is right for upload verification.
- **Search field** — not used while uploading.
- **"New Folder"** — secondary, not part of upload.

**One primary action?** Yes on the empty state (Upload). On the populated state the hero has *Remote Upload / New Folder / Upload* as three peer buttons — Upload is not visually dominant.

## The Simpler Version
1. Open Files.
2. Drop the file anywhere, or click Upload.
3. File row appears with progress → resolves to final name.

Already this short. Fixes needed only around the edges:
- Make **Upload** the single dominant action on the header (demote Remote Upload to a secondary/menu item, New Folder to the toolbar).
- After completion, the row must appear without a reload. **Bug found and fixed this session**: `useUploadQueue` never invalidated the file query on `done`; added `queryClient.invalidateQueries({ queryKey: ['files'] })`.

## Clarity Issues
- "Remote Upload" (header button) and "Remote Upload" (sidebar Tools item) are the same destination but one looks like a modal action and one like a page.

Verdict: **acceptable** (minimal flow, noisy header).
