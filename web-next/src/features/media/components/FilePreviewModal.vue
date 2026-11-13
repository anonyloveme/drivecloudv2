<script setup lang="ts">
/**
 * FilePreviewModal — modal preview file toàn màn hình.
 * Chọn viewer phù hợp dựa trên file type.
 * Hỗ trợ: image, video, audio, pdf, epub, cbz, office.
 */
import { computed, defineAsyncComponent, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { X, Download, ChevronLeft, ChevronRight } from '@lucide/vue'
import { detectFileType, type FileViewerType } from '../utils/fileType'
import { downloadUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{
  open: boolean
  file: FileItem | null
  /** Danh sách files hiện tại (để prev/next) */
  fileList?: FileItem[]
  /** Danh sách đầy đủ cùng thư mục (để tìm phụ đề .srt/.vtt/.ass) */
  subtitleList?: FileItem[]
}>()

const emit = defineEmits<{
  close: []
  navigate: [file: FileItem]
}>()

const { t } = useI18n()

const fileType = computed<FileViewerType>(() => {
  if (!props.file) return 'unsupported'
  return detectFileType(props.file.mime_type, props.file.filename)
})

const viewerComponent = computed(() => {
  switch (fileType.value) {
    case 'image':
      return defineAsyncComponent(() => import('../viewers/ImageViewer.vue'))
    case 'video':
      return defineAsyncComponent(() => import('../viewers/VideoPlayer.vue'))
    case 'audio':
      return defineAsyncComponent(() => import('../viewers/AudioPlayer.vue'))
    case 'pdf':
      return defineAsyncComponent(() => import('../viewers/PdfViewer.vue'))
    case 'epub':
      return defineAsyncComponent(() => import('../viewers/EpubReader.vue'))
    case 'cbz':
      return defineAsyncComponent(() => import('../viewers/CbzReader.vue'))
    case 'office':
      return defineAsyncComponent(() => import('../viewers/OfficeViewer.vue'))
    case 'text':
      return defineAsyncComponent(() => import('../viewers/TextViewer.vue'))
    default:
      return null
  }
})

// ── Prev/Next navigation ──
const currentIndex = computed(() => {
  if (!props.fileList || !props.file) return -1
  return props.fileList.findIndex((f) => f.id === props.file!.id)
})

const canPrev = computed(() => currentIndex.value > 0)
const canNext = computed(
  () => props.fileList !== undefined && currentIndex.value < props.fileList.length - 1,
)

function goPrev() {
  if (canPrev.value && props.fileList) {
    emit('navigate', props.fileList[currentIndex.value - 1]!)
  }
}

function goNext() {
  if (canNext.value && props.fileList) {
    emit('navigate', props.fileList[currentIndex.value + 1]!)
  }
}

function handleDownload() {
  if (props.file) {
    window.open(downloadUrl(props.file.id), '_blank')
  }
}

// ── Keyboard shortcuts ──
function onKeydown(e: KeyboardEvent) {
  if (!props.open) return
  if (e.key === 'Escape') emit('close')
  if (e.key === 'ArrowLeft') goPrev()
  if (e.key === 'ArrowRight') goNext()
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onUnmounted(() => window.removeEventListener('keydown', onKeydown))
</script>

<template>
  <Teleport to="body">
    <Transition name="preview-fade">
      <div v-if="open && file" class="fixed inset-0 z-[200] flex flex-col bg-black/90">
        <!-- Header bar -->
        <div class="flex items-center justify-between px-4 py-2">
          <div class="flex items-center gap-3">
            <button
              class="rounded-lg p-2 text-white/70 transition-colors hover:bg-white/10 hover:text-white"
              @click="emit('close')"
            >
              <X :size="20" />
            </button>
            <span class="max-w-md truncate text-sm font-medium text-white/90">
              {{ file.filename }}
            </span>
          </div>
          <div class="flex items-center gap-1">
            <button
              v-if="canPrev"
              class="rounded-lg p-2 text-white/70 transition-colors hover:bg-white/10 hover:text-white"
              @click="goPrev"
            >
              <ChevronLeft :size="20" />
            </button>
            <button
              v-if="canNext"
              class="rounded-lg p-2 text-white/70 transition-colors hover:bg-white/10 hover:text-white"
              @click="goNext"
            >
              <ChevronRight :size="20" />
            </button>
            <button
              class="rounded-lg p-2 text-white/70 transition-colors hover:bg-white/10 hover:text-white"
              :title="t('download')"
              @click="handleDownload"
            >
              <Download :size="20" />
            </button>
          </div>
        </div>

        <!-- Viewer area -->
        <div class="flex flex-1 items-center justify-center overflow-hidden p-4">
          <component
            :is="viewerComponent"
            v-if="viewerComponent"
            :file="file"
            :file-list="fileList"
            :subtitle-list="subtitleList"
            class="max-h-full max-w-full"
          />
          <div v-else class="text-center">
            <p class="text-lg text-white/60">{{ t('media.unsupported') }}</p>
            <button
              class="mt-3 rounded-lg bg-white/10 px-4 py-2 text-sm text-white hover:bg-white/20"
              @click="handleDownload"
            >
              {{ t('download') }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.preview-fade-enter-active,
.preview-fade-leave-active {
  transition: opacity 0.2s ease;
}
.preview-fade-enter-from,
.preview-fade-leave-to {
  opacity: 0;
}
</style>
