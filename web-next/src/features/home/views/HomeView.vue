<script setup lang="ts">
import { computed, inject, ref, type Ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useQueryClient } from '@tanstack/vue-query'
import { Activity, ArrowDownToLine, ArrowRight, File, FileText, FolderOpen, FolderPlus, Globe2, HardDrive, House, Image, Music, RefreshCw, Upload, Video, X } from '@lucide/vue'
import { createFolder, downloadUrl } from '@/features/files/api/filesApi'
import { useUploadQueue } from '@/features/upload/composables/useUploadQueue'
import { useHomeQuery, useActivityPreview, SMART_QUERY_KEY } from '../composables/useHomeQuery'
import type { StorageCategory } from '../api/homeApi'
import { formatHomeBytes, formatHomeDate } from '../utils/homeFormat'
import ActivityItems from '../components/ActivityItems.vue'
import RequestFolderDialog from '../components/RequestFolderDialog.vue'

const { t, n, locale } = useI18n()
const qc = useQueryClient()
const { data, isPending, isError, isFetching, refetch } = useHomeQuery()
const history = useActivityPreview()
const picker = ref<HTMLInputElement | null>(null)
const folderDialog = ref<HTMLDialogElement | null>(null)
const newFolderName = ref('')
const folderBusy = ref(false)
const folderFailed = ref(false)
const requestOpen = ref(false)
const actionFailed = ref(false)
const queue = useUploadQueue()
const panelCollapsed = inject<Ref<boolean>>('uploadPanelCollapsed')
const panelOpen = computed(() => queue.taskList.value.length > 0 && panelCollapsed?.value === false)

const categoryStyles = {
  images: { icon: Image, color: 'bg-violet-500', text: 'text-violet-700 dark:text-violet-300' },
  videos: { icon: Video, color: 'bg-primary-500', text: 'text-primary-700 dark:text-primary-300' },
  audio: { icon: Music, color: 'bg-teal-500', text: 'text-teal-700 dark:text-teal-300' },
  documents: { icon: FileText, color: 'bg-amber-500', text: 'text-amber-800 dark:text-amber-300' },
  other: { icon: File, color: 'bg-slate-400', text: 'text-slate-600 dark:text-slate-300' },
}
function categoryStyle(kind: StorageCategory) { return categoryStyles[kind] || categoryStyles.other }
const categoryTotal = computed(() => (data.value?.categories || []).reduce((sum, category) => sum + category.bytes, 0))
function proportion(bytes: number) { return categoryTotal.value > 0 ? (bytes / categoryTotal.value) * 100 : 0 }
function label(kind: StorageCategory) { return t('smart.categories.' + kind) }
function fileIcon(value?: string | null) {
  const mime = value || ''
  if (mime.startsWith('image/')) return Image
  if (mime.startsWith('video/')) return Video
  if (mime.startsWith('audio/')) return Music
  if (mime.startsWith('text/') || mime.includes('pdf') || mime.includes('document') || mime.includes('spreadsheet')) return FileText
  return File
}
async function refresh() {
  await Promise.all([refetch(), history.refetch()])
}
async function addFiles(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  if (!files.length) return
  actionFailed.value = false
  try {
    if (panelCollapsed) panelCollapsed.value = false
    await queue.enqueueFiles(files, '/')
    await qc.invalidateQueries({ queryKey: SMART_QUERY_KEY })
  } catch { actionFailed.value = true }
}
function openFolder() {
  newFolderName.value = ''
  folderFailed.value = false
  folderDialog.value?.showModal()
}
function closeFolder() { if (!folderBusy.value) folderDialog.value?.close() }
async function saveFolder() {
  if (!newFolderName.value.trim() || folderBusy.value) return
  folderBusy.value = true
  folderFailed.value = false
  try {
    await createFolder(newFolderName.value.trim(), '/')
    folderBusy.value = false
    closeFolder()
    void qc.invalidateQueries({ queryKey: ['files'] })
    void qc.invalidateQueries({ queryKey: SMART_QUERY_KEY })
  } catch { folderFailed.value = true }
  finally { folderBusy.value = false }
}
function closeRequest() {
  requestOpen.value = false
  void qc.invalidateQueries({ queryKey: SMART_QUERY_KEY })
}
</script>

<template>
  <div class="h-full min-w-0 overflow-y-auto px-3 py-4 sm:px-6 sm:py-6" :class="panelOpen ? 'pb-[calc(5rem_+_min(45vh,380px))] sm:pb-24' : 'pb-24'">
    <div class="workspace-fluid space-y-4 sm:space-y-5">
      <header class="flex min-w-0 flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
        <div class="flex min-w-0 items-start gap-3">
          <span class="grid size-11 shrink-0 place-items-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200"><House :size="22" aria-hidden="true" /></span>
          <div class="min-w-0">
            <h1 class="text-2xl font-semibold tracking-tight text-slate-900 dark:text-white">{{ t('smart.home.title') }}</h1>
            <p class="mt-0.5 text-sm text-slate-500 dark:text-slate-400">{{ t('smart.home.subtitle') }}</p>
          </div>
        </div>
        <div class="flex min-w-0 flex-wrap items-center gap-2 sm:shrink-0">
          <RouterLink :to="{ name: 'files' }" class="btn-primary min-h-11 min-w-0 flex-1 justify-center sm:flex-none">
            <FolderOpen :size="19" class="shrink-0" aria-hidden="true" /><span>{{ t('nav.my_files') }}</span>
            <ArrowRight :size="15" class="shrink-0" aria-hidden="true" />
          </RouterLink>
          <button type="button" class="btn-outline grid size-11 shrink-0 place-items-center !p-0" :aria-label="t('smart.refresh')" :title="t('smart.refresh')" :disabled="isFetching || history.isFetching.value" @click="refresh">
            <RefreshCw :size="18" :class="isFetching || history.isFetching.value ? 'animate-spin' : ''" aria-hidden="true" />
          </button>
        </div>
      </header>

      <section aria-labelledby="quick-title">
        <h2 id="quick-title" class="mb-2 text-sm font-semibold text-slate-700 dark:text-slate-200">{{ t('smart.quick.title') }}</h2>
        <div class="workspace-quick-grid">
          <RouterLink :to="{ name: 'files' }" class="quick-card bg-primary-600 text-white hover:bg-primary-700" :aria-label="t('nav.my_files')">
            <span class="quick-icon bg-white/20"><FolderOpen :size="21" aria-hidden="true" /></span>
            <span class="min-w-0 flex-1"><strong class="block font-semibold">{{ t('nav.my_files') }}</strong><span class="quick-sub text-white/85">{{ t('workspace_ui.open_files_hint') }}</span></span>
          </RouterLink>
          <button type="button" class="quick-card app-card" @click="picker?.click()">
            <span class="quick-icon bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200"><Upload :size="21" aria-hidden="true" /></span>
            <span class="min-w-0 flex-1"><strong class="block font-semibold">{{ t('smart.quick.upload') }}</strong><span class="quick-sub text-slate-500 dark:text-slate-400">{{ t('smart.quick.upload_hint') }}</span></span>
          </button>
          <button type="button" class="quick-card app-card" @click="openFolder">
            <span class="quick-icon bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200"><FolderPlus :size="21" aria-hidden="true" /></span>
            <span class="min-w-0 flex-1"><strong class="block font-semibold">{{ t('smart.quick.folder') }}</strong><span class="quick-sub text-slate-500 dark:text-slate-400">{{ t('smart.quick.folder_hint') }}</span></span>
          </button>
          <button type="button" class="quick-card app-card" @click="requestOpen = true">
            <span class="quick-icon bg-teal-50 text-teal-700 dark:bg-teal-500/15 dark:text-teal-200"><ArrowDownToLine :size="21" aria-hidden="true" /></span>
            <span class="min-w-0 flex-1"><strong class="block font-semibold">{{ t('smart.quick.request') }}</strong><span class="quick-sub text-slate-500 dark:text-slate-400">{{ t('smart.quick.request_hint') }}</span></span>
          </button>
          <RouterLink to="/remote" class="quick-card app-card">
            <span class="quick-icon bg-violet-50 text-violet-700 dark:bg-violet-500/15 dark:text-violet-200"><Globe2 :size="21" aria-hidden="true" /></span>
            <span class="min-w-0 flex-1"><strong class="block font-semibold">{{ t('smart.quick.remote') }}</strong><span class="quick-sub text-slate-500 dark:text-slate-400">{{ t('smart.quick.remote_hint') }}</span></span>
          </RouterLink>
        </div>
        <input ref="picker" type="file" multiple class="hidden" @change="addFiles" />
        <p v-if="actionFailed" role="alert" class="mt-2 text-sm text-red-700 dark:text-red-300">{{ t('smart.quick.upload_failed') }}</p>
      </section>

      <div v-if="isPending" role="status" class="app-card p-6 text-center text-sm text-slate-600 dark:text-slate-300">{{ t('loading') }}</div>
      <div v-else-if="isError && !data" role="alert" class="app-card space-y-3 p-6">
        <h2 class="font-semibold">{{ t('smart.home.load_failed') }}</h2>
        <button type="button" class="btn-outline min-h-11" @click="refetch()">{{ t('retry') }}</button>
      </div>
      <template v-else-if="data">
        <p v-if="isError" role="status" class="rounded-xl bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:bg-amber-500/15 dark:text-amber-200">{{ t('smart.stale') }}</p>
        <section class="app-card min-w-0 p-4 sm:p-5" aria-labelledby="storage-title">
          <div class="mb-4 flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0">
              <h2 id="storage-title" class="flex items-center gap-2 text-sm font-semibold"><HardDrive :size="17" class="text-primary-600 dark:text-primary-300" aria-hidden="true" />{{ t('smart.storage.title') }}</h2>
              <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ t('smart.storage.scope') }}</p>
            </div>
            <RouterLink to="/activity" class="inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-primary-700 dark:text-primary-300">
              {{ t('smart.storage.view_history') }}<ArrowRight :size="15" aria-hidden="true" />
            </RouterLink>
          </div>
          <div class="workspace-storage-split min-w-0">
            <div class="min-w-0">
              <p class="text-xs font-medium text-slate-600 dark:text-slate-300">{{ t('smart.storage.active') }}</p>
              <p class="mt-1 break-all text-3xl font-semibold tracking-tight text-slate-900 dark:text-white">{{ formatHomeBytes(data.storage.active_bytes, locale) }}</p>
              <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('smart.storage.trash') }}: {{ formatHomeBytes(data.storage.trashed_bytes, locale) }}</p>
              <div class="workspace-metric-grid mt-4">
                <div v-for="[key, count] in [['files', data.storage.file_count], ['folders', data.storage.folder_count], ['trash_count', data.storage.trash_file_count], ['requests', data.active_requests], ['shares', data.active_shares]] as const" :key="key" class="min-w-0 rounded-xl bg-slate-100 p-2.5 dark:bg-slate-800">
                  <p class="text-xs leading-4 text-slate-600 dark:text-slate-300">{{ t('smart.storage.' + key) }}</p>
                  <strong class="mt-0.5 block break-all text-lg">{{ n(count) }}</strong>
                </div>
              </div>
            </div>
            <div class="min-w-0">
              <h3 class="font-medium">{{ t('smart.categories.title') }}</h3>
              <div class="mt-3 flex h-3 overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800" :aria-label="t('smart.categories.breakdown')" role="img">
                <span v-for="category in data.categories" :key="category.kind" :style="{ width: proportion(category.bytes) + '%' }" :class="categoryStyle(category.kind).color"></span>
              </div>
              <p v-if="!categoryTotal" class="mt-2 text-xs text-slate-500 dark:text-slate-400">{{ t('smart.categories.empty') }}</p>
              <ul class="mt-2 space-y-2 text-sm">
                <li v-for="category in data.categories" :key="category.kind" class="grid min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-2">
                  <component :is="categoryStyle(category.kind).icon" :class="categoryStyle(category.kind).text" :size="17" aria-hidden="true" />
                  <div class="min-w-0">
                    <p class="font-medium">{{ label(category.kind) }}</p>
                    <p class="text-xs text-slate-500 dark:text-slate-400">{{ t('smart.storage.file_count', { count: n(category.count) }) }}</p>
                  </div>
                  <span class="text-end text-xs font-semibold sm:text-sm">{{ formatHomeBytes(category.bytes, locale) }}</span>
                </li>
              </ul>
            </div>
          </div>
        </section>

        <div class="workspace-content-pair min-w-0">
          <section class="app-card min-w-0 p-4 sm:p-5" aria-labelledby="recent-title">
            <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
              <h2 id="recent-title" class="font-semibold">{{ t('smart.recent.title') }}</h2>
              <RouterLink to="/" class="inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-primary-700 dark:text-primary-300">{{ t('smart.recent.all') }}<ArrowRight :size="15" aria-hidden="true" /></RouterLink>
            </div>
            <div v-if="!data.recent?.length" class="rounded-xl bg-slate-100 px-4 py-8 text-center dark:bg-slate-800">
              <File :size="26" class="mx-auto mb-2 text-slate-500" aria-hidden="true" />
              <p class="text-sm font-medium">{{ t('smart.recent.empty') }}</p>
              <button type="button" class="mt-3 text-sm font-semibold text-primary-700 dark:text-primary-300" @click="picker?.click()">{{ t('smart.quick.upload') }}</button>
            </div>
            <ul v-else class="divide-y divide-slate-100 dark:divide-slate-800">
              <li v-for="file in data.recent" :key="file.id" class="flex min-w-0 items-center gap-2 py-2">
                <span class="grid size-10 shrink-0 place-items-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-300"><component :is="fileIcon(file.mime_type)" :size="20" aria-hidden="true" /></span>
                <RouterLink :to="{ name: 'files', query: file.path && file.path !== '/' ? { path: file.path } : {} }" class="min-w-0 flex-1 rounded-lg py-1 hover:text-primary-700 dark:hover:text-primary-300">
                  <p class="truncate text-sm font-medium" :title="file.filename"><bdi>{{ file.filename }}</bdi></p>
                  <p class="mt-0.5 truncate text-xs text-slate-500 dark:text-slate-400"><bdi>{{ file.path || '/' }}</bdi> · {{ formatHomeBytes(file.size, locale) }}</p>
                  <time :datetime="file.created_at" class="text-xs text-slate-500 dark:text-slate-400">{{ formatHomeDate(file.created_at, locale) }}</time>
                </RouterLink>
                <a :href="downloadUrl(file.id)" :aria-label="t('smart.recent.download_named', { name: file.filename })" :title="t('smart.recent.download')" class="btn-ghost grid size-11 shrink-0 place-items-center !p-0">
                  <ArrowDownToLine :size="18" aria-hidden="true" />
                </a>
              </li>
            </ul>
          </section>
          <section class="app-card min-w-0 p-4 sm:p-5" aria-labelledby="activity-preview-title">
            <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
              <h2 id="activity-preview-title" class="font-semibold">{{ t('smart.activity.recent') }}</h2>
              <RouterLink to="/activity" class="inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-primary-700 dark:text-primary-300">{{ t('smart.activity.view_all') }}<ArrowRight :size="15" aria-hidden="true" /></RouterLink>
            </div>
            <p v-if="history.isPending.value" class="py-6 text-sm text-slate-500" role="status">{{ t('loading') }}</p>
            <div v-else-if="history.isError.value" role="alert" class="space-y-2 text-sm">
              <p>{{ t('smart.activity.load_failed') }}</p>
              <button type="button" class="btn-outline min-h-11" @click="history.refetch()">{{ t('retry') }}</button>
            </div>
            <ActivityItems v-else-if="history.data.value?.events?.length" :events="history.data.value.events" compact />
            <div v-else class="rounded-xl bg-slate-100 px-4 py-8 text-center dark:bg-slate-800">
              <Activity :size="26" class="mx-auto mb-2 text-slate-500" aria-hidden="true" />
              <p class="text-sm font-medium">{{ t('smart.activity.empty') }}</p>
              <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ t('smart.activity.scope') }}</p>
            </div>
          </section>
        </div>
      </template>
    </div>

    <RequestFolderDialog v-if="requestOpen" @close="closeRequest" />

    <Teleport to="body">
      <dialog ref="folderDialog" aria-labelledby="home-folder-title" class="m-auto w-[calc(100%_-_1.5rem)] max-w-sm rounded-2xl bg-white p-0 text-slate-900 shadow-xl backdrop:bg-slate-950/55 dark:bg-slate-900 dark:text-slate-100" @cancel.prevent="closeFolder" @click.self="closeFolder">
        <form class="space-y-4 p-4 sm:p-5" @submit.prevent="saveFolder">
          <header class="flex items-center justify-between gap-2">
            <h2 id="home-folder-title" class="text-lg font-semibold">{{ t('files.create_folder') }}</h2>
            <button type="button" class="btn-ghost grid size-11 place-items-center !p-0" :aria-label="t('close')" :disabled="folderBusy" @click="closeFolder"><X :size="18" aria-hidden="true" /></button>
          </header>
          <label class="block text-sm font-medium">{{ t('smart.quick.folder_name') }}
            <input v-model="newFolderName" autofocus required maxlength="255" class="mt-1.5 min-h-11 w-full rounded-lg border border-slate-300 px-3 py-2 dark:border-slate-600 dark:bg-slate-950" />
          </label>
          <p v-if="folderFailed" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t('smart.quick.folder_failed') }}</p>
          <footer class="flex flex-wrap justify-end gap-2">
            <button type="button" class="btn-outline min-h-11" :disabled="folderBusy" @click="closeFolder">{{ t('close') }}</button>
            <button type="submit" class="btn-primary min-h-11" :disabled="folderBusy || !newFolderName.trim()">{{ t(folderBusy ? 'loading' : 'files.create') }}</button>
          </footer>
        </form>
      </dialog>
    </Teleport>
  </div>
</template>

<style scoped>
@reference "../../../style.css";
.quick-card {
  @apply flex min-h-16 min-w-0 items-center gap-2 rounded-xl p-2.5 text-start text-sm leading-5 transition-colors sm:gap-2.5 sm:p-3 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/50;
}
.quick-card.app-card {
  @apply hover:bg-primary-50/50 dark:hover:bg-primary-500/5;
}
.quick-icon {
  @apply grid size-9 shrink-0 place-items-center rounded-lg sm:size-11;
}
.quick-sub {
  @apply mt-0.5 block text-xs leading-4;
}
@media (max-width: 479px) { .quick-sub { display: none; } }
</style>
