<script setup lang="ts">
/**
 * FilesView — the main Drive workspace.
 * Hero + quick actions + breadcrumb/search + list/grid + storage rail.
 */
import { ref, computed, watch, inject, onMounted, onUnmounted, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  FolderOpen,
  FolderPlus,
  FolderUp,
  Globe2,
  Cloud,
  LayoutGrid,
  RefreshCw,
  Upload,
} from '@lucide/vue'
import {
  useFilesQuery,
  useCreateFolder,
  useRenameFile,
  useDeleteFiles,
} from '../composables/useFilesQuery'
import { useFileSelection } from '../composables/useFileSelection'
import { useFileSearch } from '../composables/useFileSearch'
import { fromFileList } from '@/features/upload/utils/relativePath'
import { downloadUrl } from '../api/filesApi'
import { useUploadQueue } from '@/features/upload/composables/useUploadQueue'
import type { FileItem } from '@/shared/types'
import { isPreviewable } from '@/features/media/utils/fileType'

import FileBreadcrumb from '../components/FileBreadcrumb.vue'
import FileToolbar from '../components/FileToolbar.vue'
import FileTable from '../components/FileTable.vue'
import FileGrid from '../components/FileGrid.vue'
import CreateFolderDialog from '../components/CreateFolderDialog.vue'
import RenameDialog from '../components/RenameDialog.vue'
import ConfirmDeleteDialog from '../components/ConfirmDeleteDialog.vue'
import ShareDialog from '@/features/share/components/ShareDialog.vue'
import FilePreviewModal from '@/features/media/components/FilePreviewModal.vue'

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()

// ──────────────────────────────────────────────
// Path (route query)
// ──────────────────────────────────────────────
const currentPath = computed({
  get: () => (route.query.path as string) || '/',
  set: (val: string) => {
    router.replace({ query: { ...route.query, path: val || undefined } })
  },
})

/**
 * Chống "mở 2 cấp trong 1 cú bấm nhanh".
 *
 * Vì sao cần: sau khi mở folder, danh sách mới hiện ra gần như tức thì và các mục
 * con nằm ĐÚNG toạ độ của mục vừa bấm. Người dùng bấm nhanh 2 lần (hoặc double-click
 * hụt nhịp) thì cú thứ hai — vốn nhắm folder NGOÀI — rơi trúng folder CON ở cùng chỗ
 * và mở luôn cấp 2. Hiện tượng: "tự dưng vào thẳng 2 folder".
 *
 * Cách chặn: ghi nhớ cú bấm đã mở folder và toạ độ của nó. Nếu cú bấm kế tiếp tới
 * trong 500 ms VÀ ở gần như cùng toạ độ, coi đó là cú bấm dư và bỏ qua. Chỉ chặn
 * đúng trường hợp trùng toạ độ, nên người dùng cố ý bấm folder con ở chỗ KHÁC vẫn
 * mở được ngay.
 */
let lastNavAt = 0
const NAV_GUARD_MS = 500
const NAV_GUARD_SLOP_PX = 12 // cùng "chỗ" = lệch dưới 12 px
let lastNavPoint = { x: -1, y: -1 }

function navigateTo(path: string, from?: { x: number; y: number }) {
  if (path === currentPath.value) return // đã ở đó rồi thì không làm gì
  lastNavAt = Date.now()
  lastNavPoint = from ?? { x: -1, y: -1 }
  currentPath.value = path
}

/**
 * Cú bấm này có phải "dư" do vừa đổi thư mục không?
 * Có toạ độ thì so toạ độ; không có (bàn phím, menu) thì chỉ so thời gian.
 */
function isStrayOpen(at?: { x: number; y: number }): boolean {
  if (Date.now() - lastNavAt > NAV_GUARD_MS) return false
  if (!at) return true
  const dx = Math.abs(at.x - lastNavPoint.x)
  const dy = Math.abs(at.y - lastNavPoint.y)
  return dx <= NAV_GUARD_SLOP_PX && dy <= NAV_GUARD_SLOP_PX
}

// ──────────────────────────────────────────────
// Data
// ──────────────────────────────────────────────
const { files, storageUsed, isLoading, error, refetch } = useFilesQuery(currentPath)

const searchQuery = ref('')

// Tìm kiếm TOÀN BỘ ổ qua backend. Trước đây chỉ lọc `files.value` (thư mục đang
// mở) nên với hàng chục nghìn file thì gần như không tìm được gì.
const search = useFileSearch(searchQuery, currentPath)

// Khi đang tìm: hiện kết quả toàn ổ. Khi không: hiện nội dung thư mục hiện tại.
const visibleFiles = computed(() =>
  search.isActive.value ? search.results.value : files.value,
)

// ──────────────────────────────────────────────
// View mode (persisted)
// ──────────────────────────────────────────────
const viewMode = ref<'list' | 'grid'>(
  (localStorage.getItem('fileViewMode') as 'list' | 'grid') || 'list',
)
watch(viewMode, (v) => localStorage.setItem('fileViewMode', v))

// ──────────────────────────────────────────────
// Selection
// ──────────────────────────────────────────────
// Thứ tự người dùng NHÌN THẤY (đã sort trong FileTable). Shift+click dựa vào đây;
// dùng `files.value` (chưa sort) sẽ chọn lệch mục.
const displayedFiles = ref<FileItem[]>([])
const selection = useFileSelection(() =>
  displayedFiles.value.length ? displayedFiles.value : visibleFiles.value,
)

watch(currentPath, () => {
  selection.clearSelection()
  searchQuery.value = ''
})

// ──────────────────────────────────────────────
// Dialogs
// ──────────────────────────────────────────────
const showCreateFolder = ref(false)
const showRename = ref(false)
const renameFile = ref<FileItem | null>(null)
const showDeleteConfirm = ref(false)
const deleteTarget = ref<FileItem[]>([])

const createFolderMut = useCreateFolder(currentPath)
const renameMut = useRenameFile(currentPath)
const deleteMut = useDeleteFiles(currentPath)

function handleCreateFolder(name: string) {
  createFolderMut.mutate(
    { name },
    {
      onSuccess: () => {
        showCreateFolder.value = false
      },
    },
  )
}

function handleOpenRename(file: FileItem) {
  renameFile.value = file
  showRename.value = true
}

function handleRename(newName: string) {
  if (!renameFile.value) return
  renameMut.mutate(
    { id: renameFile.value.id, newName },
    {
      onSuccess: () => {
        showRename.value = false
        renameFile.value = null
      },
    },
  )
}

function handleDeleteSingle(file: FileItem) {
  deleteTarget.value = [file]
  showDeleteConfirm.value = true
}

function handleDeleteSelected() {
  deleteTarget.value = selection.getSelectedFiles()
  showDeleteConfirm.value = true
}

function confirmDelete() {
  const ids = deleteTarget.value.map((f) => f.id)
  deleteMut.mutate(ids, {
    onSuccess: () => {
      showDeleteConfirm.value = false
      deleteTarget.value = []
      selection.clearSelection()
    },
  })
}

function handleDblClick(file: FileItem, e?: MouseEvent) {
  if (file.is_folder) {
    // Bỏ qua cú bấm "dư" đến ngay sau khi vừa đổi thư mục ở cùng toạ độ.
    if (isStrayOpen(e ? { x: e.clientX, y: e.clientY } : undefined)) return
    const newPath =
      currentPath.value === '/' ? `/${file.filename}` : `${currentPath.value}/${file.filename}`
    navigateTo(newPath, e ? { x: e.clientX, y: e.clientY } : undefined)
  } else if (isPreviewable(file.mime_type, file.filename)) {
    previewFile.value = file
    showPreview.value = true
  }
}

/** Chọn tất cả mục đang thấy (đã áp dụng tìm kiếm). */
function handleSelectAll() {
  selection.selectAll()
}

/**
 * Click vùng trống trong khung danh sách -> bỏ chọn tất cả (giống Google Drive).
 * Chỉ bỏ khi chính target là khung, không phải con của một dòng/tile.
 */
function handleBlankClick(e: MouseEvent) {
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  if (e.target === el) selection.clearSelection()
}

/**
 * Phím tắt toàn cục trên trang file: Ctrl/Cmd+A chọn hết, Esc bỏ chọn.
 * Bỏ qua khi đang gõ trong ô nhập để không cướp phím của người dùng.
 */
/**
 * Quick Look — xem nhanh không cần mở file.
 *
 * Nguồn dữ liệu là danh sách ĐANG HIỂN THỊ (đã sort, đã lọc theo tìm kiếm), vì đó
 * là thứ người dùng đang nhìn thấy. `selection.cursorId` là mục đang được chọn
 * gần nhất, giữ lại sau khi bỏ chọn nên Space vẫn biết phải mở file nào.
 */
const quickLook = {
  /** Mở preview cho mục đang trỏ tới (chọn 1 mục, hoặc mục cursor). */
  current() {
    const list = previewCandidates()
    if (list.length === 0) return
    const target =
      list.find((f) => f.id === selection.cursorId.value) ??
      (selection.selectedCount.value === 1 ? list.find((f) => selection.selectedIds.value.has(f.id)) : undefined) ??
      list[0]
    quickLook.show(target)
  },
  /** Đóng hoặc chuyển sang file kế/trước khi đang mở. */
  step(dir: 1 | -1) {
    const list = previewCandidates()
    if (list.length === 0) return
    const idx = list.findIndex((f) => f.id === previewFile.value?.id)
    const next = list[(idx + dir + list.length) % list.length]
    if (next) quickLook.show(next)
  },
  /** Di chuyển con trỏ giữa các mục mà không mở preview. */
  move(dir: 1 | -1) {
    const all = visibleFiles.value
    if (all.length === 0) return
    const idx = all.findIndex((f) => f.id === selection.cursorId.value)
    const nextIdx = idx === -1 ? 0 : Math.min(all.length - 1, Math.max(0, idx + dir))
    const next = all[nextIdx]
    if (!next) return
    selection.clearSelection()
    selection.selectOnly(next.id)
  },
  show(file: FileItem | undefined) {
    if (!file) return
    if (file.is_folder) {
      // Thư mục thì "xem nhanh" là đi vào, giống hành vi click tên.
      // Quick Look không có toạ độ -> chỉ so thời gian.
      if (isStrayOpen()) return
      const newPath =
        currentPath.value === '/' ? `/${file.filename}` : `${currentPath.value}/${file.filename}`
      navigateTo(newPath)
      return
    }
    previewFile.value = file
    showPreview.value = true
  },
  /** Enter khi đang xem nhanh = mở thư mục / tải file như bình thường. */
  openCurrent() {
    if (previewFile.value) handleDblClick(previewFile.value)
  },
}

/** Chỉ những file MỞ ĐƯỢC bằng viewer, theo đúng thứ tự người dùng thấy. */
function previewCandidates(): FileItem[] {
  return visibleFiles.value.filter((f) => !f.is_folder && isPreviewable(f.mime_type, f.filename))
}

function onKeydown(e: KeyboardEvent) {
  const target = e.target as HTMLElement | null
  const tag = target?.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || target?.isContentEditable) return

  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
    e.preventDefault()
    selection.selectAll()
    return
  }
  if (e.key === 'Escape') {
    // Đang xem nhanh thì Esc đóng preview trước, không bỏ chọn.
    if (showPreview.value) {
      showPreview.value = false
      return
    }
    selection.clearSelection()
    return
  }
  // Space = Quick Look (giống Finder / Google Drive).
  // preventDefault để trang không cuộn xuống.
  if (e.key === ' ' || e.code === 'Space') {
    e.preventDefault()
    quickLook.current()
    return
  }
  // Mũi tên lên/xuống: di chuyển giữa các mục khi KHÔNG mở preview.
  if (!showPreview.value && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
    e.preventDefault()
    quickLook.move(e.key === 'ArrowDown' ? 1 : -1)
    return
  }
  // Khi đang xem nhanh, mũi tên chuyển file kế/trước.
  if (showPreview.value && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
    e.preventDefault()
    quickLook.step(e.key === 'ArrowDown' ? 1 : -1)
    return
  }
  if (showPreview.value && e.key === 'Enter') {
    e.preventDefault()
    quickLook.openCurrent()
  }
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onUnmounted(() => window.removeEventListener('keydown', onKeydown))

// ──────────────────────────────────────────────
// Preview / download / share
// ──────────────────────────────────────────────
const showPreview = ref(false)
const previewFile = ref<FileItem | null>(null)

function handleDownload(file: FileItem) {
  if (file.is_folder) {
    // Folder tải về dưới dạng ZIP qua endpoint stream riêng.
    window.open(`/download/folder/${file.id}`, '_blank')
  } else {
    window.open(downloadUrl(file.id), '_blank')
  }
}

/** Đang nén/tải ZIP nhiều mục — để nút hiện trạng thái thay vì trông như bị treo. */
const isZipping = ref(false)

/**
 * Tải nhiều mục dưới dạng ZIP.
 *
 * Dùng POST từ <form> ẩn thay vì fetch + blob(): blob() phải giữ TOÀN BỘ file ZIP
 * trong RAM trình duyệt trước khi lưu, chọn vài GB là treo tab. Form POST để trình
 * duyệt tải streaming thẳng ra đĩa, giống cách Google Drive trả link tải.
 *
 * Form nhắm vào <iframe> ẩn: nếu submit thẳng, trình duyệt điều hướng cả trang sang
 * URL tải và DOM bị thay thế ngay — trạng thái "đang nén" không kịp hiện.
 */
function handleDownloadSelected() {
  const selected = selection.getSelectedFiles()
  if (selected.length === 0) return
  // Một file lẻ (không phải folder): tải thẳng, không nén — giống Google Drive.
  if (selected.length === 1 && !selected[0]!.is_folder) {
    window.open(downloadUrl(selected[0]!.id), '_blank')
    return
  }
  if (isZipping.value) return

  isZipping.value = true

  const frameName = 'zip-download-frame'
  let frame = document.querySelector<HTMLIFrameElement>(`iframe[name="${frameName}"]`)
  if (!frame) {
    frame = document.createElement('iframe')
    frame.name = frameName
    frame.style.display = 'none'
    document.body.appendChild(frame)
  }

  const form = document.createElement('form')
  form.method = 'POST'
  form.action = '/download/bulk'
  form.target = frameName
  form.style.display = 'none'

  const input = document.createElement('input')
  input.type = 'hidden'
  input.name = 'ids'
  input.value = selected.map((f) => f.id).join(',')

  form.appendChild(input)
  document.body.appendChild(form)

  // Nhường một frame để Vue vẽ trạng thái trước khi trình duyệt bận tải.
  window.requestAnimationFrame(() => {
    form.submit()
  })

  // Không có sự kiện "tải xong" cho form-submit, nên tắt trạng thái sau một khoảng
  // đủ dài để thấy phản hồi và không bấm lại (không còn cách báo chính xác hơn).
  window.setTimeout(() => {
    isZipping.value = false
    form.remove()
  }, 5000)
}

const showShareDialog = ref(false)
const shareFile = ref<FileItem | null>(null)

function handleShare(file: FileItem) {
  shareFile.value = file
  showShareDialog.value = true
}

// ──────────────────────────────────────────────
// Upload
// ──────────────────────────────────────────────
const uploadQueue = useUploadQueue()
const panelCollapsed = inject<Ref<boolean>>('uploadPanelCollapsed')
const fileInputRef = ref<HTMLInputElement | null>(null)

// The upload panel is docked to the bottom of the viewport. While it is open
// the panel carries its own "add files" button, so the FAB hides instead of
// floating on top of it — one entry point at a time, never overlapping.
const showFab = computed(() => {
  const hasTasks = uploadQueue.taskList.value.length > 0
  const panelOpen = panelCollapsed ? panelCollapsed.value === false : false
  return !(hasTasks && panelOpen)
})

function openFilePicker() {
  fileInputRef.value?.click()
}

const folderInputRef = ref<HTMLInputElement | null>(null)

function openFolderPicker() {
  folderInputRef.value?.click()
}

function handleFileInputChange(e: Event) {
  const input = e.target as HTMLInputElement
  if (!input.files?.length) return
  const picked = Array.from(input.files)
  uploadQueue.enqueueFiles(picked, currentPath.value)
  if (panelCollapsed) panelCollapsed.value = false
  input.value = ''
}

function handleFolderInputChange(e: Event) {
  const input = e.target as HTMLInputElement
  if (!input.files?.length) return
  // webkitRelativePath giữ cấu trúc thư mục -> tạo cây con rồi mới upload.
  const entries = fromFileList(input.files)
  uploadQueue.enqueueFiles(entries, currentPath.value, { createDirs: true })
  if (panelCollapsed) panelCollapsed.value = false
  input.value = ''
}

function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}

// Drop overlay reads the active folder from window
onMounted(() => {
  ;(window as unknown as Record<string, unknown>).__currentPath = currentPath.value
})
watch(currentPath, (p) => {
  ;(window as unknown as Record<string, unknown>).__currentPath = p
})
onUnmounted(() => {
  delete (window as unknown as Record<string, unknown>).__currentPath
})
</script>

<template>
  <div class="relative flex h-full min-w-0 w-full flex-col gap-4 overflow-hidden p-4 md:p-6">
    <!-- Header phẳng kiểu Google Drive: tiêu đề + hành động, không banner -->
    <header class="flex shrink-0 flex-wrap items-center gap-2">
      <div class="flex min-w-0 items-start gap-3">
        <!-- Ô icon màu, đồng bộ với PageHero của các trang khác -->
        <span
          class="grid size-10 shrink-0 place-items-center rounded-xl bg-primary-50 text-primary-600 ring-1 ring-primary-100 dark:bg-primary-500/15 dark:text-primary-300 dark:ring-primary-500/25"
        >
          <FolderOpen :size="19" :stroke-width="2" />
        </span>

        <div class="min-w-0">
          <h1
            class="truncate text-[22px] font-semibold leading-7 tracking-[-0.01em] text-slate-900 dark:text-white"
          >
            {{ t('files.my_files') }}
          </h1>
          <p class="mt-0.5 text-xs leading-5 text-slate-500 dark:text-slate-400">
            {{ files.length }} {{ t('items_suffix') }}
            <span class="mx-1.5 text-slate-300">·</span>
            {{ formatBytes(storageUsed) }}
            <template v-if="search.isActive.value">
              <span class="mx-1.5 text-slate-300">·</span>
              {{ search.total.value }} {{ t('search.results_suffix') }}
            </template>
          </p>
        </div>
      </div>

      <div class="ml-auto flex items-center gap-2">
        <button type="button" class="flex min-h-11 min-w-11 items-center justify-center gap-1.5 rounded-full px-2 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 sm:px-3 dark:text-slate-300 dark:hover:bg-white/10" :title="locale.startsWith('vi') ? 'Nhập từ Google Drive' : 'Import from Google Drive'" :aria-label="locale.startsWith('vi') ? 'Nhập từ Google Drive' : 'Import from Google Drive'" @click="router.push({ name: 'remote', query: { tab: 'gdrive', path: currentPath } })"><Cloud :size="16" /><span class="hidden xl:inline">{{ locale.startsWith('vi') ? 'Nhập từ Google Drive' : 'Import from Google Drive' }}</span></button>
        <button
          type="button"
          class="flex min-h-11 min-w-11 items-center justify-center gap-1.5 rounded-full px-2 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 sm:px-3 dark:text-slate-300 dark:hover:bg-white/10"
          :title="t('nav.remote_upload')"
          :aria-label="t('nav.remote_upload')"
          @click="router.push({ name: 'remote', query: { path: currentPath } })"
        >
          <Globe2 :size="16" />
          <span class="hidden md:inline">{{ t('nav.remote_upload') }}</span>
        </button>
        <button
          type="button"
          class="flex min-h-11 min-w-11 items-center justify-center gap-1.5 rounded-full px-2 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 sm:px-3 dark:text-slate-300 dark:hover:bg-white/10"
          :title="t('files.new_folder')"
          :aria-label="t('files.new_folder')"
          @click="showCreateFolder = true"
        >
          <FolderPlus :size="16" />
          <span class="hidden md:inline">{{ t('files.new_folder') }}</span>
        </button>
      </div>
    </header>

    <!-- Nút Upload nổi (FAB) kiểu Google Drive -->
    <!-- Nút Upload nổi (FAB) — absolute trong vùng danh sách để không đè footer -->
    <div v-if="showFab" class="fab-upload fixed right-8 z-50 flex items-center gap-2">
      <!-- Upload thư mục: giữ nguyên cấu trúc cây con (webkitdirectory) -->
      <button
        class="flex h-12 items-center gap-1.5 rounded-full bg-white px-3 text-sm font-semibold text-primary-600 shadow-[0_6px_20px_rgba(26,115,232,0.25)] ring-1 ring-primary-100 transition hover:bg-primary-50 active:scale-95 sm:h-auto sm:px-4 sm:py-3.5 dark:bg-slate-800 dark:text-primary-300 dark:ring-white/10 dark:hover:bg-slate-700"
        :aria-label="t('upload.folder_action')"
        :title="t('upload.folder_action')"
        @click="openFolderPicker"
      >
        <FolderUp :size="18" />
        <span class="hidden sm:inline">{{ t('upload.folder_action') }}</span>
      </button>
      <button
        class="flex h-12 items-center gap-2 rounded-full bg-primary-600 px-4 text-sm font-semibold text-white shadow-[0_6px_20px_rgba(26,115,232,0.4)] transition hover:bg-primary-700 hover:shadow-[0_8px_26px_rgba(26,115,232,0.5)] active:scale-95 sm:h-auto sm:px-5 sm:py-3.5"
        :aria-label="t('upload.action')"
        @click="openFilePicker"
      >
        <Upload :size="18" />
        {{ t('upload.action') }}
      </button>
    </div>

    <input ref="fileInputRef" type="file" multiple class="hidden" @change="handleFileInputChange" />
    <input
      ref="folderInputRef"
      type="file"
      multiple
      webkitdirectory
      directory
      class="hidden"
      @change="handleFolderInputChange"
    />

    <!-- Workspace -->
    <div class="flex min-h-0 flex-1">
      <section class="app-card flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <!-- Header -->
        <div class="flex flex-col gap-2.5 border-b border-slate-100 p-3 dark:border-white/10">
          <div class="flex items-center gap-2">
            <FileBreadcrumb :current-path="currentPath" @navigate="navigateTo" />
            <button
              class="icon-btn ml-auto !h-11 !w-11 sm:!h-8 sm:!w-8"
              :title="t('refresh')"
              @click="refetch()"
            >
              <RefreshCw :size="15" :class="isLoading ? 'animate-spin' : ''" />
            </button>
          </div>
          <FileToolbar
            :view-mode="viewMode"
            :selected-count="selection.selectedCount.value"
            :search="searchQuery"
            :total-count="visibleFiles.length"
            :is-zipping="isZipping"
            @update:view-mode="viewMode = $event"
            @update:search="searchQuery = $event"
            @download-selected="handleDownloadSelected"
            @delete-selected="handleDeleteSelected"
            @clear-selection="selection.clearSelection()"
            @select-all="handleSelectAll"
          />
        </div>

        <!-- Error -->
        <div v-if="error" class="flex flex-1 flex-col items-center justify-center gap-3 p-6">
          <div class="flex h-14 w-14 items-center justify-center rounded-2xl bg-rose-50 text-rose-500 dark:bg-rose-500/10">
            <RefreshCw :size="24" />
          </div>
          <p class="text-sm font-bold text-rose-500">{{ t('error.load_failed') }}</p>
          <button class="btn-primary !py-2" @click="refetch()">
            <RefreshCw :size="15" />
            {{ t('error.retry') }}
          </button>
        </div>

        <!-- Empty -->
        <div
          v-else-if="!isLoading && !search.isSearching.value && visibleFiles.length === 0"
          class="flex flex-1 flex-col items-center justify-center gap-3 p-6"
        >
          <div
            class="flex h-20 w-20 items-center justify-center rounded-3xl bg-linear-to-br from-primary-50 to-primary-50 text-primary-400 dark:from-primary-500/10 dark:to-primary-500/5 dark:text-primary-300"
          >
            <component :is="search.isActive.value ? LayoutGrid : FolderOpen" :size="36" :stroke-width="1.6" />
          </div>
          <p class="text-base font-extrabold text-slate-500 dark:text-slate-400">
            <template v-if="search.isSearching.value">{{ t('search.searching') }}</template>
            <template v-else-if="search.isActive.value">{{ `${t('no_results')} “${searchQuery}”` }}</template>
            <template v-else>{{ t('files.empty') }}</template>
          </p>
          <div v-if="!searchQuery" class="mt-1 flex gap-2">
            <button class="btn-outline !py-2" @click="showCreateFolder = true">
              <FolderPlus :size="15" />
              {{ t('files.new_folder') }}
            </button>
            <button class="btn-primary !py-2" @click="openFilePicker">
              <Upload :size="15" />
              {{ t('upload.action') }}
            </button>
          </div>
          <button
            v-else-if="search.isActive.value"
            class="btn-ghost !py-2 text-sm"
            @click="searchQuery = ''"
          >
            {{ t('clear_search') }}
          </button>
        </div>

        <!-- Content -->
        <div
          v-else
          class="no-scrollbar min-h-0 flex-1 overflow-auto p-3"
          :class="showFab ? 'pb-24' : 'pb-[calc(5rem_+_min(45vh,380px))] sm:pb-24'"
          @click="handleBlankClick"
        >
          <FileTable
            v-if="viewMode === 'list'"
            :files="visibleFiles"
            :selected-ids="selection.selectedIds.value"
            :is-loading="isLoading"
            :show-path="search.isActive.value"
            @sorted="displayedFiles = $event"
            @quicklook="quickLook.show($event)"
            @click="selection.handleClick"
            @toggle="selection.toggle"
            @open="handleDblClick"
            @dblclick="handleDblClick"
            @context-menu="(f, e) => selection.handleClick(f, e)"
            @rename="handleOpenRename"
            @delete="handleDeleteSingle"
            @download="handleDownload"
            @share="handleShare"
          />
          <FileGrid
            v-else
            :files="visibleFiles"
            :selected-ids="selection.selectedIds.value"
            :is-loading="isLoading"
            @click="selection.handleClick"
            @toggle="selection.toggle"
            @open="handleDblClick"
            @dblclick="handleDblClick"
            @context-menu="(f, e) => selection.handleClick(f, e)"
            @download="handleDownload"
            @share="handleShare"
          />
        </div>

        <!-- Footer -->
        <div
          class="flex shrink-0 items-center justify-between border-t border-slate-100 px-4 py-2.5 pr-32 text-[11px] font-semibold text-slate-500 sm:pr-36 dark:border-white/10 dark:text-slate-400"
        >
          <span>{{ visibleFiles.length }} {{ t('items_suffix') }}</span>
          <span v-if="selection.selectedCount.value > 0" class="text-primary-500 dark:text-primary-300">
            {{ t('files.n_selected', { n: selection.selectedCount.value }) }}
          </span>
          <span v-else class="hidden sm:inline">{{ t('status_online') }}</span>
        </div>
      </section>

    </div>

    <!-- Dialogs -->
    <CreateFolderDialog
      :open="showCreateFolder"
      @close="showCreateFolder = false"
      @create="handleCreateFolder"
    />
    <RenameDialog
      :open="showRename"
      :current-name="renameFile?.filename ?? ''"
      @close="showRename = false"
      @rename="handleRename"
    />
    <ConfirmDeleteDialog
      :open="showDeleteConfirm"
      :item-name="deleteTarget[0]?.filename ?? ''"
      :item-count="deleteTarget.length"
      @close="showDeleteConfirm = false"
      @confirm="confirmDelete"
    />
    <ShareDialog :open="showShareDialog" :file="shareFile" @close="showShareDialog = false" />
    <FilePreviewModal
      :open="showPreview"
      :file="previewFile"
      :file-list="visibleFiles.filter((f) => !f.is_folder && isPreviewable(f.mime_type, f.filename))"
      :subtitle-list="visibleFiles.filter((f) => !f.is_folder)"
      @close="showPreview = false"
      @navigate="previewFile = $event"
    />
  </div>
</template>
