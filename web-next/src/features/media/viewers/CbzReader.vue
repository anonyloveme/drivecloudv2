<script setup lang="ts">
/**
 * CbzReader — hiển thị CBZ comic sử dụng backend cbz endpoints.
 * GET /cbz/list → danh sách pages, GET /cbz/page?path= → image binary.
 */
import { ref, onMounted, watch } from 'vue'
import { cbzPageUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()

const loading = ref(true)
const error = ref(false)
const pages = ref<string[]>([])
const currentPage = ref(0)

async function loadCbz() {
  loading.value = true
  error.value = false
  try {
    const resp = await fetch(`/api/files/${props.file.id}/cbz/list`, { credentials: 'same-origin', cache: 'no-store' })
    if (!resp.ok) throw new Error('Failed to load CBZ')
    const data = await resp.json()
    pages.value = data.pages ?? []
    currentPage.value = 0
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

function pageSrc(index: number): string {
  if (index < 0 || index >= pages.value.length) return ''
  return cbzPageUrl(props.file.id, pages.value[index]!)
}

function prevPage() {
  if (currentPage.value > 0) currentPage.value--
}

function nextPage() {
  if (currentPage.value < pages.value.length - 1) currentPage.value++
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'ArrowLeft') prevPage()
  if (e.key === 'ArrowRight') nextPage()
}

onMounted(() => {
  loadCbz()
  window.addEventListener('keydown', onKeydown)
})
watch(() => props.file.id, loadCbz)
</script>

<template>
  <div class="flex flex-col items-center gap-3">
    <div v-if="loading" class="text-white/50">Loading comic...</div>
    <div v-else-if="error" class="text-red-400">Failed to load CBZ</div>
    <div v-else-if="pages.length === 0" class="text-white/50">No pages found</div>
    <template v-else>
      <img
        :src="pageSrc(currentPage)"
        :alt="`Page ${currentPage + 1}`"
        class="max-h-[85vh] max-w-full object-contain"
      />
      <div class="flex items-center gap-4 text-sm text-white/80">
        <button
          class="rounded px-3 py-1 hover:bg-white/10 disabled:opacity-30"
          :disabled="currentPage <= 0"
          @click="prevPage"
        >
          ‹ Prev
        </button>
        <span>{{ currentPage + 1 }} / {{ pages.length }}</span>
        <button
          class="rounded px-3 py-1 hover:bg-white/10 disabled:opacity-30"
          :disabled="currentPage >= pages.length - 1"
          @click="nextPage"
        >
          Next ›
        </button>
      </div>
    </template>
  </div>
</template>
