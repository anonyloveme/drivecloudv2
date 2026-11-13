<script setup lang="ts">
/**
 * TextViewer — hiển thị text/code files.
 * Fetch qua /download/:id, hiển thị với monospace font.
 */
import { ref, onMounted, watch } from 'vue'
import { downloadUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()

const loading = ref(true)
const error = ref(false)
const content = ref('')

async function loadText() {
  loading.value = true
  error.value = false
  try {
    const resp = await fetch(downloadUrl(props.file.id), { credentials: 'same-origin' })
    if (!resp.ok) throw new Error('Failed to load')
    const text = await resp.text()
    // Giới hạn 500KB để tránh render quá nặng
    content.value = text.length > 512000 ? text.slice(0, 512000) + '\n\n... (truncated)' : text
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

onMounted(loadText)
watch(() => props.file.id, loadText)
</script>

<template>
  <div class="flex h-full w-full flex-col overflow-hidden rounded-lg bg-white dark:bg-slate-900">
    <div class="shrink-0 border-b px-4 py-2 text-sm font-medium text-slate-500">
      {{ file.filename }}
    </div>
    <div v-if="loading" class="flex flex-1 items-center justify-center text-slate-400">
      Loading...
    </div>
    <div v-else-if="error" class="flex flex-1 items-center justify-center text-red-400">
      Failed to load text file
    </div>
    <pre
      v-else
      class="flex-1 overflow-auto whitespace-pre-wrap break-words p-4 font-mono text-sm text-slate-800 dark:text-slate-200"
      >{{ content }}</pre
    >
  </div>
</template>
