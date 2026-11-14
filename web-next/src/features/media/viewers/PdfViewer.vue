<script setup lang="ts">
/**
 * PdfViewer — hiển thị PDF bằng pdfjs-dist (lazy loaded).
 *
 * Worker được import qua `?url` để Vite đóng gói đúng tên tệp có hash; dùng
 * `new URL(..., import.meta.url)` như trước sẽ trỏ sai sau khi build và pdf.js
 * âm thầm thất bại (canvas giữ kích thước mặc định 300x150), nên phải log lỗi
 * thật thay vì nuốt vào catch rỗng.
 */
import { ref, onMounted, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { FileWarning, Download } from '@lucide/vue'
import { downloadUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()

const { t } = useI18n()

const canvasRef = ref<HTMLCanvasElement | null>(null)
const loading = ref(true)
const error = ref(false)
const currentPage = ref(1)
const totalPages = ref(0)
const scale = ref(1.5)

type PdfPage = {
  getViewport: (o: { scale: number }) => { width: number; height: number }
  render: (o: unknown) => { promise: Promise<void> }
}
type PdfDoc = { numPages: number; getPage: (n: number) => Promise<PdfPage> }

let pdfDoc: PdfDoc | null = null

async function loadPdf() {
  loading.value = true
  error.value = false
  currentPage.value = 1
  try {
    const pdfjsLib = await import('pdfjs-dist')
    const workerMod = await import('pdfjs-dist/build/pdf.worker.min.mjs?url')
    pdfjsLib.GlobalWorkerOptions.workerSrc = workerMod.default

    const loadingTask = pdfjsLib.getDocument({ url: downloadUrl(props.file.id) })
    pdfDoc = (await loadingTask.promise) as unknown as PdfDoc
    totalPages.value = pdfDoc.numPages
    // The <canvas> only exists once `loading` is false (it sits behind a
    // v-else branch), so flip the flag and let Vue patch the DOM before
    // drawing. Rendering earlier silently does nothing.
    loading.value = false
    await nextTick()
    await renderPage(1)
  } catch (e) {
    console.error('[PdfViewer] không tải được PDF:', e)
    error.value = true
  } finally {
    loading.value = false
  }
}

async function renderPage(pageNum: number) {
  if (!pdfDoc || !canvasRef.value) return
  try {
    const page = await pdfDoc.getPage(pageNum)
    const viewport = page.getViewport({ scale: scale.value })
    const canvas = canvasRef.value
    const context = canvas.getContext('2d')
    if (!context) throw new Error('không lấy được 2d context')
    canvas.width = viewport.width
    canvas.height = viewport.height
    await page.render({ canvasContext: context, viewport }).promise
  } catch (e) {
    console.error('[PdfViewer] lỗi render trang', pageNum, e)
    error.value = true
  }
}

async function prevPage() {
  if (currentPage.value > 1) {
    currentPage.value--
    await nextTick()
    await renderPage(currentPage.value)
  }
}

async function nextPage() {
  if (currentPage.value < totalPages.value) {
    currentPage.value++
    await nextTick()
    await renderPage(currentPage.value)
  }
}

onMounted(loadPdf)
watch(() => props.file.id, loadPdf)
</script>

<template>
  <div class="flex flex-col items-center gap-3">
    <div v-if="loading" class="text-white/50">{{ t('viewer.loading_document') }}</div>

    <div v-else-if="error" class="max-w-sm p-6 text-center">
      <FileWarning :size="40" class="mx-auto mb-3 text-red-400" />
      <p class="text-sm text-red-400">{{ t('viewer.load_failed') }}</p>
      <a
        :href="downloadUrl(file.id)"
        target="_blank"
        class="mt-4 inline-flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
      >
        <Download :size="16" />
        {{ t('viewer.download_to_view') }}
      </a>
    </div>

    <template v-else>
      <canvas ref="canvasRef" class="max-h-[80vh] rounded shadow-lg" />
      <div class="flex items-center gap-4 text-sm text-white/80">
        <button
          class="rounded px-3 py-1 hover:bg-white/10 disabled:opacity-30"
          :disabled="currentPage <= 1"
          @click="prevPage"
        >
          ‹ Prev
        </button>
        <span>{{ currentPage }} / {{ totalPages }}</span>
        <button
          class="rounded px-3 py-1 hover:bg-white/10 disabled:opacity-30"
          :disabled="currentPage >= totalPages"
          @click="nextPage"
        >
          Next ›
        </button>
      </div>
    </template>
  </div>
</template>
