# Redundancy & Information Architecture

Cross-cutting findings. Each claim points at a screenshot or a source location.

## Duplicate Paths

| # | Path A | Path B | Verdict |
|---|---|---|---|
| 1 | Row ⋮ menu → **Download** (`FileTable.vue:312`) | Select row → toolbar **Download** (`FileToolbar.vue:29`) | Keep both but make one canonical. The toolbar is the bulk path; Download in the per-row menu duplicates single-file download. Remove from the menu **or** keep the menu item and drop the toolbar for single selection. |
| 2 | Files hero → **Remote Upload** (`FilesView.vue:286`) | Sidebar Tools → **Remote Upload** (`nav.remote_upload`) | Same page, two entries. Deliberate shortcut, but the hero button borrows `nav.*` i18n, so both read identically — see Naming drift. |
| 3 | **Upload** buttons: hero, empty state, drag-drop | — | Three doors, one action. Acceptable (progressive), but the hero stacks Upload beside Remote Upload and New Folder at equal weight. |
| 4 | Share link created from row menu **or** from `/shared` page | — | `/shared` lists existing shares; creation happens on Files. Not a true duplicate, but a user looking for "share" may land on `/shared` and find no "new share" action. |

## Duplicate Information

| # | Fact | Appears on | Recommendation |
|---|---|---|---|
| 1 | **Storage used** | Files hero subtitle (`FilesView.vue:263`), Files hero badge (`:276`), right-rail Storage card (`StoragePanel.vue`), sidebar meter | Four surfaces for one number. Keep the hero badge + sidebar meter; make the rail card contribute something new (per-type breakdown) or drop it. |
| 2 | **Items count** | Hero subtitle, hero badge, list footer (`0 items`) | Three times on one screen. Keep the footer count; drop it from the subtitle. |
| 3 | **Selection count** | Selection chip (`files.n_selected`) **and** appended to every action label (`Restore (2)`, `Delete permanently (2)`) | Say it once — in the chip. |
| 4 | **Upload task** | Upload queue panel (Files) and Remote task-result panel (`RemoteView.vue`) | Same singleton queue, different detail. Remote's panel could reuse the queue component instead of rendering a parallel one. |

## Overlapping Features

| # | Overlap | Recommendation |
|---|---|---|
| 1 | **Remote tabs**: `url` vs `ytdlp` — both accept an `https://` media URL | Merge into one auto-detecting input with a detected-type chip. This is the largest simplification available (see STORY-007). |
| 2 | **Media Player** (`/media`) vs **file preview** (`FilePreviewModal` + viewers) | Different purposes (browse-all vs open-one). Keep both; make sure the player is reachable from a file row ("Open in player"). |
| 3 | **9 Settings tabs** | Not redundant, but flat: Account / Telegram / WebDAV / S3 / Upload API / Bot Pool / Backup / Passkeys (+ one more). Advanced integrations sit at the same level as Account. Consider grouping into *Account*, *Storage & Access*, *Advanced*. |

## Hierarchy & IA

- **Nav order** is Files → Shared → Trash → Media → Remote → Users → Settings. Reasonable, matches v1.
- **"Remote" is 3rd-level in importance but 1st-level in nav** — a per-upload utility sitting beside My Files. Defensible as a power feature; consider nesting under an "Add" entry.
- **Everything in Settings is one click deep** — no feature is buried, but trivial items (Passkeys, Upload API) compete with Account.

### Naming drift (one concept, several names)

| Concept | Names in use | Fix |
|---|---|---|
| Remote upload | `Remote Upload` (nav + hero button), `Remote` (page), `remote.url_upload` / `remote.ytdlp` / `remote.torrent` / `remote.gdrive` (tabs) | One name: **Remote upload**, used for nav, button and page title. |
| Share link | `share_link` renders as **"Create Share Link"** both for the action that opens the dialog *and* for the `<a>` that opens the page (`ShareDialog.vue:207`) | Add a distinct `share_open` = "Open share page". |
| Storage | `storage`, `storage_used`, `host_storage`, `storage_total` across panels | Pick one label ("Storage used"). |

### Data-integrity UX defect (not naming)

`StoragePanel.vue:28`
```ts
const ringPercent = computed(() => storagePercent.value ?? (usedBytes.value ? 74 : 3))
```
When no quota is configured (`STORAGE_TOTAL_BYTES` falsy) the ring **invents 74%** whenever any data exists, and 3% otherwise. The ring therefore shows a fabricated utilisation. Either show real "used / total" or drop the percentage arc entirely.
