<script setup lang="ts">
/**
 * SharePageView — trang public share standalone (không dùng AppLayout).
 * Route: /s/:token
 */
import { ref, computed, onMounted, shallowRef, type Component } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Download, FolderOpen, File, Lock, RefreshCw, Play } from '@lucide/vue'
import {
  fetchSharedFolderFiles,
  verifySharePassword,
  getSingleFileShareMeta,
  shareDownloadUrl,
  shareStreamUrl,
  shareFolderDownloadUrl,
  shareFileDownloadUrl,
  shareFileStreamUrl,
  shareFileThumbUrl,
  type SharedFile,
  type SingleFileMeta,
} from '../api/sharePublicApi'
import { detectFileType } from '@/features/media/utils/fileType'
import FileIcon from '@/shared/components/FileIcon.vue'

const route = useRoute()
const { t } = useI18n()

const token = computed(() => route.params.token as string)

// ── State ──
type PageState = 'loading' | 'password' | 'file' | 'folder' | 'error'
const state = ref<PageState>('loading')
const errorMsg = ref('')
const password = ref('')
const passwordError = ref('')
const passwordLoading = ref(false)

// File share state
const fileMeta = ref<SingleFileMeta | null>(null)
const showPreview = ref(false)

// Folder share state
const folderName = ref('')
const folderFiles = ref<SharedFile[]>([])
const currentPath = ref('/')
const totalSize = ref(0)

// Public preview dùng trực tiếp endpoint stream công khai (không cần session).
const previewKind = computed<
  'image' | 'video' | 'audio' | 'pdf' | 'office' | 'text' | null
>(() => {
  if (!fileMeta.value) return null
  const type = detectFileType(fileMeta.value.mimeType, fileMeta.value.filename)
  return ['image', 'video', 'audio', 'pdf', 'office', 'text'].includes(type)
    ? (type as 'image' | 'video' | 'audio' | 'pdf' | 'office' | 'text')
    : null
})

// ── Office / text preview (tải blob rồi render) ──
const officeComponent = shallowRef<Component | null>(null)
const officeBlobUrl = ref('')
const officeLoading = ref(false)
const officeError = ref(false)
const textContent = ref('')

/** Tải nội dung file và chuẩn bị component xem tương ứng. */
async function loadOfficePreview() {
  if (!previewKind.value || !['office', 'text'].includes(previewKind.value)) return
  officeLoading.value = true
  officeError.value = false
  try {
    const res = await fetch(shareStreamUrl(token.value))
    if (!res.ok) throw new Error('fetch failed')
    const blob = await res.blob()
    const ext = (fileMeta.value?.filename ?? '').split('.').pop()?.toLowerCase() ?? ''

    if (previewKind.value === 'text') {
      textContent.value = (await blob.text()).slice(0, 200_000)
      return
    }
    if (ext === 'docx' || ext === 'doc') {
      officeComponent.value = (await import('@vue-office/docx')).default
    } else if (ext === 'xlsx' || ext === 'xls') {
      officeComponent.value = (await import('@vue-office/excel')).default
    } else if (ext === 'pptx' || ext === 'ppt') {
      officeComponent.value = (await import('@vue-office/pptx')).default
    } else {
      officeError.value = true
      return
    }
    officeBlobUrl.value = URL.createObjectURL(blob)
  } catch {
    officeError.value = true
  } finally {
    officeLoading.value = false
  }
}

// ── Init ──
onMounted(async () => {
  await loadShare()
})

/** Mở preview và nạp trước nội dung nếu là tài liệu. */
function openPreview() {
  showPreview.value = true
  void loadOfficePreview()
}

async function loadShare() {
  state.value = 'loading'
  errorMsg.value = ''
  try {
    // Thử folder endpoint trước
    const resp = await fetch(`/s/${token.value}/api/files?path=/`, { credentials: 'same-origin' })
    if (resp.status === 401 || resp.status === 403) {
      state.value = 'password'
      return
    }
    if (resp.ok) {
      const data = await resp.json()
      if (data.files !== undefined) {
        state.value = 'folder'
        folderName.value = data.name || token.value
        folderFiles.value = data.files ?? []
        totalSize.value = data.total_size ?? 0
        return
      }
    }

    // Không phải folder → thử single file (HEAD request)
    try {
      const meta = await getSingleFileShareMeta(token.value)
      fileMeta.value = meta
      state.value = 'file'
    } catch (e: unknown) {
      const err = e as { status?: number }
      if (err.status === 401 || err.status === 403) {
        state.value = 'password'
      } else if (err.status === 410) {
        // 410 Gone: link CÓ tồn tại nhưng đã quá hạn — phải nói rõ, khác "không tìm thấy".
        state.value = 'error'
        errorMsg.value = t('share_expired')
      } else {
        state.value = 'error'
        errorMsg.value = t('share.not_found')
      }
    }
  } catch {
    state.value = 'error'
    errorMsg.value = t('share.load_error')
  }
}

// ── Password verify ──
async function handleVerifyPassword() {
  if (!password.value) return
  passwordLoading.value = true
  passwordError.value = ''
  try {
    await verifySharePassword(token.value, password.value)
    await loadShare()
  } catch (e: unknown) {
    const err = e as { error?: string }
    passwordError.value =
      err.error === 'incorrect_password' ? t('share.incorrect_password') : t('share.load_error')
  } finally {
    passwordLoading.value = false
  }
}

// ── Folder navigation ──
async function navigateFolder(path: string) {
  currentPath.value = path
  try {
    const data = await fetchSharedFolderFiles(token.value, path)
    folderFiles.value = data.files ?? []
    totalSize.value = data.total_size ?? 0
  } catch {
    /* ignore */
  }
}

const breadcrumbSegments = computed(() => {
  const p = currentPath.value
  if (p === '/' || p === '') return []
  const parts = p.split('/').filter(Boolean)
  return parts.map((name, i) => ({
    name,
    path: '/' + parts.slice(0, i + 1).join('/'),
    isLast: i === parts.length - 1,
  }))
})

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}

function handleFileDblClick(file: SharedFile) {
  if (file.is_folder) {
    const newPath =
      currentPath.value === '/' ? `/${file.filename}` : `${currentPath.value}/${file.filename}`
    navigateFolder(newPath)
  } else {
    window.open(shareFileDownloadUrl(token.value, file.id), '_blank')
  }
}

function isPreviewable(mimeType: string | null | undefined, filename: string): boolean {
  const type = detectFileType(mimeType, filename)
  return ['image', 'video', 'audio', 'pdf'].includes(type)
}
</script>

<template>
  <div class="flex min-h-screen flex-col bg-slate-50 dark:bg-slate-900">
    <!-- Header -->
    <header
      class="sticky top-0 z-20 border-b border-white/10 bg-linear-to-r from-primary-600 via-primary-600 to-primary-700 px-6 py-3 text-white shadow-lg shadow-primary-500/20"
    >
      <div class="mx-auto flex max-w-4xl items-center gap-3">
        <div
          class="flex h-9 w-9 items-center justify-center rounded-xl border border-white/25 bg-white/15 text-sm font-extrabold text-white backdrop-blur"
        >
          D
        </div>
        <div>
          <p class="text-base font-extrabold leading-tight">{{ t('app_name') }}</p>
          <p class="text-[10px] font-bold uppercase tracking-[0.2em] text-white/60">
            {{ t('link_share') }}
          </p>
        </div>
      </div>
    </header>

    <main class="mx-auto w-full max-w-4xl flex-1 px-4 py-8">
      <!-- Loading -->
      <div v-if="state === 'loading'" class="flex flex-col items-center gap-4 py-16">
        <RefreshCw :size="32" class="animate-spin text-primary-500" />
        <p class="text-slate-500">{{ t('loading') }}</p>
      </div>

      <!-- Error -->
      <div v-else-if="state === 'error'" class="flex flex-col items-center gap-4 py-16">
        <File :size="48" class="text-slate-300 dark:text-slate-600" />
        <p class="text-lg font-medium text-slate-500">{{ errorMsg || t('share.not_found') }}</p>
      </div>

      <!-- Password required -->
      <div v-else-if="state === 'password'" class="mx-auto max-w-sm py-16">
        <div class="app-card p-8">
          <div class="mb-6 text-center">
            <Lock :size="32" class="mx-auto mb-3 text-amber-500" />
            <h2 class="text-xl font-bold">{{ t('protected_content') }}</h2>
            <p class="mt-1 text-sm text-slate-500">{{ t('access_code') }}</p>
          </div>
          <form @submit.prevent="handleVerifyPassword">
            <input
              v-model="password"
              type="password"
              :placeholder="t('password')"
              class="mb-3 w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
            />
            <p v-if="passwordError" class="mb-3 text-sm text-red-500">{{ passwordError }}</p>
            <button
              type="submit"
              :disabled="passwordLoading || !password"
              class="w-full rounded-lg bg-primary-600 px-4 py-2.5 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
            >
              {{ passwordLoading ? t('loading') : t('access_system') }}
            </button>
          </form>
        </div>
      </div>

      <!-- Single file share -->
      <div v-else-if="state === 'file' && fileMeta" class="py-8">
        <div class="app-card p-8">
          <div class="flex flex-col items-center gap-4">
            <File :size="48" class="text-primary-500" />
            <h2 class="text-xl font-bold">{{ fileMeta.filename }}</h2>
            <p v-if="fileMeta.size" class="text-sm text-slate-500">
              {{ formatBytes(fileMeta.size) }}
            </p>

            <!-- Preview (nếu hỗ trợ) -->
            <div v-if="previewKind && showPreview" class="mt-4 w-full">
              <img
                v-if="previewKind === 'image'"
                :src="shareStreamUrl(token)"
                :alt="fileMeta.filename"
                class="mx-auto max-h-[70vh] rounded-lg object-contain"
              />
              <video
                v-else-if="previewKind === 'video'"
                :src="shareStreamUrl(token)"
                controls
                class="max-h-[70vh] w-full rounded-lg bg-black"
              />
              <audio
                v-else-if="previewKind === 'audio'"
                :src="shareStreamUrl(token)"
                controls
                class="w-full"
              />
              <iframe
                v-else-if="previewKind === 'pdf'"
                :src="shareStreamUrl(token)"
                class="h-[70vh] w-full rounded-lg border border-slate-200 dark:border-slate-700"
              />
              <template v-else-if="previewKind === 'office' || previewKind === 'text'">
                <div v-if="officeLoading" class="py-10 text-center text-sm text-slate-400">
                  {{ t('loading') }}
                </div>
                <div
                  v-else-if="officeError"
                  class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20"
                >
                  {{ t('media.unsupported') }}
                </div>
                <component
                  :is="officeComponent"
                  v-else-if="officeComponent"
                  :src="officeBlobUrl"
                  class="max-h-[70vh] w-full overflow-auto rounded-lg"
                />
                <pre
                  v-else-if="textContent"
                  class="max-h-[70vh] w-full overflow-auto rounded-lg bg-slate-50 p-4 text-left text-xs dark:bg-slate-900"
                  >{{ textContent }}</pre
                >
              </template>
            </div>

            <div class="flex gap-3">
              <button
                v-if="previewKind && !showPreview"
                class="flex items-center gap-2 rounded-lg bg-slate-100 px-5 py-2.5 text-sm font-medium hover:bg-slate-200 dark:bg-slate-700 dark:hover:bg-slate-600"
                @click="openPreview"
              >
                <Play :size="16" />
                {{ t('play') }}
              </button>
              <a
                :href="shareDownloadUrl(token)"
                class="flex items-center gap-2 rounded-lg bg-primary-600 px-6 py-2.5 text-sm font-semibold text-white hover:bg-primary-700"
              >
                <Download :size="18" />
                {{ t('download') }}
              </a>
            </div>
          </div>
        </div>
      </div>

      <!-- Folder share -->
      <div v-else-if="state === 'folder'">
        <!-- Breadcrumb -->
        <div class="mb-4 flex items-center gap-1 text-sm">
          <button
            class="rounded px-2 py-1 font-medium hover:bg-slate-100 dark:hover:bg-slate-700"
            :class="currentPath === '/' ? 'text-slate-800 dark:text-white' : 'text-slate-500'"
            @click="navigateFolder('/')"
          >
            <FolderOpen :size="16" class="mr-1 inline" />
            {{ folderName || t('files.my_files') }}
          </button>
          <template v-for="seg in breadcrumbSegments" :key="seg.path">
            <span class="text-slate-300">/</span>
            <button
              class="rounded px-2 py-1 font-medium hover:bg-slate-100 dark:hover:bg-slate-700"
              :class="seg.isLast ? 'text-slate-800 dark:text-white' : 'text-slate-500'"
              @click="navigateFolder(seg.path)"
            >
              {{ seg.name }}
            </button>
          </template>
        </div>

        <!-- Download folder button -->
        <div class="mb-4 flex items-center justify-between">
          <p class="text-sm text-slate-500">
            {{ folderFiles.length }} {{ t('files.name').toLowerCase() }} ·
            {{ formatBytes(totalSize) }}
          </p>
          <a
            :href="shareFolderDownloadUrl(token, currentPath === '/' ? '' : currentPath)"
            class="flex items-center gap-1.5 rounded-lg border border-slate-300 px-3 py-1.5 text-sm font-medium hover:bg-slate-50 dark:border-slate-600 dark:hover:bg-slate-700"
          >
            <Download :size="14" />
            {{ t('download_folder') }}
          </a>
        </div>

        <!-- File list -->
        <div v-if="folderFiles.length === 0" class="py-12 text-center">
          <FolderOpen :size="48" class="mx-auto text-slate-300 dark:text-slate-600" />
          <p class="mt-3 text-slate-400">{{ t('files.empty') }}</p>
        </div>

        <div v-else class="app-card overflow-hidden">
          <div
            v-for="file in folderFiles"
            :key="file.id"
            class="flex cursor-pointer items-center gap-3 border-b border-slate-100 px-4 py-3 transition-colors last:border-b-0 hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-700/50"
            @dblclick="handleFileDblClick(file)"
            @click="file.is_folder ? handleFileDblClick(file) : undefined"
          >
            <div class="flex h-9 w-9 shrink-0 items-center justify-center">
              <img
                v-if="file.has_thumb"
                :src="shareFileThumbUrl(token, file.id)"
                class="h-9 w-9 rounded-xl object-cover ring-1 ring-black/5"
                loading="lazy"
              />
              <FileIcon
                v-else
                :folder="file.is_folder"
                :mime="file.mime_type"
                :filename="file.filename"
                size="sm"
              />
            </div>
            <div class="min-w-0 flex-1">
              <p class="truncate text-sm font-medium">{{ file.filename }}</p>
              <p class="text-xs text-slate-400">
                {{ file.is_folder ? t('files.folder') : formatBytes(file.size) }}
              </p>
            </div>
            <div class="flex items-center gap-1">
              <a
                v-if="!file.is_folder && isPreviewable(file.mime_type, file.filename)"
                :href="shareFileStreamUrl(token, file.id)"
                target="_blank"
                class="shrink-0 rounded-md p-1.5 text-slate-400 hover:bg-slate-100 hover:text-primary-500 dark:hover:bg-slate-700"
                @click.stop
              >
                <Play :size="14" />
              </a>
              <a
                v-if="!file.is_folder"
                :href="shareFileDownloadUrl(token, file.id)"
                class="shrink-0 rounded-md p-1.5 text-slate-400 hover:bg-slate-100 hover:text-primary-500 dark:hover:bg-slate-700"
                @click.stop
              >
                <Download :size="14" />
              </a>
            </div>
          </div>
        </div>
      </div>
    </main>
  </div>
</template>
