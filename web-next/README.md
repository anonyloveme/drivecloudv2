# Drive OS — Web Next (SPA Frontend)

Frontend SPA mới cho Drive, thay thế legacy Alpine.js frontend.

## Tech Stack

- **Vue 3** (Composition API, `<script setup>`)
- **Vite 6** — dev server + build tool
- **TypeScript** — strict mode
- **Tailwind CSS v4** — utility-first CSS
- **Vue Router 4** — client-side routing (history mode)
- **Pinia** — state management
- **TanStack Query (Vue Query)** — server state + caching
- **vue-i18n** — internationalization (8 languages: vi, en, ja, ru, zh, ar, hi, km)
- **@lucide/vue** — SVG icon set
- **Nunito** — primary font
- **DOMPurify** — HTML sanitization (EPUB reader)
- **pdfjs-dist** — PDF rendering (lazy-loaded)
- **@vue-office/docx, excel, pptx** — Office file rendering (lazy-loaded)

## Scripts

```bash
npm run dev        # Start Vite dev server (port 3000, proxy → localhost:8091)
npm run build      # Type-check + build production SPA
npm run preview    # Preview production build locally
npm run lint       # Run ESLint
npm run typecheck  # Run vue-tsc type check
npm run format     # Run Prettier
```

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `VITE_BACKEND_URL` | `http://localhost:8091` | Backend URL for dev proxy |
| `VITE_STORAGE_TOTAL_BYTES` | (empty) | Total storage quota in bytes. Empty = unlimited display |

## Development

```bash
cd web-next
npm install
npm run dev
```

Vite dev server sẽ chạy ở `http://localhost:3000` và proxy mọi request `/api`, `/login`, `/logout`, `/download`, `/static`, `/webdav`, `/s3`, `/s`, `/dl` tới backend Go ở `http://localhost:8091`.

Override backend URL qua env:
```bash
VITE_BACKEND_URL=http://localhost:9091 npm run dev
```

## Production Build

```bash
npm run build
```

Output sẽ nằm ở `web-next/dist/` (static SPA).

## Tích hợp với Go backend

Để Go backend serve SPA mới, bạn cần:

### Cách 1 — Embed vào Go binary (khuyến nghị)

```go
import "embed"

//go:embed web-next/dist/*
var webNextFS embed.FS

// Trong router setup:
router.NoRoute(func(c *gin.Context) {
    // Nếu path bắt đầu bằng /api, /login, /logout, /download, /s, /dl, /webdav, /s3
    // → để Gin xử lý bình thường (404)
    // Nếu không → serve index.html từ embed FS (SPA fallback)
    path := c.Request.URL.Path
    if strings.HasPrefix(path, "/api") || strings.HasPrefix(path, "/login") ||
       strings.HasPrefix(path, "/logout") || strings.HasPrefix(path, "/download") ||
       strings.HasPrefix(path, "/s") || strings.HasPrefix(path, "/dl") ||
       strings.HasPrefix(path, "/webdav") || strings.HasPrefix(path, "/s3") {
        c.AbortWithStatus(404)
        return
    }

    // Serve static files từ embed FS
    fsys, _ := fs.Sub(webNextFS, "web-next/dist")
    file, err := fsys.Open(strings.TrimPrefix(path, "/"))
    if err != nil {
        // SPA fallback: serve index.html cho mọi route không phải API
        indexHTML, _ := fs.ReadFile(fsys, "index.html")
        c.Data(http.StatusOK, "text/html; charset=utf-8", indexHTML)
        return
    }
    defer file.Close()
    stat, _ := file.Stat()
    if stat.IsDir() {
        indexHTML, _ := fs.ReadFile(fsys, "index.html")
        c.Data(http.StatusOK, "text/html; charset=utf-8", indexHTML)
        return
    }
    http.ServeContent(c.Writer, c.Request, stat.Name(), stat.ModTime(), file.(io.ReadSeeker))
})
```

### Cách 2 — Reverse proxy (nginx/Caddy)

```nginx
server {
    listen 80;
    server_name drive.example.com;

    # API → Go backend
    location /api/ { proxy_pass http://localhost:8091; }
    location /login { proxy_pass http://localhost:8091; }
    location /logout { proxy_pass http://localhost:8091; }
    location /download/ { proxy_pass http://localhost:8091; }
    location /s/ { proxy_pass http://localhost:8091; }
    location /dl/ { proxy_pass http://localhost:8091; }
    location /webdav/ { proxy_pass http://localhost:8091; }
    location /s3/ { proxy_pass http://localhost:8091; }
    location /api/ws { proxy_pass http://localhost:8091; proxy_http_version 1.1; proxy_set_header Upgrade $http_upgrade; proxy_set_header Connection "upgrade"; }

    # SPA
    root /path/to/web-next/dist;
    index index.html;
    location / { try_files $uri $uri/ /index.html; }
}
```

### Cách 3 — Dev mode

Chạy `npm run dev` ở port 3000, Go backend ở port 8091. Vite tự proxy API calls.

## Folder Structure

```
web-next/
├── index.html
├── package.json
├── vite.config.ts
├── tsconfig.json
├── eslint.config.js
├── .prettierrc
├── README.md
├── src/
│   ├── main.ts
│   ├── App.vue
│   ├── style.css
│   ├── env.d.ts
│   ├── app/
│   │   ├── router.ts
│   │   └── layouts/
│   │       ├── AppLayout.vue
│   │       └── AppSidebar.vue
│   ├── shared/
│   │   ├── config.ts
│   │   ├── api/
│   │   │   └── apiClient.ts
│   │   ├── composables/
│   │   │   ├── useRealtime.ts
│   │   │   └── useAdmin.ts
│   │   ├── components/
│   │   │   └── ConfirmActionDialog.vue
│   │   └── types/
│   │       ├── file.ts, task.ts, user.ts, settings.ts, index.ts
│   ├── features/
│   │   ├── auth/          (login, passkey)
│   │   ├── files/         (file browser: list/grid, breadcrumb, actions)
│   │   ├── upload/        (upload modal, queue, progress via WS)
│   │   ├── trash/         (trash management)
│   │   ├── share/         (share links management)
│   │   ├── settings/      (account, webdav, s3, upload-api, bot pool, backup, passkeys)
│   │   ├── users/         (admin user management)
│   │   ├── media/         (video/audio player, pdf/epub/cbz/office/text reader)
│   │   ├── remote/        (URL upload, yt-dlp, torrent, gdrive import)
│   │   └── public-share/  (public share page /s/:token)
│   └── locales/
│       ├── en.json, vi.json, ja.json, ru.json
│       ├── zh.json, ar.json, hi.json, km.json
└── dist/                  (build output)
```

## Architecture

- **Feature-based**: mỗi feature tự chứa (api/ + composables/ + components/ + views/)
- **API calls**: tất cả qua `shared/api/apiClient.ts` (CSRF + 401/403 handling)
- **Public share**: dùng plain fetch (không CSRF) vì là public endpoint
- **Server state**: TanStack Query với query keys là arrays
- **Realtime**: WebSocket qua `shared/composables/useRealtime.ts`
- **Lazy loading**: media viewers (PDF, EPUB, Office) load qua dynamic import()
- **i18n**: mọi string user-facing qua `t('key')`, 8 locales

## License

AGPL-3.0 (matching backend license)
