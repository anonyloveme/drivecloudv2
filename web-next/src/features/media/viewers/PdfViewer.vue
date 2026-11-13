<script setup lang="ts">
/**
 * PdfViewer — hiển thị PDF sử dụng pdfjs-dist (lazy loaded).
 */
import { ref, onMounted, watch } from 'vue'
import { downloadUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()

const canvasRef = ref<HTMLCanvasElement | null>(null)
const loading = ref(true)
const error = ref(false)
const currentPage = ref(1)
const totalPages = ref(0)
const scale = ref(1.5)

let pdfDoc: { numPages: number; getPage: (n: number) => Promise<unknown> } | null = null

async function loadPdf() {
  loading.value = true
  error.value = false
  try {
    const pdfjsLib = await import('pdfjs-dist')
    pdfjsLib.GlobalWorkerOptions.workerSrc = new URL(
      'pdfjs-dist/build/pdf.worker.min.mjs',
      import.meta.url,
    ).toString()

    const url = downloadUrl(props.file.id)
    const loadingTask = pdfjsLib.getDocument({ url })
    pdfDoc = await loadingTask.promise
    totalPages.value = pdfDoc.numPages
    await renderPage(currentPage.value)
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

async function renderPage(pageNum: number) {
  if (!pdfDoc || !canvasRef.value) return
  const page = await (
    pdfDoc as {
      getPage: (n: number) => Promise<{
        getViewport: (o: { scale: number }) => unknown
        render: (o: unknown) => { promise: Promise<void> }
      }>
    }
  ).getPage(pageNum)
  const viewport = (
    page as { getViewport: (o: { scale: number }) => { width: number; height: number } }
  ).getViewport({ scale: scale.value })
  const canvas = canvasRef.value
  const context = canvas.getContext('2d')!
  canvas.width = viewport.width
  canvas.height = viewport.height
  await (page as { render: (o: unknown) => { promise: Promise<void> } }).render({
    canvasContext: context,
    viewport,
  }).promise
}

function prevPage() {
  if (currentPage.value > 1) {
    currentPage.value--
    renderPage(currentPage.value)
  }
}

function nextPage() {
  if (currentPage.value < totalPages.value) {
    currentPage.value++
    renderPage(currentPage.value)
  }
}

onMounted(loadPdf)
watch(() => props.file.id, loadPdf)
</script>

<template>
  <div class="flex flex-col items-center gap-3">
    <div v-if="loading" class="text-white/50">Loading PDF...</div>
    <div v-else-if="error" class="text-red-400">Failed to load PDF</div>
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
