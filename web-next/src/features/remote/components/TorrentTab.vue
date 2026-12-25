<script setup lang="ts">
/**
 * TorrentTab — tab tải torrent qua magnet/file.
 */
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Upload } from '@lucide/vue'
import { torrentStatus, torrentAdd, torrentUpload } from '../api/remoteApi'

const { t } = useI18n()

const destPath = defineModel<string>('destPath', { default: '/' })
const emit = defineEmits<{ taskStarted: [taskId: string] }>()

const torrentEnabled = ref(false)
const torrentInput = ref('')
const torrentLoading = ref(false)
const torrentError = ref('')
const torrentFileInput = ref<HTMLInputElement | null>(null)

onMounted(async () => {
  try {
    const status = await torrentStatus()
    torrentEnabled.value = status.enabled
  } catch {
    /* ignore */
  }
})

async function startTorrentAdd() {
  if (!torrentInput.value.trim()) return
  torrentLoading.value = true
  torrentError.value = ''
  try {
    const resp = await torrentAdd(torrentInput.value.trim(), destPath.value)
    emit('taskStarted', resp.task_id)
    torrentInput.value = ''
  } catch (e: unknown) {
    torrentError.value = (e as { body?: { error?: string } }).body?.error ?? 'torrent_failed'
  } finally {
    torrentLoading.value = false
  }
}

async function handleTorrentFileUpload(e: Event) {
  const input = e.target as HTMLInputElement
  if (!input.files?.length) return
  torrentLoading.value = true
  torrentError.value = ''
  try {
    const resp = await torrentUpload(input.files[0]!, destPath.value)
    emit('taskStarted', resp.task_id)
  } catch (ex: unknown) {
    torrentError.value = (ex as { body?: { error?: string } }).body?.error ?? 'torrent_failed'
  } finally {
    torrentLoading.value = false
    input.value = ''
  }
}
</script>

<template>
  <div class="w-full min-w-0 space-y-4">
    <div
      v-if="!torrentEnabled"
      class="rounded-lg bg-amber-50 p-4 text-sm text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
    >
      {{ t('remote.torrent_not_available') }}
    </div>

    <template v-else>
      <div>
        <label class="mb-1 block text-sm font-medium">{{ t('remote.magnet_or_url') }}</label>
        <div class="flex min-w-0 flex-wrap gap-2">
          <input
            v-model="torrentInput"
            class="min-h-11 min-w-0 flex-[1_1_12rem] rounded-lg border border-slate-300 px-3 py-2.5 text-sm dark:border-slate-600 dark:bg-slate-700"
            placeholder="magnet:?xt=urn:btih:..."
            @keydown.enter="startTorrentAdd"
          />
          <button
            class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
            :disabled="torrentLoading || !torrentInput.trim()"
            @click="startTorrentAdd"
          >
            {{ t('remote.add_torrent') }}
          </button>
        </div>
      </div>

      <div class="text-center text-sm text-slate-400">{{ t('remote.or') }}</div>

      <div>
        <button
          class="flex w-full items-center justify-center gap-2 rounded-lg border-2 border-dashed border-slate-300 py-4 text-sm text-slate-500 transition-colors hover:border-primary-400 hover:text-primary-600 dark:border-slate-600"
          @click="torrentFileInput?.click()"
        >
          <Upload :size="18" />
          {{ t('remote.upload_torrent_file') }}
        </button>
        <input
          ref="torrentFileInput"
          type="file"
          accept=".torrent"
          class="hidden"
          @change="handleTorrentFileUpload"
        />
      </div>

      <div
        v-if="torrentError"
        class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20"
      >
        {{ torrentError }}
      </div>
    </template>
  </div>
</template>
