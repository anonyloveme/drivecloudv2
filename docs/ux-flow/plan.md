# UX Story Catalog — Drive (v2)

Source of truth: v1 (`github.com/anonyloveme/drivecloud_new`) behaviour, ported to
`web-next/`. v2 keeps v1's algorithms unchanged; only UI/UX may differ.
Evidence: `web-next/src/app/router.ts`, `features/*/views/*`, v1 `web/templates/index.html`.

## Surface inventory (v2)

| Route | View | v1 equivalent |
|---|---|---|
| `/` | FilesView | index.html main file list |
| `/shared` | SharesView | share list panel |
| `/trash` | TrashView | trash section |
| `/media` | MediaView | media player section |
| `/remote` | RemoteView (url / ytdlp / torrent / gdrive) | ytdlp + torrent + remote sections |
| `/users` | UsersView | users_management section |
| `/settings` | SettingsView (9 tabs) | settings section |
| `/v2/login` | LoginView | login.html |
| `/v2/setup` | SetupView | setup.html |
| `/v2/setup/telegram` | TelegramSetupWizard (6 steps) | setup wizard |
| `/s/:token` | SharePageView (file / folder / password) | share.html, share_folder.html, share_login.html |

Media viewers: Video, Audio, Image, Pdf, Epub, Cbz, Office, Text (FilePreviewModal host).

## Selected journeys (8)

| ID | Journey | Why selected | Ideal path |
|---|---|---|---|
| STORY-001 | Upload a file and see it in the list | Most-used core job | 2 (pick file, see it) |
| STORY-002 | Find and download a file | Second core job | 3 (navigate, find, download) |
| STORY-003 | Share a file and collect the link | Money/growth path | 3 (select, share, copy) |
| STORY-004 | Recover a deleted file from Trash | Long, cross-screen | 3 (trash, select, restore) |
| STORY-005 | First-run setup end to end | Longest journey, every new user | 6 steps fixed by product |
| STORY-006 | Log in as admin | Entry point | 2 (user, pass) |
| STORY-007 | Remote upload (URL / YT-DLP / Torrent) | Feature hub, 4 tabs | 4 (tab, paste, dest, start) |
| STORY-008 | Admin creates a user and sets quota | Admin-only, settings depth | 4 (users, new, fields, save) |

## Redundancy Candidates (lead list for Step 3)

1. **Upload entry points** — FilesView banner "Upload", empty-state "Upload", sidebar/drag-drop. Multiple doors to one action?
