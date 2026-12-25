<script setup lang="ts">
/**
 * AudioPlayer — native <audio> với stream URL.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { downloadUrl, streamUrl } from '@/features/files/api/filesApi'
import { mediaFailureText, mediaPlaybackFailure, type MediaPlaybackFailure } from '../utils/mediaPlayback'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()
const { t, locale } = useI18n()
const src = computed(() => streamUrl(props.file.id))
const error = ref<MediaPlaybackFailure | null>(null)
const attempt = ref(0)
watch(() => props.file.id, () => { error.value = null; attempt.value++ })
function failed(event: Event) {
  error.value = mediaPlaybackFailure((event.currentTarget as HTMLAudioElement).error)
}
function retry() { error.value = null; attempt.value++ }
</script>

<template>
  <div class="flex w-full max-w-lg flex-col items-center gap-4">
    <p class="text-sm font-medium text-white/80">{{ file.filename }}</p>
    <audio v-if="!error" :key="attempt" :src="src" controls autoplay class="w-full" @error="failed">
      {{ t('media.no_audio_support') }}
    </audio>
    <div v-else role="alert" class="space-y-3 text-center text-white/80">
      <p>{{ mediaFailureText(String(locale), error) }}</p>
      <div class="flex flex-wrap justify-center gap-2">
        <button v-if="error !== 'unsupported'" type="button" class="min-h-11 rounded-lg bg-white/10 px-3 text-sm" @click="retry">{{ t('retry') }}</button>
        <a :href="downloadUrl(file.id)" class="inline-flex min-h-11 items-center rounded-lg bg-white/10 px-3 text-sm">{{ t('download') }}</a>
      </div>
    </div>
  </div>
</template>
