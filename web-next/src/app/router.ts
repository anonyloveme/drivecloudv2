import { createRouter, createWebHistory } from 'vue-router'
import { api } from '@/shared/api/apiClient'

const routes = [
  {path: "/r/:token", name:"file-request", component:()=>import("@/features/public-share/views/FileRequestView.vue"), meta:{public:true}},
  {
    path: '/s/:token',
    name: 'share-page',
    component: () => import('@/features/public-share/views/SharePageView.vue'),
    meta: { public: true },
  },
  {
    path: '/v2/login',
    name: 'login',
    component: () => import('@/features/auth/views/LoginView.vue'),
    meta: { public: true },
  },
  {
    path: '/v2/setup',
    name: 'setup',
    component: () => import('@/features/auth/views/SetupView.vue'),
    meta: { public: true },
  },
  {
    path: '/v2/setup/telegram',
    name: 'setup-telegram',
    component: () => import('@/features/setup/views/TelegramSetupWizard.vue'),
    meta: { public: true },
  },
  // Old wizard link used by previous builds / bookmarks.
  { path: '/telegram-setup', redirect: '/v2/setup/telegram' },
  { path: '/v2', redirect: '/' },
  {
    path: '/',
    component: () => import('@/app/layouts/AppLayout.vue'),
    meta: { requiresAuth: true },
    children: [
      {
        path: '',
        name: 'files',
        component: () => import('@/features/files/views/FilesView.vue'),
      },
      {
        path: 'files',
        redirect: '/',
      },
      {
        path: 'home',
        name: 'smart-home',
        component: () => import('@/features/home/views/HomeView.vue'),
      },
      {
        path: 'activity',
        name: 'storage-history',
        component: () => import('@/features/home/views/ActivityView.vue'),
      },
      {
        path: 'tools',
        name: 'tools-hub',
        component: () => import('@/features/tools/views/ToolsHubView.vue'),
      },
      {
        path: 'tools/image',
        name: 'image-studio',
        component: () => import('@/features/tools/views/ImageToolView.vue'),
      },
      {
        path: 'tools/zip',
        name: 'zip-tools',
        component: () => import('@/features/tools/views/ZipToolView.vue'),
      },
      {
        path: 'tools/pdf',
        name: 'pdf-tools',
        component: () => import('@/features/tools/views/PdfToolView.vue'),
      },
      {
        path: 'tools/excel-print',
        name: 'excel-print',
        component: () => import('@/features/tools/views/ExcelPrintView.vue'),
      },
      {
        path: 'shared',
        name: 'shared',
        component: () => import('@/features/share/views/SharesView.vue'),
      },
      {
        path: 'trash',
        name: 'trash',
        component: () => import('@/features/trash/views/TrashView.vue'),
      },
      {
        path: 'media',
        name: 'media',
        component: () => import('@/features/media/views/MediaView.vue'),
      },
      {
        path: 'remote',
        name: 'remote',
        component: () => import('@/features/remote/views/RemoteView.vue'),
      },
      {
        path: 'tools/base64',
        name: 'base64',
        component: () => import('@/features/tools/views/Base64WorkspaceView.vue'),
      },
      {
        path: 'users',
        name: 'users',
        component: () => import('@/features/users/views/UsersView.vue'),
      },
      {
        path: 'settings',
        name: 'settings',
        component: () => import('@/features/settings/views/SettingsView.vue'),
      },
    ],
  },
]

export const router = createRouter({
  history: createWebHistory(),
  routes,
})

interface SystemStatusLite {
  admin_exists: boolean
  ready: boolean
  authenticated?: boolean
  is_admin?: boolean
}

let cachedStatus: SystemStatusLite | null = null
let statusFetchPromise: Promise<SystemStatusLite> | null = null

/** Clear the cached status after login, logout or a completed setup. */
export function invalidateSystemStatus(): void {
  cachedStatus = null
}

async function getSystemStatusCached(): Promise<SystemStatusLite> {
  if (cachedStatus) return cachedStatus
  if (statusFetchPromise) return statusFetchPromise

  statusFetchPromise = (async () => {
    try {
      const resp = await api.get<SystemStatusLite>('/api/system/status')
      cachedStatus = {
        admin_exists: resp.admin_exists,
        ready: resp.ready,
        authenticated: resp.authenticated,
        is_admin: resp.is_admin,
      }
      return cachedStatus
    } catch {
      return { admin_exists: false, ready: false }
    } finally {
      statusFetchPromise = null
    }
  })()

  return statusFetchPromise
}

router.beforeEach(async (to) => {
  if (to.meta.public) return true

  const status = await getSystemStatusCached()

  // Fresh install → the v2 setup landing (legacy /setup stays available).
  if (!status.admin_exists) {
    return { path: '/v2/setup' }
  }

  // Admin exists but Telegram is not ready → resume the wizard as the admin.
  if (!status.ready) {
    if (status.authenticated === false || status.is_admin === false) {
      return { path: '/v2/login', query: { next: to.fullPath } }
    }
    return { path: '/v2/setup/telegram' }
  }

  // The SPA shell is public; APIs still enforce auth, but avoid rendering an
  // empty dashboard for signed-out visitors.
  if (status.authenticated === false) {
    return { path: '/v2/login', query: { next: to.fullPath } }
  }

  return true
})
