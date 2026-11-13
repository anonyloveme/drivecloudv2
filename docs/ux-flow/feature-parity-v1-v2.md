# Feature comparison — v1 vs v2

- **v1**: `github.com/anonyloveme/drivecloud_new` (commit `e3e54f4`), Alpine.js SPA in `web/`
- **v2**: local `drivecloudv2-freebuff-*`, Vue 3 + TS SPA in `web-next/`, same Go backend
- Date: 2026-11-12

Method: route diff (`api/router.go`), handler file diff, v1 `cloudApp` member inventory
(`web/static/js/script.js`, 10,773 lines), v2 `features/*` inventory, and source reads for
every claimed gap. Claims marked *verified* were checked in both codebases.

## 1. Backend API surface — no feature removed

| Metric | v1 | v2 |
|---|---|---|
| API routes declared | 130 | 141 |
| Handler files | 25 | 25 (**identical set**) |
| Routes present in v1 but missing in v2 | — | **0** |
| Real API endpoints added in v2 | — | **1** (`GET /api/settings/admin`) |

The 11 route additions are all SPA plumbing, not capabilities:

```
/v2  /v2/login  /v2/setup  /v2/setup/telegram  /telegram-setup(redirect)
/assets/*filepath  /static/*filepath  /favicon.svg
/s/:token/meta  /s/:token/download
```

`GET /api/settings/admin` (`router.go:247`) is a read-only settings aggregator introduced for
the new Settings tab layout. No behaviour change to uploading, downloading, sharing, torrent,
yt-dlp, WebDAV, S3, backup or trash.

**Verdict: v2 loses nothing on the backend.**

## 2. Feature-by-feature matrix

Legend: ✅ present · ⚠️ present but reduced · ❌ missing

| Feature | v1 | v2 | Evidence |
|---|---|---|---|
| Chunked upload + queue | ✅ | ✅ | `useUploadQueue.ts`, `POST /api/upload` |
| Drag & drop upload | ✅ | ✅ | `FilesView.vue` drop handler |
| Multi-bot pool + upload folder | ✅ | ✅ | `BotPoolSection.vue:21,30` |
| Files list / grid toggle | ✅ | ✅ | `FileTable.vue`, `FileGrid.vue` |
| Sort by name/size/type/date | ✅ | ✅ | `FileTable.vue:181-205` |
| Batch download | ✅ | ✅ | `FilesView.vue:182` → `POST /download/bulk` |
| Search | ✅ | ✅ | `FileToolbar.vue:52` |
| Folders (create/rename/paste) | ✅ | ✅ | `CreateFolderDialog.vue`, `RenameDialog.vue` |
| Trash + restore + empty | ✅ | ✅ | `TrashView.vue` |
| Share file / folder, password, expiry | ✅ | ✅ | `ShareDialog.vue`, `SharePageView.vue` |
| Share page ZIP download | ✅ | ✅ | `sharePublicApi.ts:101` |
| Remote URL upload | ✅ | ✅ | `RemoteView.vue` tab `url` |
| YT-DLP (formats, cookie) | ✅ | ✅ | `YtdlpTab.vue`, `FormatFilter.vue` |
| Torrent | ✅ | ✅ | `TorrentTab.vue` |
| Google Drive import | ✅ | ✅ | `RemoteView.vue` tab `gdrive` |
| PDF / EPUB / CBZ / Office / Text viewers | ✅ | ✅ | `media/viewers/*` (all 5 present) |
| Video player | ✅ ArtPlayer | ✅ ArtPlayer | see §3.1 — **fixed** |
| Subtitle files auto-matched to video | ✅ | ✅ | see §3.1 — **fixed** |
| Audio player | ✅ | ✅ | `AudioPlayer.vue` |
| Public share login (password page) | ✅ | ✅ | `SharePageView.vue` `state='password'` |
| Users CRUD + reset password | ✅ | ✅ | `UsersView.vue` |
| Child API key + child S3 | ✅ | ✅ | `SettingsView.vue` tabs |
| WebDAV settings | ✅ | ✅ | `WebDAVSection.vue` |
| S3 settings | ✅ | ✅ | `S3Section.vue` |
| Upload API + key | ✅ | ✅ | `UploadAPISection.vue` |
| Backup / restore | ✅ | ✅ | `BackupSection.vue` |
| Passkeys (register + login) | ✅ | ✅ | `PasskeysSection.vue`, `LoginView.vue:19-27` |
| Change password / force change | ✅ | ✅ | `LoginView.vue:111` |
| Themes (light/dark/system) | ✅ | ✅ | `main.ts initTheme`, `AppTopbar.vue` |
| 8 locales | ✅ | ✅ | `web-next/src/locales/` (8 files) |
| Setup wizard 6 steps | ✅ | ✅ | `TelegramSetupWizard.vue` |
| System restart | ✅ | ✅ (+fixed) | `main.go executeRestart` |
| **Update check / changelog** | ⚠️ dead code | ⚠️ dead key removed | see §3.2 |

## 3. Real gaps

### 3.1 Video player — RESOLVED

**Status: fixed.** v2 now uses ArtPlayer (5.4.0) with the same option set as v1, plus
subtitle auto-matching restored.

v1 behaviour (`script.js:3363-3412`):

```
fullscreen fullscreenWeb pip setting playbackRate aspectRatio
lock fastForward airplay autoMini playsInline autoplay
subtitle + settings[buildArtplayerSubtitleSetting(...)]
```

`findSubtitlesForVideo()` (`script.js:96`) scans the folder for `.srt`/`.vtt`/`.ass` files whose
basename equals the video basename or starts with `<basename>.`, and attaches the first match.

v2 `VideoPlayer.vue` now reproduces both:

- ArtPlayer with `fullscreen`, `fullscreenWeb`, `pip`, `setting`, `playbackRate`,
  `aspectRatio`, `autoMini`, `lock`, `fastForward`, `airplay`, `playsInline`
- Subtitle menu with **auto-matched tracks**, “Off”, and “Load from local…”
- `artplayerI18n` Vietnamese strings carried over verbatim
- Theme colour `#6366f1` matching the v2 accent

**Gotcha found and fixed during implementation:** `FilePreviewModal`'s `fileList` is filtered
by `isPreviewable()`, so `.srt` files were excluded and matching always returned `[]`. A new
`subtitleList` prop now carries the full folder listing (from `visibleFiles`) purely for
subtitle matching, while prev/next navigation still uses the previewable-only `fileList`.

Verified in a real browser session (temp password, restored afterwards):

```
art=true  cues=1  overlay="Xin chao tu phu de"
menu=[playback-rate, aspect-ratio, setting-0(subtitle)]
track src = blob:... (ArtPlayer fetched /api/files/7/stream → 200 → srt→vtt)
```

### 3.2 Update check / changelog — removed

v1 declares `updateAvailable`, `changelog`, `latestReleaseUrl` (`script.js:553-555`) but
**never assigns them** — no assignment exists in the file and no backend endpoint supplies
the data. It was unreachable scaffolding, not a working feature.

v2 had inherited only the `changelog` i18n key with no component using it. That dead key has
now been **removed from all locales**.

If the feature is wanted later it needs to be built properly: a GitHub releases fetch plus a
card in Settings → Account.

## 4. Presentation differences (not losses)

| Area | v1 | v2 |
|---|---|---|
| Framework | Alpine.js, one 10.7k-line `script.js` | Vue 3 + TS + TanStack Query, 106 files |
| Routing | tab state in one HTML page | real routes `/`, `/shared`, `/trash`, `/media`, `/remote`, `/users`, `/settings` |
| Remote upload | 3 separate sections (ytdlp / torrent / remote) | one page, 4 tabs |
| Settings | one long scrolling section | 9 tabs |
| i18n keys | ~? (Alpine `t()`) | 428 |

## 5. Summary

- **Backend: parity.** 0 routes removed, 1 read-only route added, handler files identical.
- **Frontend: parity on every core job** — upload, download, foldering, sharing, trash, users,
  admin integrations, passkeys, themes, locales.
- **No regressions remain.** The video player gap was closed: ArtPlayer is back with the full
  settings suite and automatic subtitle matching (`.srt`/`.vtt`/`.ass`).
- **Dead code removed:** the inherited `changelog` i18n key is gone.

### Next steps
Nothing outstanding on parity. Possible follow-ups if desired:

- Implement a real update-check (GitHub releases + Settings card), since v1 never had one.
- Remaining UX proposals from `report.md`: #1 (merge Remote's 4 tabs) and #6 (Remote inherits
  last browsed folder).
