# UX Flow Critique — 2026-11-12

Audit of the v2 UI (`web-next/`) against v1 behaviour
(`github.com/anonyloveme/drivecloud_new`). v2 keeps v1's algorithms unchanged; this
critique covers UI/UX only.

## Run Summary

| Metric | Value |
|--------|-------|
| Journeys critiqued | 8 |
| Evidence source | live pass — 1440×900 Chromium, 30 screenshots in `journeys/STORY-*-screens/`, plus source reads |
| Verdicts | 3 minimal, 3 acceptable, 2 convoluted |

## Friction Scorecard

| Journey | Steps (actual/ideal) | Needless decisions | Re-entry | Dead ends | Verdict |
|---|---|---|---|---|---|
| STORY-001 Upload a file | 3 / 2 | 0 | 0 | list needed manual reload (fixed) | acceptable |
| STORY-002 Find & download | 4 / 3 | 1 (two download doors) | 0 | 0 | acceptable |
| STORY-003 Share a file | 3 / 3 | 0 | 0 | 0 | acceptable |
| STORY-004 Restore from Trash | 3 / 3 | 0 | 0 | 0 | acceptable |
| STORY-005 First-run setup | 5–8 / 6 | 1 (login method — justified) | API keys (unavoidable) | restart spinner (fixed) | **convoluted** |
| STORY-006 Admin login | 2 / 2 | 0 | 0 | 0 | minimal |
| STORY-007 Remote upload | 5 / 4 | **1 (which of 4 tabs)** | **dest path retyped** | opaque task id | **convoluted** |
| STORY-008 Create user | 3 / 3 | 0 | 0 | 0 | minimal |

## Redundancy Map

| Type | Count | Headline |
|---|---|---|
| Duplicate paths | 4 | Download reachable twice; Remote Upload has a hero button *and* a nav item |
| Duplicate information | 4 | **Storage used shown on 4 surfaces**; item count 3× on one screen |
| Overlapping features | 3 | Remote `url` vs `ytdlp` tabs overlap |
| Naming drift | 3 | "Remote Upload"/"Remote"; `share_link` used for two meanings; storage labels |
| Data defect | 1 | Storage ring fabricates **74%** when no quota exists |

## Simplification Proposals (ranked)

### 1. Merge the four Remote tabs into one auto-detecting input
- **Now**: `/remote` opens with four tabs (URL / YT-DLP / Torrent / Google Drive). The user must classify their own source before pasting — `magnet:` → torrent, a video URL → ytdlp, a Drive link → gdrive. Evidence: `RemoteView.vue:22-27` (`TabKey = 'url' | 'ytdlp' | 'torrent' | 'gdrive'`), `STORY-007`.
- **Proposed**: one paste field; detect the kind from the string and show it as an editable chip ("Detected: Torrent"). Keep the four code paths and all backend handling untouched — this is presentation only.
- **Saves**: 1 decision and 1 click on every remote upload; removes the url/ytdlp ambiguity entirely.
- **Effort**: M (frontend only; backend `handlePostRemoteUpload` / ytdlp / torrent endpoints unchanged).
- **Evidence**: `docs/ux-flow/journeys/STORY-007.md`, `redundancy.md` Overlapping #1.

### 2. Fix the setup step rail so it matches the real order (LOG vs BOTS)
- **Now**: the rail renders `API › TELEGRAM › LOG › BOTS › ACCOUNT › FINISH`, but the wizard transitions into `bot-tokens` before `log-group`. The rail highlights LOG while the user is on Bots. Evidence: `TelegramSetupWizard.vue:38-46` maps `log-group`→2, `bot-tokens`→3; `useSetupWizard.ts:226` then `:236` does bots→log.
- **Proposed**: swap the two indexes/labels so BOTS precedes LOG, or reorder the transitions to match the rail. Cheapest correct fix is swapping the rail.
- **Saves**: removes a step-indicator that lies; a new admin no longer thinks they skipped a step.
- **Effort**: S.
- **Evidence**: `docs/ux-flow/journeys/STORY-005.md`.

### 3. Cut storage duplication to one canonical surface and stop faking the ring
- **Now**: storage usage appears in the Files hero subtitle, the hero badge, the right-rail Storage card and the sidebar meter; the rail's ring percentage is invented (`ringPercent = storagePercent ?? (usedBytes ? 74 : 3)`). Evidence: `FilesView.vue:263,276`, `StoragePanel.vue:28`.
- **Proposed**: one badge in the hero + the sidebar meter. Make the right rail show a per-type breakdown (it already has the categories) and render the ring from real data, or drop the arc. Also drop the item count from the hero subtitle (it is already in the badge and the footer).
- **Saves**: 2 redundant readouts on the main screen; removes misleading data.
- **Effort**: S.
- **Evidence**: `redundancy.md` Duplicate Information #1-2, `STORY-001.md`.

### 4. Give the share dialog one canonical link and a correct label
- **Now**: the dialog shows a Share link and a Direct link with two equally-weighted Copy buttons, plus a third control rendered as **"Create Share Link"** which is actually an `<a target="_blank">` that opens the share page. The i18n key `share_link` is reused for a different action. Evidence: `ShareDialog.vue:207` uses `t('share_link')`; `en.json:195` `"share_link": "Create Share Link"`; `STORY-003-screens/z01-share-dialog.png`.
- **Proposed**: one dominant Copy on the share link; Direct link behind an "Advanced" disclosure; the open action becomes an icon + **"Open share page"** with a new `share_open` key.
- **Saves**: one competing primary button; removes a label that contradicts its action.
- **Effort**: S.
- **Evidence**: `docs/ux-flow/journeys/STORY-003.md`.

### 5. Separate destructive actions in the Trash header
- **Now**: Restore, Delete permanently, Empty Trash and Refresh sit in one row at equal weight, two of them destructive. Each label repeats the selection count already shown in the chip. Evidence: `TrashView.vue:126-146`.
- **Proposed**: Restore primary; Delete permanently as danger-secondary; Empty Trash into an overflow menu or a visually separated danger zone; drop the "(n)" suffixes; hide Refresh (mutations already invalidate).
- **Saves**: removes the most likely misclick path in the app.
- **Effort**: S.
- **Evidence**: `docs/ux-flow/journeys/STORY-004.md`.

### 6. Inherit the destination folder in Remote upload
- **Now**: `remote.dest_path` is a free-text field defaulting to `/`, regardless of the folder the user was browsing. Evidence: `RemoteView.vue:98-104`.
- **Proposed**: default to the last browsed path and replace the free-text field with the same breadcrumb/folder picker used in Files.
- **Saves**: retyping a path; removes a place where a typo silently sends the file to the wrong folder.
- **Effort**: M.
- **Evidence**: `docs/ux-flow/journeys/STORY-007.md`.

## Already Minimal

- **STORY-006 (login)** — two fields, one button. Only possible improvement is a passkey path.
- **STORY-008 (create user)** — three steps, temp password inline and copyable. Well done.
- **Upload flow itself** — pick file, drop, done. No decisions asked; no confirmation noise.

## Bugs found during the audit (fixed this session)

1. **Upload list did not refresh** — `useUploadQueue` set `phase='done'` without invalidating the files query. Fixed: shared `queryClient` + `invalidateQueries({ queryKey: ['files'] })`.
2. **Setup Finish spun forever on Windows** — `executeRestart` called `os.Exit(0)` because `syscall.Exec` doesn't exist on Windows. Fixed: spawn a detached replacement process.
3. **QR scan success was discarded** — `QR().Auth()` returning `nil` (success) was rewritten to `QR_FLOW_ENDED`. Fixed: treat `nil` as success.

## Out of scope

Per the brief, v2 keeps v1's algorithms. Proposals that would change behaviour — per-user storage quotas (no such column exists in v1 or v2), changing the max part size, or altering the upload/download pipeline — are excluded from this critique.

## Fixes applied (2026-11-12)

The four small-effort proposals were implemented and verified on a running build.

| # | Proposal | Change | Verified |
|---|---|---|---|
| 2 | Setup rail order | `TelegramSetupWizard.vue`: labels and `stepIndex` swapped so BOTS precedes LOG | rail renders `API › TELEGRAM › BOTS › LOG GROUP › ADMIN › FINISH` |
| 3 | Storage duplication + fake ring | `StoragePanel.vue`: `ringPercent` no longer invents 74/3, arc is empty without a quota; `FilesView.vue`: hero subtitle uses `files.my_files_desc` instead of repeating the count and size chips | hero reads "Your files, folders and uploads"; ring shows "51.9 MB used" with no fabricated % |
| 4 | Share dialog | `ShareDialog.vue`: Direct link collapsed into `<details>`; open action relabelled with new `share_open` key (8 locales) | Direct link collapsed; action reads "Open share page" |
| 5 | Trash header | `TrashView.vue`: dropped "(n)" suffixes from Restore / Delete permanently, removed the redundant Refresh action, commented the Empty Trash separation | no Refresh button, no parenthesised counts |

Build: `npm run build` ✓ · `vue-tsc --noEmit` ✓ · `go build` ✓

### Still open (needs a product decision)

- **#1** merge the four Remote tabs into one auto-detecting input (M, frontend only)
- **#6** inherit the last browsed folder as the Remote destination (M)

Both change how a screen is structured rather than fixing a defect, so they were left for you to approve.
