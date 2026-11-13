<script setup lang="ts">
/**
 * AudioPlayer — native <audio> với stream URL.
 */
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { streamUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()
const { t } = useI18n()
const src = computed(() => streamUrl(props.file.id))
const error = ref(false)
</script>

<template>
  <div class="flex w-full max-w-lg flex-col items-center gap-4">
    <p class="text-sm font-medium text-white/80">{{ file.filename }}</p>
    <audio v-if="!error" :src="src" controls autoplay class="w-full" @error="error = true">
      {{ t('media.no_audio_support') }}
    </audio>
    <p v-else class="text-white/60">{{ t('media.load_error') }}</p>
  </div>
</template>
