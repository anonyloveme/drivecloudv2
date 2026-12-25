<script setup lang="ts">
/**
 * UrlUploadTab — tab tải file từ URL trực tiếp.
 */
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Upload } from '@lucide/vue'
import { remoteUploadCheck, remoteUpload, type RemoteCheckResult } from '../api/remoteApi'

const { t } = useI18n()

const destPath = defineModel<string>('destPath', { default: '/' })
const emit = defineEmits<{ taskStarted: [taskId: string] }>()

const urlInput = ref('')
const urlChecking = ref(false)
const urlCheckResult = ref<RemoteCheckResult | null>(null)
const urlCheckError = ref('')
const urlUploading = ref(false)

async function checkUrl() {
  if (!urlInput.value.trim()) return
  urlChecking.value = true
  urlCheckResult.value = null
  urlCheckError.value = ''
  try {
    urlCheckResult.value = await remoteUploadCheck(urlInput.value.trim())
  } catch (e: unknown) {
    urlCheckError.value = (e as { body?: { error?: string } }).body?.error ?? 'check_failed'
  } finally {
    urlChecking.value = false
  }
}

async function startUrlUpload() {
  if (!urlInput.value.trim()) return
  urlUploading.value = true
  try {
    const resp = await remoteUpload(urlInput.value.trim(), destPath.value)
    emit('taskStarted', resp.task_id)
  } catch {
    /* apiClient xử lý lỗi */
  } finally {
    urlUploading.value = false
  }
}
</script>

<template>
  <div class="w-full min-w-0 space-y-4">
    <div>
      <label class="mb-1 block text-sm font-medium">{{ t('remote.enter_url') }}</label>
      <div class="flex min-w-0 flex-wrap gap-2">
        <input
          v-model="urlInput"
          class="min-h-11 min-w-0 flex-[1_1_12rem] rounded-lg border border-slate-300 px-3 py-2.5 text-sm dark:border-slate-600 dark:bg-slate-700"
          placeholder="https://example.com/file.zip"
          @keydown.enter="checkUrl"
        />
        <button
          class="rounded-lg bg-slate-200 px-4 py-2 text-sm font-medium hover:bg-slate-300 dark:bg-slate-600 dark:hover:bg-slate-500"
          :disabled="urlChecking || !urlInput.trim()"
          @click="checkUrl"
        >
          {{ urlChecking ? '...' : t('remote.check') }}
        </button>
      </div>
    </div>

    <div
      v-if="urlCheckError"
      class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20"
    >
      {{ t('remote.check_failed') }}: {{ urlCheckError }}
    </div>

    <div v-if="urlCheckResult" class="rounded-lg border border-slate-200 p-4 dark:border-slate-700">
      <p class="text-sm">
        <strong>{{ t('files.name') }}:</strong> {{ urlCheckResult.filename || '—' }}
      </p>
      <p class="text-sm">
        <strong>{{ t('files.type') }}:</strong> {{ urlCheckResult.content_type || '—' }}
      </p>
      <p class="text-sm">
        <strong>{{ t('files.size') }}:</strong>
        {{
          urlCheckResult.content_length
            ? `${(urlCheckResult.content_length / 1024 / 1024).toFixed(1)} MB`
            : '—'
        }}
      </p>
      <button
        class="mt-3 flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="urlUploading"
        @click="startUrlUpload"
      >
        <Upload :size="16" />
        {{ urlUploading ? t('loading') : t('remote.start_download') }}
      </button>
    </div>
  </div>
</template>
