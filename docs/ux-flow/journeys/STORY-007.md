# STORY-007 — Remote upload (URL / YT-DLP / Torrent / GDrive)

**Ideal path:** 4 steps (open Remote → pick tab → paste source → set destination → start).
Evidence: `STORY-007-screens/01-remote-url.png`, `02-remote-tab-3.png`, `03-remote-tab-4.png`; `RemoteView.vue`, `YtdlpTab.vue`, `TorrentTab.vue`, `FormatFilter.vue`.

## Friction Scorecard

| Dimension | Finding | Status |
|---|---|---|
| Steps | 4–5: Remote → tab → paste → (dest path is a shared field at top) → Start. Close to ideal. | measured |
| Decisions | 4 tabs (URL / YT-DLP / Torrent / Google Drive). The user must first classify their source into the right tab, even though a URL alone usually identifies it. | measured |
| Re-entry | **Destination path (`remote.dest_path`) is a separate field at the top, defaulting to `/`.** It is not inherited from the folder the user was browsing, so anyone who wanted the file in the current folder must retype the path. | measured |
| Confirmations | None. | measured |
| Dead ends | Task result panel appears with an 8-character task id (`taskResult.taskId.slice(0, 8)) + "..."`) — an opaque identifier the user must map back to their file. | measured |
| Hesitations | Which tab for a plain `https://` link that is also a video? URL vs YT-DLP overlap. | measured |

## Take-away Pass

- **Four tabs for one intent ("get a file from somewhere else").** A pasted URL can be auto-detected: `magnet:` → torrent, `.torrent` → torrent, known video host → ytdlp, Drive URL → gdrive. The tab is a classification the app could do.
- 8-char task id shown to the user is noise; the useful information is the filename and progress.
- The result panel duplicates the global upload queue shown on Files (`useUploadQueue` is a singleton), so the same task is visible in two places with different levels of detail.

**One primary action?** Each tab has its own submit; within a tab, yes.

## The Simpler Version
1. Open Remote.
2. Paste **anything** into one field (URL, magnet, torrent URL, Drive link).
3. Destination defaults to the folder you came from.
4. Start.

Changes:
- Collapse the 4 tabs into one smart input with auto-detected type, showing the detected kind as a chip the user can change.
- Default `dest_path` to the last browsed folder instead of always `/`.
- Replace the task-id string with the filename + progress; keep the id only in a details tooltip.

## Clarity Issues
- "Remote Upload" (header button on Files, sidebar item, page title) is one concept with three labels.
- Task id `slice(0,8)` is presented as if meaningful to the user.

Verdict: **convoluted** (the tab taxonomy asks the user to do the app's classification work).
