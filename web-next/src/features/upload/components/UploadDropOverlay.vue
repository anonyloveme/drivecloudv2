<script setup lang="ts">
/**
 * UploadDropOverlay — overlay toàn màn hình khi kéo file vào.
 * Hiển thị khi user kéo file từ ngoài vào cửa sổ browser.
 */
import { ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Upload } from '@lucide/vue'

import { fromDataTransfer, type RelativeFile } from '../utils/relativePath'

const emit = defineEmits<{
  /** `structured` = true khi danh sách giữ cấu trúc thư mục (kéo cả cây). */
  drop: [files: File[] | RelativeFile[], structured: boolean]
}>()

const { t } = useI18n()
const visible = ref(false)
let dragCounter = 0

function onDragEnter(e: DragEvent) {
  e.preventDefault()
  // Chỉ hiện overlay khi có file (không phải drag nội bộ)
  if (e.dataTransfer?.types.includes('Files')) {
    dragCounter++
    visible.value = true
  }
}

function onDragLeave(e: DragEvent) {
  e.preventDefault()
  dragCounter--
  if (dragCounter <= 0) {
    dragCounter = 0
    visible.value = false
  }
}

function onDragOver(e: DragEvent) {
  e.preventDefault()
  if (e.dataTransfer) {
    e.dataTransfer.dropEffect = 'copy'
  }
}

async function onDrop(e: DragEvent) {
  e.preventDefault()
  dragCounter = 0
  visible.value = false

  const dt = e.dataTransfer
  if (!dt) return

  // Kéo cả thư mục: phải đi qua webkitGetAsEntry để lấy lại cây con, vì
  // dt.files chỉ là danh sách phẳng và mất hết đường dẫn.
  const entries = await fromDataTransfer(dt)
  if (entries && entries.length > 0) {
    const structured = entries.some((x) => x.relDir !== '')
    emit('drop', entries, structured)
    return
  }

  if (!dt.files.length) return
  emit('drop', Array.from(dt.files), false)
}

onMounted(() => {
  window.addEventListener('dragenter', onDragEnter)
  window.addEventListener('dragleave', onDragLeave)
  window.addEventListener('dragover', onDragOver)
  window.addEventListener('drop', onDrop)
})

onUnmounted(() => {
  window.removeEventListener('dragenter', onDragEnter)
  window.removeEventListener('dragleave', onDragLeave)
  window.removeEventListener('dragover', onDragOver)
  window.removeEventListener('drop', onDrop)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="fade">
      <div
        v-if="visible"
        class="fixed inset-0 z-[100] flex items-center justify-center bg-primary-600/20 backdrop-blur-sm"
      >
        <div
          class="flex flex-col items-center gap-4 rounded-3xl border-2 border-dashed border-primary-400 bg-white/90 p-12 shadow-2xl dark:bg-slate-800/90"
        >
          <div class="rounded-full bg-primary-100 p-6 dark:bg-primary-900/30">
            <Upload :size="48" class="text-primary-500" />
          </div>
          <div class="text-center">
            <p class="text-xl font-bold text-slate-800 dark:text-white">
              {{ t('upload.drop_title') }}
            </p>
            <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
              {{ t('upload.drop_subtitle') }}
            </p>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.15s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
