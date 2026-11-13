<script setup lang="ts">
/**
 * OfficeViewer — hiển thị docx/xlsx/pptx sử dụng vue-office (lazy loaded).
 * Fetch blob qua /download/:id rồi truyền cho vue-office component.
 */
import { ref, onMounted, watch, computed, shallowRef, type Component } from 'vue'
import { downloadUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()

const loading = ref(true)
const error = ref(false)
const fileUrl = ref('')
const viewerComponent = shallowRef<Component | null>(null)

const ext = computed(() => props.file.filename.split('.').pop()?.toLowerCase() ?? '')

async function loadOffice() {
  loading.value = true
  error.value = false
  fileUrl.value = downloadUrl(props.file.id)

  try {
    if (ext.value === 'docx' || ext.value === 'doc') {
      const mod = await import('@vue-office/docx')
      viewerComponent.value = mod.default
    } else if (ext.value === 'xlsx' || ext.value === 'xls') {
      const mod = await import('@vue-office/excel')
      viewerComponent.value = mod.default
    } else if (ext.value === 'pptx' || ext.value === 'ppt') {
      const mod = await import('@vue-office/pptx')
      viewerComponent.value = mod.default
    } else {
      error.value = true
    }
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

function onError() {
  error.value = true
}

onMounted(loadOffice)
watch(() => props.file.id, loadOffice)
</script>

<template>
  <div class="flex h-full w-full flex-col items-center justify-center">
    <div v-if="loading" class="text-white/50">Loading document...</div>
    <div v-else-if="error" class="text-center">
      <p class="text-red-400">Failed to load document</p>
      <a
        :href="fileUrl"
        target="_blank"
        class="mt-2 inline-block text-sm text-primary-400 underline"
      >
        Download instead
      </a>
    </div>
    <component
      :is="viewerComponent"
      v-else-if="viewerComponent"
      :src="fileUrl"
      class="h-full w-full"
      @error="onError"
    />
  </div>
</template>
