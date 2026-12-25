<script setup lang="ts">
import { ref, watch } from 'vue'
import FileIcon from '@/shared/components/FileIcon.vue'

const props = defineProps<{
  filename: string
  mime?: string | null
  folder?: boolean
  thumbUrl?: string
  large?: boolean
}>()
const broken = ref(false)
watch(() => props.thumbUrl, () => { broken.value = false })
</script>

<template>
  <div :class="large ? 'flex h-28 w-full items-center justify-center overflow-hidden rounded-xl bg-slate-100 dark:bg-slate-800' : 'grid size-11 shrink-0 place-items-center'">
    <img
      v-if="thumbUrl && !broken"
      :src="thumbUrl"
      alt=""
      loading="lazy"
      decoding="async"
      referrerpolicy="no-referrer"
      :class="large ? 'size-full object-contain' : 'size-11 rounded-xl object-cover'"
      @error="broken = true"
    />
    <FileIcon v-else :folder="folder" :mime="mime" :filename="filename" :size="large ? 'xl' : 'md'" aria-hidden="true" />
  </div>
</template>
