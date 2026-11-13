<script setup lang="ts">
/**
 * ImageViewer — hiển ảnh native với zoom/fit.
 */
import { ref, computed } from 'vue'
import { streamUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()
const src = computed(() => streamUrl(props.file.id))
const zoom = ref(1)
const loaded = ref(false)

function onWheel(e: WheelEvent) {
  e.preventDefault()
  zoom.value = Math.max(0.1, Math.min(5, zoom.value + (e.deltaY > 0 ? -0.1 : 0.1)))
}

function resetZoom() {
  zoom.value = 1
}
</script>

<template>
  <div
    class="flex h-full w-full items-center justify-center"
    @wheel="onWheel"
    @dblclick="resetZoom"
  >
    <div v-if="!loaded" class="text-white/50">Loading...</div>
    <img
      :src="src"
      :alt="file.filename"
      :style="{ transform: `scale(${zoom})`, maxHeight: '90vh', maxWidth: '90vw' }"
      class="object-contain transition-transform"
      @load="loaded = true"
      @error="loaded = true"
    />
  </div>
</template>
