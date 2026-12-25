<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  AlertCircle, ArrowUp, CheckCircle2, ChevronRight, Cloud, Download, Eye, FolderOpen,
  Grid2X2, List, Lock, Monitor, Moon, RefreshCw, Search, Sun,
} from '@lucide/vue'
import { useTheme } from '@/shared/composables/useTheme'
import {
  fetchSharedFolderFiles, getShareMeta, verifySharePassword, shareDownloadUrl,
  shareStreamUrl, shareThumbUrl, shareFolderDownloadUrl, shareFileDownloadUrl,
  shareFileStreamUrl, shareFileThumbUrl, type SharedFile, type ShareMeta,
} from '../api/sharePublicApi'
import {
  failureFor, statusOf, virtualFolderPath, isShareFolderName, foldSearch,
  formatSharedBytes, formatSharedDate, previewKind, type ShareFailure,
} from '../utils/publicShare'
import PublicFileArt from '../components/PublicFileArt.vue'
import PublicPreviewDialog from '../components/PublicPreviewDialog.vue'

const route = useRoute()
const { t, n, locale } = useI18n()
const token = computed(() => String(route.params.token || ''))
type PageState = 'loading' | 'password' | 'file' | 'folder' | 'error'
const state = ref<PageState>('loading')
const errorKey = ref<ShareFailure>('load_error')
const meta = ref<ShareMeta | null>(null)
const password = ref('')
const passwordError = ref('')
const passwordLoading = ref(false)
const passwordInput = ref<HTMLInputElement | null>(null)
const folderFiles = ref<SharedFile[]>([])
const totalSize = ref(0)
const segments = ref<string[]>([])
const folderLoading = ref(false)
const folderError = ref<ShareFailure | null>(null)
const search = ref('')
const view = ref<'list' | 'grid'>('list')
const preview = ref<{ filename: string; mime?: string | null; size: number; source: string; download: string } | null>(null)
let request: AbortController | null = null
const { mode, isDark, cycle } = useTheme()
const themeIcon = computed(() => mode.value === 'system' ? Monitor : isDark.value ? Moon : Sun)

const currentPath = computed(() => virtualFolderPath(segments.value) || '/')
const currentFolderName = computed(() => segments.value[segments.value.length - 1] || meta.value?.filename || '')
const filteredFiles = computed(() => {
  const query = foldSearch(search.value)
  return query ? folderFiles.value.filter((file) => foldSearch(file.filename).includes(query)) : folderFiles.value
})
const folderCount = computed(() => folderFiles.value.filter((file) => file.is_folder).length)
const fileCount = computed(() => folderFiles.value.length - folderCount.value)
const rootZip = computed(() => shareFolderDownloadUrl(token.value, currentPath.value))

function changeLanguage(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  if (value !== 'vi' && value !== 'en') return
  locale.value = value
  localStorage.setItem('locale', value)
  document.documentElement.lang = value
  document.documentElement.removeAttribute('dir')
}
function startRequest() {
  request?.abort()
  const controller = new AbortController()
  request = controller
  return controller
}
function clearContent() {
  preview.value = null
  meta.value = null
  folderFiles.value = []
  totalSize.value = 0
  segments.value = []
  search.value = ''
  folderLoading.value = false
  folderError.value = null
}
function requirePassword() {
  clearContent()
  password.value = ''
  passwordError.value = ''
  passwordLoading.value = false
  state.value = 'password'
  void nextTick(() => passwordInput.value?.focus())
}
function globalFailure(status: number) {
  if (status === 401) { requirePassword(); return }
  clearContent()
  password.value = ''
  passwordLoading.value = false
  errorKey.value = failureFor(status)
  state.value = 'error'
}
async function loadShare() {
  const controller = startRequest()
  const linkToken = token.value
  clearContent()
  state.value = 'loading'
  passwordLoading.value = false
  passwordError.value = ''
  try {
    // Read the public metadata first. Single-file links never probe the folder route.
    const info = await getShareMeta(linkToken, controller.signal)
    if (controller.signal.aborted) return
    if (info.isFolder) {
      const data = await fetchSharedFolderFiles(linkToken, '/', controller.signal)
      if (controller.signal.aborted) return
      folderFiles.value = data.files
      totalSize.value = data.total_size
      meta.value = info
      state.value = 'folder'
    } else {
      meta.value = info
      state.value = 'file'
    }
  } catch (error) {
    if (!controller.signal.aborted) globalFailure(statusOf(error))
  }
}
async function unlock() {
  if (!password.value || passwordLoading.value) return
  const controller = startRequest()
  passwordLoading.value = true
  passwordError.value = ''
  try {
    await verifySharePassword(token.value, password.value, controller.signal)
    if (controller.signal.aborted) return
    password.value = ''
    await loadShare()
  } catch (error) {
    if (controller.signal.aborted) return
    const status = statusOf(error)
    if (status === 404 || status === 410) globalFailure(status)
    else passwordError.value = status === 401 ? 'incorrect_password' : failureFor(status)
  } finally {
    if (request === controller) passwordLoading.value = false
  }
}

async function navigateFolder(next: string[], resetFilter = true) {
  if (state.value !== 'folder') return
  const path = virtualFolderPath(next)
  if (path === null) {
    folderError.value = 'access_denied'
    return
  }
  const controller = startRequest()
  folderLoading.value = true
  folderError.value = null
  try {
    const data = await fetchSharedFolderFiles(token.value, path, controller.signal)
    if (controller.signal.aborted) return
    // Commit path AND contents together; a failed/late listing cannot relabel old data.
    segments.value = [...next]
    folderFiles.value = data.files
    totalSize.value = data.total_size
    if (resetFilter) search.value = ''
  } catch (error) {
    if (controller.signal.aborted) return
    const status = statusOf(error)
    if (status === 401 || status === 404 || status === 410) globalFailure(status)
    else folderError.value = failureFor(status)
  } finally {
    if (request === controller) folderLoading.value = false
  }
}
function enterFolder(file: SharedFile) {
  if (!file.is_folder || !isShareFolderName(file.filename)) return
  void navigateFolder([...segments.value, file.filename])
}
function previewSingle() {
  if (!meta.value || !previewKind(meta.value.mimeType, meta.value.filename)) return
  preview.value = {
    filename: meta.value.filename, mime: meta.value.mimeType, size: meta.value.size,
    source: shareStreamUrl(token.value), download: shareDownloadUrl(token.value),
  }
}
function previewFile(file: SharedFile) {
  if (file.is_folder || !previewKind(file.mime_type, file.filename)) return
  preview.value = {
    filename: file.filename, mime: file.mime_type, size: file.size,
    source: shareFileStreamUrl(token.value, file.id), download: shareFileDownloadUrl(token.value, file.id),
  }
}
function itemCount(count: number) {
  return t(count === 1 ? 'public_share.item_one' : 'public_share.item_count', { count: n(count) })
}

watch(token, () => { view.value = 'list'; void loadShare() }, { immediate: true })
onUnmounted(() => { request?.abort(); preview.value = null })
</script>

<template>
  <div class="min-h-dvh bg-slate-100 dark:bg-slate-950">
    <!-- Public-only brand/header. No links or actions lead into the owner's app. -->
    <header class="sticky top-0 z-20 border-b border-slate-200 bg-white/95 backdrop-blur dark:border-slate-800 dark:bg-slate-900/95">
      <div class="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-2 px-3 py-2.5 sm:px-6 sm:py-3">
        <div class="flex min-w-0 items-center gap-2.5">
          <span class="grid size-10 shrink-0 place-items-center rounded-xl bg-primary-600 text-white"><Cloud :size="21" aria-hidden="true" /></span>
          <div class="min-w-0">
            <p class="flex items-center gap-1.5 font-semibold leading-5 text-slate-900 dark:text-white">{{ t('app_name') }} <span class="rounded bg-primary-50 px-1.5 py-0.5 text-[10px] font-bold text-primary-700 dark:bg-primary-500/15 dark:text-primary-200">V2</span></p>
            <p class="text-xs text-slate-500 dark:text-slate-400">{{ t('public_share.shared_link') }}</p>
          </div>
        </div>
        <div class="flex shrink-0 items-center gap-1.5">
          <select :value="locale" :aria-label="t('public_share.language')" class="min-h-11 max-w-full rounded-lg border border-slate-300 bg-white px-2 text-sm dark:border-slate-700 dark:bg-slate-950" @change="changeLanguage">
            <option v-if="locale !== 'vi' && locale !== 'en'" :value="locale">{{ locale }}</option>
            <option value="vi">Tiếng Việt</option>
            <option value="en">English</option>
          </select>
          <button type="button" class="btn-ghost grid size-11 place-items-center !p-0" :title="t('public_share.theme')" :aria-label="t('public_share.theme')" @click="cycle">
            <component :is="themeIcon" :size="19" aria-hidden="true" />
          </button>
        </div>
      </div>
    </header>

    <main class="mx-auto w-full min-w-0 max-w-6xl space-y-4 px-3 py-4 sm:px-6 sm:py-7">
      <section v-if="state === 'loading'" class="app-card mx-auto max-w-lg p-8 text-center" role="status">
        <RefreshCw :size="28" class="mx-auto mb-3 animate-spin text-primary-600 dark:text-primary-300" aria-hidden="true" />
        <p class="text-sm text-slate-600 dark:text-slate-300">{{ t('public_share.loading_share') }}</p>
      </section>

      <section v-else-if="state === 'error'" class="app-card mx-auto max-w-lg space-y-3 p-6 text-center" role="alert">
        <span class="mx-auto grid size-14 place-items-center rounded-2xl bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300"><AlertCircle :size="28" aria-hidden="true" /></span>
        <h1 class="text-xl font-semibold">{{ t('public_share.' + errorKey + '_title') }}</h1>
        <p class="text-sm leading-6 text-slate-600 dark:text-slate-300">{{ t('public_share.' + errorKey) }}</p>
        <button v-if="errorKey === 'load_error' || errorKey === 'rate_limited'" type="button" class="btn-primary min-h-11 justify-center" @click="loadShare">
          <RefreshCw :size="16" aria-hidden="true" />{{ t('retry') }}
        </button>
      </section>

      <section v-else-if="state === 'password'" class="app-card mx-auto max-w-md space-y-4 p-5 sm:p-7">
        <div class="text-center">
          <span class="mx-auto mb-3 grid size-14 place-items-center rounded-2xl bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300"><Lock :size="27" aria-hidden="true" /></span>
          <h1 class="text-xl font-semibold">{{ t('public_share.password_title') }}</h1>
          <p class="mt-1 text-sm leading-6 text-slate-600 dark:text-slate-300">{{ t('public_share.password_help') }}</p>
        </div>
        <form class="space-y-3" @submit.prevent="unlock">
          <label class="block text-sm font-medium">
            {{ t('public_share.password') }}
            <input ref="passwordInput" v-model="password" type="password" required autocomplete="current-password" class="public-field mt-1.5" :disabled="passwordLoading" />
          </label>
          <p v-if="passwordError" role="alert" class="rounded-lg bg-red-50 p-2 text-sm text-red-700 dark:bg-red-500/15 dark:text-red-200">{{ t('public_share.' + passwordError) }}</p>
          <button type="submit" :disabled="passwordLoading || !password" class="btn-primary min-h-11 w-full justify-center">{{ t(passwordLoading ? 'loading' : 'public_share.unlock') }}</button>
        </form>
      </section>

      <section v-else-if="state === 'file' && meta" class="app-card mx-auto max-w-3xl min-w-0 space-y-5 p-4 sm:p-6">
        <div class="flex min-w-0 flex-col gap-4 min-[450px]:flex-row min-[450px]:items-center">
          <div v-if="meta.hasThumb" class="w-full min-[450px]:w-40">
            <PublicFileArt :filename="meta.filename" :mime="meta.mimeType" :thumb-url="shareThumbUrl(token)" large />
          </div>
          <PublicFileArt v-else :filename="meta.filename" :mime="meta.mimeType" />
          <div class="min-w-0 flex-1">
            <span class="readonly-badge"><CheckCircle2 :size="14" aria-hidden="true" />{{ t('public_share.read_only') }}</span>
            <h1 class="mt-2 break-words text-2xl font-semibold tracking-tight text-slate-900 [overflow-wrap:anywhere] dark:text-white"><bdi>{{ meta.filename }}</bdi></h1>
            <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('public_share.shared_file') }} · {{ formatSharedBytes(meta.size, locale) }}</p>
          </div>
        </div>
        <div class="flex flex-wrap gap-2 border-t border-slate-200 pt-4 dark:border-slate-800">
          <button v-if="previewKind(meta.mimeType, meta.filename)" type="button" class="btn-outline min-h-11 flex-1 justify-center sm:flex-none" @click="previewSingle">
            <Eye :size="18" aria-hidden="true" />{{ t('public_share.preview') }}
          </button>
          <a :href="shareDownloadUrl(token)" class="btn-primary min-h-11 flex-1 justify-center sm:flex-none"><Download :size="19" aria-hidden="true" />{{ t('download') }}</a>
        </div>
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ t('public_share.scope_hint') }}</p>
      </section>

      <template v-else-if="state === 'folder' && meta">
        <section class="app-card min-w-0 p-4 sm:p-5" aria-labelledby="shared-folder-title">
          <div class="flex min-w-0 flex-wrap items-start justify-between gap-4">
            <div class="flex min-w-0 flex-1 items-start gap-3">
              <span class="grid size-12 shrink-0 place-items-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200"><FolderOpen :size="25" aria-hidden="true" /></span>
              <div class="min-w-0 flex-1">
                <span class="readonly-badge"><CheckCircle2 :size="14" aria-hidden="true" />{{ t('public_share.read_only') }}</span>
                <h1 id="shared-folder-title" class="mt-1.5 break-words text-2xl font-semibold tracking-tight text-slate-900 [overflow-wrap:anywhere] dark:text-white"><bdi>{{ meta.filename }}</bdi></h1>
                <p class="mt-0.5 text-sm text-slate-500 dark:text-slate-400">{{ t('public_share.scope_hint') }}</p>
              </div>
            </div>
            <a v-if="!folderLoading" :href="rootZip" class="btn-primary min-h-11 w-full justify-center sm:w-auto" :aria-label="t('public_share.download_zip_named', { name: currentFolderName })">
              <Download :size="18" aria-hidden="true" />{{ t('public_share.download_zip') }}
            </a>
            <button v-else type="button" class="btn-primary min-h-11 w-full justify-center sm:w-auto" disabled><Download :size="18" aria-hidden="true" />{{ t('public_share.download_zip') }}</button>
          </div>

          <nav :aria-label="t('public_share.breadcrumb')" class="mt-4">
            <ol class="flex min-w-0 flex-wrap items-center gap-1 rounded-xl bg-slate-100 px-2 py-1 dark:bg-slate-800">
              <li class="min-w-0">
                <button type="button" :aria-current="!segments.length ? 'page' : undefined" :disabled="!segments.length" class="crumb" @click="navigateFolder([])">
                  <FolderOpen :size="16" class="shrink-0" aria-hidden="true" /><span class="min-w-0 break-words [overflow-wrap:anywhere]"><bdi>{{ meta.filename }}</bdi></span>
                </button>
              </li>
              <li v-for="(name, index) in segments" :key="index" class="flex min-w-0 items-center gap-1">
                <ChevronRight :size="15" class="shrink-0 text-slate-400" aria-hidden="true" />
                <button type="button" :aria-current="index === segments.length - 1 ? 'page' : undefined" :disabled="index === segments.length - 1" class="crumb" @click="navigateFolder(segments.slice(0, index + 1))">
                  <span class="min-w-0 break-words [overflow-wrap:anywhere]"><bdi>{{ name }}</bdi></span>
                </button>
              </li>
            </ol>
          </nav>
          <div class="mt-3 flex flex-wrap items-center justify-between gap-2 text-sm">
            <div class="min-w-0">
              <p class="font-medium text-slate-800 dark:text-slate-200">{{ itemCount(folderFiles.length) }} · {{ formatSharedBytes(totalSize, locale) }}</p>
              <p class="mt-0.5 text-xs text-slate-500 dark:text-slate-400">{{ t('public_share.folder_summary', { folders: n(folderCount), files: n(fileCount) }) }} · {{ t('public_share.recursive_size') }}</p>
            </div>
            <button v-if="segments.length" type="button" class="btn-outline min-h-11" @click="navigateFolder(segments.slice(0, -1))">
              <ArrowUp :size="16" aria-hidden="true" />{{ t('public_share.up') }}
            </button>
          </div>
        </section>

        <section class="min-w-0" aria-labelledby="folder-contents-title">
          <div class="mb-3 flex min-w-0 flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
            <div class="min-w-0">
              <h2 id="folder-contents-title" class="break-words text-lg font-semibold text-slate-900 [overflow-wrap:anywhere] dark:text-slate-100"><bdi>{{ currentFolderName }}</bdi></h2>
              <p v-if="search" aria-live="polite" class="text-xs text-slate-500 dark:text-slate-400">{{ t('public_share.search_results', { shown: n(filteredFiles.length), total: n(folderFiles.length) }) }}</p>
              <p v-else class="text-xs text-slate-500 dark:text-slate-400">{{ t('public_share.folder_contents') }}</p>
            </div>
            <div class="flex min-w-0 flex-col gap-2 min-[480px]:flex-row">
              <label class="flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-lg border border-slate-300 bg-white px-2.5 focus-within:ring-2 focus-within:ring-primary-500/50 dark:border-slate-700 dark:bg-slate-900">
                <Search :size="18" class="shrink-0 text-slate-500 dark:text-slate-400" aria-hidden="true" />
                <input v-model="search" type="search" :placeholder="t('public_share.search_here')" :aria-label="t('public_share.search_here')" class="min-h-11 min-w-0 flex-1 bg-transparent text-sm outline-none" />
              </label>
              <div class="flex shrink-0 items-center gap-2">
                <div role="group" :aria-label="t('public_share.view_mode')" class="flex gap-1 rounded-lg bg-slate-200/80 p-0.5 dark:bg-slate-800">
                  <button type="button" :aria-pressed="view === 'list'" :aria-label="t('public_share.list')" :title="t('public_share.list')" class="view-btn" :class="view === 'list' ? 'view-active' : ''" @click="view = 'list'"><List :size="19" aria-hidden="true" /></button>
                  <button type="button" :aria-pressed="view === 'grid'" :aria-label="t('public_share.grid')" :title="t('public_share.grid')" class="view-btn" :class="view === 'grid' ? 'view-active' : ''" @click="view = 'grid'"><Grid2X2 :size="19" aria-hidden="true" /></button>
                </div>
                <button type="button" class="btn-outline grid size-11 shrink-0 place-items-center !p-0" :disabled="folderLoading" :title="t('public_share.refresh')" :aria-label="t('public_share.refresh')" @click="navigateFolder(segments, false)">
                  <RefreshCw :size="18" :class="folderLoading ? 'animate-spin' : ''" aria-hidden="true" />
                </button>
              </div>
            </div>
          </div>
          <div v-if="folderError" role="alert" class="mb-3 rounded-xl bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-500/15 dark:text-amber-200">
            <p>{{ t('public_share.' + folderError) }}</p>
            <p class="mt-1 text-xs">{{ t('public_share.folder_unchanged') }}</p>
          </div>

          <div v-if="folderLoading" role="status" class="app-card p-8 text-center text-sm text-slate-600 dark:text-slate-300">
            <RefreshCw :size="24" class="mx-auto mb-2 animate-spin text-primary-600 dark:text-primary-300" aria-hidden="true" />{{ t('public_share.loading_folder') }}
          </div>
          <div v-else-if="!folderFiles.length" class="app-card rounded-xl p-8 text-center">
            <FolderOpen :size="35" class="mx-auto mb-3 text-slate-400" aria-hidden="true" />
            <p class="font-medium">{{ t('public_share.empty_title') }}</p>
            <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('public_share.empty_help') }}</p>
          </div>
          <div v-else-if="!filteredFiles.length" class="app-card space-y-2 p-8 text-center">
            <Search :size="32" class="mx-auto mb-2 text-slate-400" aria-hidden="true" />
            <p class="font-medium">{{ t('public_share.no_results') }}</p>
            <button type="button" class="btn-outline min-h-11" @click="search = ''">{{ t('public_share.clear_search') }}</button>
          </div>
          <ul v-else :class="view === 'grid' ? 'grid min-w-0 grid-cols-1 gap-3 min-[420px]:grid-cols-2 md:grid-cols-3 xl:grid-cols-4' : 'app-card divide-y divide-slate-100 overflow-hidden dark:divide-slate-800'">
            <li v-for="file in filteredFiles" :key="file.id"
              class="min-w-0"
              :class="view === 'grid' ? 'app-card flex flex-col gap-2 p-3' : 'flex flex-wrap items-center gap-2 px-3 py-2 min-[360px]:flex-nowrap sm:px-4'"
            >
              <button v-if="file.is_folder"
                type="button"
                :title="file.filename"
                :disabled="!isShareFolderName(file.filename)"
                class="min-h-11 min-w-0 rounded-xl text-start transition-colors hover:bg-primary-50/70 disabled:opacity-60 dark:hover:bg-primary-500/10"
                :class="view === 'grid' ? 'flex w-full flex-col gap-2 p-1' : 'flex flex-[1_1_100%] items-center gap-3 p-1 min-[360px]:flex-1'"
                @click="enterFolder(file)"
              >
                <PublicFileArt :filename="file.filename" :folder="true" :large="view === 'grid'" />
                <div class="min-w-0 flex-1">
                  <p class="break-words font-medium text-slate-900 [overflow-wrap:anywhere] dark:text-slate-100"><bdi>{{ file.filename }}</bdi></p>
                  <p class="mt-0.5 text-xs text-slate-500 dark:text-slate-400">{{ t(isShareFolderName(file.filename) ? 'public_share.folder' : 'public_share.folder_unavailable') }}</p>
                </div>
                <ChevronRight v-if="view === 'list'" :size="18" class="shrink-0 text-slate-400" aria-hidden="true" />
              </button>
              <template v-else>
                <div class="min-w-0" :class="view === 'grid' ? 'flex flex-col gap-2' : 'flex flex-[1_1_100%] items-start gap-3 min-[360px]:flex-1'">
                  <PublicFileArt :filename="file.filename" :mime="file.mime_type" :thumb-url="file.has_thumb ? shareFileThumbUrl(token, file.id) : undefined" :large="view === 'grid'" />
                  <div class="min-w-0 flex-1">
                    <p class="break-words font-medium text-slate-900 [overflow-wrap:anywhere] dark:text-slate-100" :title="file.filename"><bdi>{{ file.filename }}</bdi></p>
                    <p class="mt-0.5 flex flex-wrap gap-x-2 text-xs text-slate-500 dark:text-slate-400">
                      <span>{{ formatSharedBytes(file.size, locale) }}</span>
                      <time v-if="formatSharedDate(file.created_at, locale)" :datetime="file.created_at">{{ formatSharedDate(file.created_at, locale) }}</time>
                    </p>
                  </div>
                </div>
                <div class="flex min-w-0 flex-wrap gap-2" :class="view === 'grid' ? 'mt-auto' : 'ms-auto'">
                  <button v-if="previewKind(file.mime_type, file.filename)" type="button"
                    class="btn-outline min-h-11 !px-2.5"
                    :class="view === 'grid' ? 'flex-1' : ''"
                    :aria-label="t('public_share.preview_named', { name: file.filename })"
                    :title="t('public_share.preview')"
                    @click="previewFile(file)"
                  >
                    <Eye :size="18" aria-hidden="true" /><span :class="view === 'grid' ? '' : 'hidden lg:inline'">{{ t('public_share.preview') }}</span>
                  </button>
                  <a :href="shareFileDownloadUrl(token, file.id)" class="btn-primary min-h-11 !px-2.5" :class="view === 'grid' ? 'flex-1' : ''"
                    :aria-label="t('public_share.download_named', { name: file.filename })" :title="t('download')">
                    <Download :size="18" aria-hidden="true" /><span :class="view === 'grid' ? '' : 'hidden lg:inline'">{{ t('download') }}</span>
                  </a>
                </div>
              </template>
            </li>
          </ul>
        </section>
      </template>

      <PublicPreviewDialog v-if="preview" :filename="preview.filename" :mime="preview.mime" :size="preview.size" :source="preview.source" :download="preview.download" @close="preview = null" />
    </main>
  </div>
</template>

<style scoped>
@reference "../../../style.css";
.public-field {
  @apply min-h-11 w-full min-w-0 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 focus-visible:border-primary-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/35 dark:border-slate-600 dark:bg-slate-950 dark:text-slate-100;
}
.readonly-badge {
  @apply inline-flex max-w-full items-center gap-1.5 rounded-full bg-teal-50 px-2 py-1 text-xs font-semibold text-teal-800 dark:bg-teal-500/15 dark:text-teal-200;
}
.crumb {
  @apply flex min-h-11 min-w-0 max-w-full items-center gap-1.5 rounded-lg px-2 text-start text-sm font-medium text-slate-600 hover:bg-white disabled:cursor-default disabled:text-slate-900 dark:text-slate-300 dark:hover:bg-slate-700 dark:disabled:text-white;
}
.view-btn {
  @apply grid size-11 shrink-0 place-items-center rounded-md text-slate-600 hover:bg-white focus-visible:ring-2 focus-visible:ring-primary-500/50 dark:text-slate-300 dark:hover:bg-slate-700;
}
.view-active {
  @apply bg-white text-primary-700 shadow-sm dark:bg-slate-700 dark:text-primary-200;
}
</style>
