<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { isPreviewable } from '@/features/media/utils/fileType'
import {
  ArrowDown,
  ArrowUp,
  Check,
  Download,
  ExternalLink,
  Eye,
  MoreVertical,
  Pencil,
  Share2,
  Trash2,
} from '@lucide/vue'
import type { FileItem } from '@/shared/types'
import { thumbUrl } from '../api/filesApi'
import FileIcon from '@/shared/components/FileIcon.vue'
import { kindOf } from '@/shared/utils/fileKind'

const props = defineProps<{
  files: FileItem[]
  selectedIds: Set<number>
  isLoading: boolean
  /** Hiện đường dẫn dưới tên file — dùng khi kết quả đến từ tìm kiếm toàn ổ. */
  showPath?: boolean
}>()

const emit = defineEmits<{
  click: [file: FileItem, event: MouseEvent]
  dblclick: [file: FileItem, event?: MouseEvent]
  /** Click vào tên/icon/thumbnail -> mở file (giống Google Drive). */
  open: [file: FileItem]
  /** Tích/bỏ tích checkbox — chọn nhiều không cần giữ Ctrl. */
  toggle: [file: FileItem]
  contextMenu: [file: FileItem, event: MouseEvent]
  rename: [file: FileItem]
  delete: [file: FileItem]
  download: [file: FileItem]
  share: [file: FileItem]
  /** Xem nhanh (không cần mở viewer đầy đủ) — cũng dùng được trên mobile. */
  quicklook: [file: FileItem]
  /** Danh sách ĐÃ SẮP XẾP theo đúng thứ tự hiển thị — dùng cho Shift+click range. */
  sorted: [files: FileItem[]]
}>()

const { t, locale } = useI18n()

// ──────────────────────────────────────────────
// Sort
// ──────────────────────────────────────────────
type SortKey = 'filename' | 'size' | 'mime_type' | 'created_at'
const sortKey = ref<SortKey>('filename')
const sortDir = ref<'asc' | 'desc'>('asc')

function toggleSort(key: SortKey) {
  if (sortKey.value === key) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortKey.value = key
    sortDir.value = key === 'created_at' ? 'desc' : 'asc'
  }
}

const sortedFiles = computed(() => {
  const list = [...props.files]
  const dir = sortDir.value === 'asc' ? 1 : -1

  list.sort((a, b) => {
    if (a.is_folder !== b.is_folder) return a.is_folder ? -1 : 1

    switch (sortKey.value) {
      case 'filename':
        return dir * a.filename.localeCompare(b.filename)
      case 'size':
        return dir * (a.size - b.size)
      case 'mime_type':
        return dir * (a.mime_type ?? '').localeCompare(b.mime_type ?? '')
      case 'created_at':
        return dir * (new Date(a.created_at).getTime() - new Date(b.created_at).getTime())
      default:
        return 0
    }
  })

  return list
})

// Báo danh sách đã sắp xếp lên view: Shift+click phải chọn đúng dải người dùng
// đang nhìn thấy, trước đây view dùng `files.value` (chưa sort) nên chọn sai mục.
watch(sortedFiles, (list) => emit('sorted', list), { immediate: true })

// ──────────────────────────────────────────────
// Helpers
// ──────────────────────────────────────────────
function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}

function formatDate(dateStr: string): string {
  return new Date(dateStr).toLocaleDateString(locale.value, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  })
}

function typeLabel(file: FileItem): string {
  if (file.is_folder) return t('files.folder')

  const kind = kindOf(file.mime_type, file.filename)
  const ext = file.filename.split('.').pop()?.toUpperCase() ?? ''
  const label =
    kind === 'image'
      ? t('type_image')
      : kind === 'video'
        ? t('type_video')
        : kind === 'audio'
          ? t('type_audio')
          : ['pdf', 'doc', 'sheet', 'text', 'epub', 'comic'].includes(kind)
            ? t('type_doc')
            : t('type_unknown')

  return ext ? `${label} · ${ext}` : label
}

// ──────────────────────────────────────────────
// Context menu
// ──────────────────────────────────────────────
const contextMenuVisible = ref(false)
const contextMenuFile = ref<FileItem | null>(null)
const contextMenuPos = ref({ x: 0, y: 0 })
const CONTEXT_MENU_WIDTH = 180
const CONTEXT_MENU_HEIGHT = 220
const menuEl = ref<HTMLElement | null>(null)
let opener: HTMLElement | null = null

// ──────────────────────────────────────────────
// Mở / chọn dòng
// ──────────────────────────────────────────────
/**
 * Tap (mobile) hoặc double-click (desktop) vào tên/icon -> mở file/folder.
 * Giống v1: KHÔNG tự viết gesture cảm ứng, dùng `click` của trình duyệt
 * để trình duyệt tự phân biệt "chạm" và "vuốt cuộn" (khi cuộn, browser
 * không bắn click nên không bị chọn nhầm file).
 */
function onRowClick(file: FileItem, e: MouseEvent) {
  // Desktop: click chỉ chọn (Ctrl/Shift multi-select), double-click mới mở
  emit('click', file, e)
}

function onRowDblClick(file: FileItem, e: MouseEvent) {
  emit('dblclick', file, e)
}

/**
 * Click vào TÊN file -> mở (giống Google Drive). Trên mobile cũng vậy, nên không
 * cần phân biệt thiết bị ở đây.
 */
function onNameClick(file: FileItem, e: MouseEvent) {
  // Ctrl/Shift nghĩa là người dùng muốn gộp vùng chọn, không phải mở.
  if (e.ctrlKey || e.metaKey || e.shiftKey) {
    emit('click', file, e)
    return
  }
  e.stopPropagation()
  emit('dblclick', file, e)
}

/**
 * Click vào ICON/THUMBNAIL -> mở, giống vùng tên.
 * Trên desktop trước đây icon chỉ để trang trí; Drive cho mở bằng thumbnail.
 */
function onIconClick(file: FileItem, e: MouseEvent) {
  if (e.ctrlKey || e.metaKey || e.shiftKey) {
    emit('click', file, e)
    return
  }
  e.stopPropagation()
  emit('dblclick', file, e)
}

function openRowMenu(file: FileItem, event: MouseEvent) {
  event.preventDefault()
  event.stopPropagation()
  contextMenuFile.value = file

  const trigger = event.currentTarget as HTMLElement | null
  opener = trigger?.matches('button') ? trigger : trigger?.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]') ?? null
  const triggerRect = trigger?.getBoundingClientRect()
  // Keyboard activation reports 0,0; anchor the menu to the trigger instead.
  const rawX = event.clientX || (triggerRect ? triggerRect.right - CONTEXT_MENU_WIDTH : 0)
  const rawY = event.clientY || (triggerRect ? triggerRect.bottom : 0)
  const maxX = Math.max(8, window.innerWidth - CONTEXT_MENU_WIDTH - 8)
  const maxY = Math.max(8, window.innerHeight - CONTEXT_MENU_HEIGHT - 8)

  contextMenuPos.value = {
    x: Math.min(Math.max(8, rawX), maxX),
    y: Math.min(Math.max(8, rawY), maxY),
  }
  contextMenuVisible.value = true
  void nextTick(() => {
    if (!contextMenuVisible.value || !menuEl.value) return
    const box = menuEl.value.getBoundingClientRect()
    contextMenuPos.value = {
      x: Math.max(8, Math.min(rawX, window.innerWidth - box.width - 8)),
      y: Math.max(8, Math.min(rawY, window.innerHeight - box.height - 8)),
    }
    menuEl.value.querySelector<HTMLButtonElement>('button')?.focus({preventScroll:true})
  })
}

function closeContextMenu() {
  contextMenuVisible.value = false
}

function restoreMenuFocus() {
  closeContextMenu()
  if (opener?.isConnected) opener.focus({preventScroll:true})
}

function onMenuKey(e: KeyboardEvent) {
  if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); restoreMenuFocus(); return }
  if (e.key === 'Tab') { restoreMenuFocus(); return }
  const items = Array.from(menuEl.value?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])
  if (!items.length || !['ArrowDown','ArrowUp','Home','End'].includes(e.key)) return
  e.preventDefault()
  const at = items.indexOf(document.activeElement as HTMLButtonElement)
  const next = e.key === 'Home' ? 0 : e.key === 'End' ? items.length-1 :
    (at + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
  items[next]?.focus()
}

function onContextAction(action: string) {
  if (!contextMenuFile.value) return
  const file = contextMenuFile.value
  restoreMenuFocus()

  switch (action) {
    case 'open':
      emit('dblclick', file, undefined)
      break
    case 'rename':
      emit('rename', file)
      break
    case 'delete':
      emit('delete', file)
      break
    case 'download':
      emit('download', file)
      break
    case 'share':
      emit('share', file)
      break
    case 'quicklook':
      emit('quicklook', file)
      break
  }
}
</script>

<template>
  <div class="min-w-0" @click="closeContextMenu" @contextmenu.prevent>
    <!-- Table header -->
    <div class="flex items-center gap-2 border-b border-slate-100 px-2 pb-2 dark:border-white/10">
      <span class="w-10 shrink-0" />
      <button
        class="flex flex-1 items-center gap-1 text-left table-head hover:text-slate-600 dark:hover:text-slate-300"
        @click="toggleSort('filename')"
      >
        {{ t('files.name') }}
        <ArrowUp v-if="sortKey === 'filename' && sortDir === 'asc'" :size="11" />
        <ArrowDown v-else-if="sortKey === 'filename'" :size="11" />
      </button>
      <button
        class="hidden w-24 shrink-0 items-center justify-end gap-1 table-head hover:text-slate-600 sm:flex dark:hover:text-slate-300"
        @click="toggleSort('size')"
      >
        {{ t('files.size') }}
        <ArrowUp v-if="sortKey === 'size' && sortDir === 'asc'" :size="11" />
        <ArrowDown v-else-if="sortKey === 'size'" :size="11" />
      </button>
      <button
        class="hidden w-36 shrink-0 items-center gap-1 table-head hover:text-slate-600 lg:flex dark:hover:text-slate-300"
        @click="toggleSort('mime_type')"
      >
        {{ t('files.type') }}
        <ArrowUp v-if="sortKey === 'mime_type' && sortDir === 'asc'" :size="11" />
        <ArrowDown v-else-if="sortKey === 'mime_type'" :size="11" />
      </button>
      <button
        class="hidden w-32 shrink-0 items-center gap-1 table-head hover:text-slate-600 md:flex dark:hover:text-slate-300"
        @click="toggleSort('created_at')"
      >
        {{ t('files.modified') }}
        <ArrowUp v-if="sortKey === 'created_at' && sortDir === 'asc'" :size="11" />
        <ArrowDown v-else-if="sortKey === 'created_at'" :size="11" />
      </button>
      <span class="w-9 shrink-0" />
    </div>

    <!-- Loading skeleton -->
    <div v-if="isLoading" class="mt-2 space-y-1">
      <div
        v-for="n in 8"
        :key="n"
        class="h-13 animate-pulse rounded-xl bg-slate-100 dark:bg-white/5"
        style="height: 52px"
      />
    </div>

    <!-- Rows -->
    <div v-else class="mt-1">
      <div
        v-for="file in sortedFiles"
        :key="file.id"
        class="group flex cursor-pointer items-center gap-2 rounded-xl px-2 py-2.5 transition-colors"
        :class="
          selectedIds.has(file.id)
            ? 'bg-primary-50/80 ring-1 ring-inset ring-primary-200 dark:bg-primary-500/10 dark:ring-primary-400/20'
            : 'hover:bg-slate-50 dark:hover:bg-white/[0.04]'
        "
        @click="onRowClick(file, $event)"
        @dblclick="onRowDblClick(file, $event)"
        @contextmenu.prevent="openRowMenu(file, $event)"
      >
        <!-- Checkbox: cách chọn rõ ràng, không cần phím như v1. Luôn hiện
             (không chỉ khi hover) để biết mình đã chọn gì. -->
        <label
          class="flex w-8 shrink-0 cursor-pointer items-center justify-center max-sm:w-11 max-sm:min-h-11"
          @click.stop
          @dblclick.stop
        >
          <input
            type="checkbox"
            class="h-4 w-4 cursor-pointer accent-primary-600 max-sm:h-5 max-sm:w-5"
            :checked="selectedIds.has(file.id)"
            :aria-label="file.filename"
            @change="emit('toggle', file)"
          />
        </label>

        <!-- Icon/thumbnail: click = MỞ (giống Google Drive grid, áp dụng cả list) -->
        <div
          class="flex w-10 shrink-0 justify-center"
          @click="onIconClick(file, $event)"
        >
          <img
            v-if="file.has_thumb && !file.is_folder"
            :src="thumbUrl(file.id)"
            :alt="file.filename"
            class="h-9 w-9 rounded-xl object-cover ring-1 ring-black/5 dark:ring-white/10"
            loading="lazy"
          />
          <FileIcon v-else :folder="file.is_folder" :mime="file.mime_type" :filename="file.filename" />
        </div>

        <!-- Name: 2 dòng trên mobile để phân biệt được hậu tố file.
             Click vào tên = MỞ (giống Google Drive), KHÔNG phải chọn. -->
        <div
          class="flex min-w-0 flex-1 flex-col justify-center"
        >
          <div class="flex min-w-0 items-center gap-1.5">
            <button type="button" :aria-label="file.filename" @click.stop="onNameClick(file, $event)"
              class="min-w-0 text-start max-sm:min-h-11 focus-visible:ring-2 focus-visible:ring-primary-500 text-sm font-bold text-slate-800 line-clamp-2 sm:truncate dark:text-slate-100"
            >
              {{ file.filename }}
            </button>
            <Share2 v-if="file.share_token" :size="12" class="shrink-0 text-primary-400" />
            <span
              v-if="selectedIds.has(file.id)"
              class="flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-primary-600 text-white"
            >
              <Check :size="10" :stroke-width="3" />
            </span>
          </div>
          <!-- Kết quả tìm kiếm toàn ổ: phải cho biết file nằm ở đâu -->
          <span
            v-if="showPath && file.path"
            class="mt-0.5 truncate text-[11px] font-medium text-primary-500 dark:text-primary-400"
            :title="file.path"
          >
            {{ file.path === '/' ? '/' : file.path }}
          </span>
          <!-- Metadata phụ: mobile không có cột Size/Modified nên hiện ở đây -->
          <span class="mt-0.5 text-[11px] font-medium text-slate-400 sm:hidden">
            {{ file.is_folder ? t('files.folder') : formatBytes(file.size) }}
            · {{ formatDate(file.created_at) }}
          </span>
        </div>

        <!-- Size -->
        <span class="hidden w-24 shrink-0 text-right text-xs font-semibold text-slate-500 sm:block dark:text-slate-400">
          {{ file.is_folder ? '—' : formatBytes(file.size) }}
        </span>

        <!-- Type -->
        <span class="hidden w-36 shrink-0 truncate text-xs font-semibold text-slate-500 lg:block dark:text-slate-400">
          {{ typeLabel(file) }}
        </span>

        <!-- Modified -->
        <span class="hidden w-32 shrink-0 text-xs font-semibold text-slate-500 md:block dark:text-slate-400">
          {{ formatDate(file.created_at) }}
        </span>

        <!-- Actions: vùng chạm 44x44 trên mobile -->
        <div class="flex w-9 shrink-0 justify-end max-sm:w-11">
          <button
            class="flex h-7 w-7 items-center justify-center rounded-lg text-slate-400 opacity-0 transition-all hover:bg-slate-200/70 hover:text-slate-700 group-hover:opacity-100 focus-visible:opacity-100 max-lg:opacity-100 max-sm:h-11 max-sm:w-11 dark:hover:bg-white/10 dark:hover:text-white"
            aria-haspopup="menu" :aria-expanded="contextMenuVisible && contextMenuFile?.id === file.id"
            :title="t('actions')"
            :aria-label="t('actions')"
            @click.stop="openRowMenu(file, $event)"
          >
            <MoreVertical :size="15" class="max-sm:h-5 max-sm:w-5" />
          </button>
        </div>
      </div>
    </div>

    <!-- Context menu -->
    <Teleport to="body">
      <div
        v-if="contextMenuVisible" ref="menuEl" role="menu" :aria-label="t('actions')" @keydown="onMenuKey"
        class="fixed z-50 min-w-[180px] max-w-[calc(100vw-1rem)] max-h-[calc(100dvh-1rem)] overflow-y-auto rounded-2xl border border-slate-200 bg-white p-1.5 shadow-2xl dark:border-white/10 dark:bg-slate-900"
        :style="{ left: `${contextMenuPos.x}px`, top: `${contextMenuPos.y}px` }"
        @click.stop
      >
        <button
          v-if="contextMenuFile?.is_folder"
          role="menuitem" tabindex="-1" class="flex w-full min-h-11 items-center gap-2.5 rounded-xl px-3 py-2 text-sm font-bold text-slate-700 hover:bg-slate-50 sm:min-h-0 dark:text-slate-200 dark:hover:bg-white/5"
          @click="onContextAction('open')"
        >
          <ExternalLink :size="14" /> {{ t('files.open') }}
        </button>
        <button
          v-if="!contextMenuFile?.is_folder"
          role="menuitem" tabindex="-1" class="flex w-full min-h-11 items-center gap-2.5 rounded-xl px-3 py-2 text-sm font-bold text-slate-700 hover:bg-slate-50 sm:min-h-0 dark:text-slate-200 dark:hover:bg-white/5"
          @click="onContextAction('download')"
        >
          <Download :size="14" /> {{ t('download') }}
        </button>
        <button
          v-else
          role="menuitem" tabindex="-1" class="flex w-full min-h-11 items-center gap-2.5 rounded-xl px-3 py-2 text-sm font-bold text-slate-700 hover:bg-slate-50 sm:min-h-0 dark:text-slate-200 dark:hover:bg-white/5"
          @click="onContextAction('download')"
        >
          <Download :size="14" /> {{ t('download_folder') }}
        </button>
        <button
          v-if="contextMenuFile && !contextMenuFile.is_folder && isPreviewable(contextMenuFile.mime_type, contextMenuFile.filename)"
          role="menuitem" tabindex="-1" class="flex w-full min-h-11 items-center gap-2.5 rounded-xl px-3 py-2 text-sm font-bold text-slate-700 hover:bg-slate-50 sm:min-h-0 dark:text-slate-200 dark:hover:bg-white/5"
          @click="onContextAction('quicklook')"
        >
          <Eye :size="14" /> {{ t('files.quick_look') }}
        </button>
        <button
          role="menuitem" tabindex="-1" class="flex w-full min-h-11 items-center gap-2.5 rounded-xl px-3 py-2 text-sm font-bold text-slate-700 hover:bg-slate-50 sm:min-h-0 dark:text-slate-200 dark:hover:bg-white/5"
          @click="onContextAction('rename')"
        >
          <Pencil :size="14" /> {{ t('rename') }}
        </button>
        <button
          role="menuitem" tabindex="-1" class="flex w-full min-h-11 items-center gap-2.5 rounded-xl px-3 py-2 text-sm font-bold text-slate-700 hover:bg-slate-50 sm:min-h-0 dark:text-slate-200 dark:hover:bg-white/5"
          @click="onContextAction('share')"
        >
          <Share2 :size="14" /> {{ t('share_link') }}
        </button>
        <div class="my-1 h-px bg-slate-100 dark:bg-white/10" />
        <button
          role="menuitem" tabindex="-1" class="flex w-full min-h-11 items-center gap-2.5 rounded-xl px-3 py-2 text-sm font-bold text-rose-600 hover:bg-rose-50 sm:min-h-0 dark:text-rose-300 dark:hover:bg-rose-500/10"
          @click="onContextAction('delete')"
        >
          <Trash2 :size="14" /> {{ t('delete') }}
        </button>
      </div>
    </Teleport>

    <!-- Click-away -->
    <Teleport to="body">
      <div
        v-if="contextMenuVisible"
        class="fixed inset-0 z-40"
        @click="closeContextMenu"
        @contextmenu.prevent="closeContextMenu"
      />
    </Teleport>
  </div>
</template>
