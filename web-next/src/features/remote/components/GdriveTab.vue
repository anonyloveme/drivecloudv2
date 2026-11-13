<script setup lang="ts">
/**
 * GdriveTab — tab import từ Google Drive.
 */
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Cloud, ExternalLink } from '@lucide/vue'
import {
  gdriveStatus,
  gdriveOAuthStatus,
  gdriveImport,
  gdriveOAuthStart,
  type GDriveStatus,
  type GDriveOAuthStatus,
  type ConflictMode,
} from '../api/remoteApi'

const { t } = useI18n()

const destPath = defineModel<string>('destPath', { default: '/' })
const emit = defineEmits<{ taskStarted: [taskId: string] }>()

const gdriveStatusData = ref<GDriveStatus | null>(null)
const gdriveOAuth = ref<GDriveOAuthStatus | null>(null)
const gdriveUrl = ref('')
const gdriveLoading = ref(false)
const gdriveError = ref('')
/** Xử lý khi tên file đã tồn tại trong thư mục đích. */
const conflictMode = ref<ConflictMode>('rename')

onMounted(async () => {
  try {
    gdriveStatusData.value = await gdriveStatus()
    gdriveOAuth.value = await gdriveOAuthStatus()
  } catch {
    /* ignore */
  }
})

async function startGdriveImport() {
  if (!gdriveUrl.value.trim()) return
  gdriveLoading.value = true
  gdriveError.value = ''
  try {
    const resp = await gdriveImport(gdriveUrl.value.trim(), destPath.value, conflictMode.value)
    emit('taskStarted', resp.task_id)
    gdriveUrl.value = ''
  } catch (e: unknown) {
    gdriveError.value = (e as { body?: { error?: string } }).body?.error ?? 'gdrive_failed'
  } finally {
    gdriveLoading.value = false
  }
}

function connectGdrive() {
  window.location.href = gdriveOAuthStart()
}
</script>

<template>
  <div class="max-w-xl space-y-4">
    <!-- Connection status -->
    <div class="rounded-lg border border-slate-200 p-4 dark:border-slate-700">
      <div class="flex items-center justify-between">
        <div class="flex items-center gap-2">
          <div
            class="h-2.5 w-2.5 rounded-full"
            :class="
              gdriveOAuth?.connected
                ? 'bg-green-500'
                : gdriveStatusData?.configured
                  ? 'bg-amber-500'
                  : 'bg-red-500'
            "
          />
          <span class="text-sm font-medium">
            {{
              gdriveOAuth?.connected
                ? t('remote.gdrive_connected')
                : gdriveStatusData?.configured
                  ? t('remote.gdrive_api_key')
                  : t('remote.gdrive_not_configured')
            }}
          </span>
        </div>
        <button
          v-if="!gdriveOAuth?.connected"
          class="flex items-center gap-1.5 rounded-lg bg-primary-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-primary-700"
          @click="connectGdrive"
        >
          <ExternalLink :size="14" />
          {{ t('remote.connect_gdrive') }}
        </button>
      </div>
    </div>

    <div
      v-if="!gdriveStatusData?.configured"
      class="rounded-lg bg-amber-50 p-4 text-sm text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
    >
      {{ t('remote.gdrive_setup_hint') }}
    </div>

    <template v-else>
      <div>
        <label class="mb-1 block text-sm font-medium">{{ t('remote.gdrive_folder_url') }}</label>
        <input
          v-model="gdriveUrl"
          class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm dark:border-slate-600 dark:bg-slate-700"
          placeholder="https://drive.google.com/drive/folders/..."
          @keydown.enter="startGdriveImport"
        />
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium">{{ t('remote.gdrive_conflict') }}</label>
        <div class="flex flex-wrap gap-2">
          <label
            v-for="mode in (['rename', 'overwrite', 'skip'] as ConflictMode[])"
            :key="mode"
            class="flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm transition-colors"
            :class="
              conflictMode === mode
                ? 'border-primary-500 bg-primary-50 font-semibold text-primary-700 dark:bg-primary-900/20 dark:text-primary-300'
                : 'border-slate-300 text-slate-600 hover:bg-slate-50 dark:border-slate-600 dark:text-slate-300 dark:hover:bg-slate-700'
            "
          >
            <input v-model="conflictMode" type="radio" :value="mode" class="sr-only" />
            {{ t(`remote.gdrive_conflict_${mode}`) }}
          </label>
        </div>
        <p class="mt-1.5 text-xs text-slate-500">
          {{ t(`remote.gdrive_conflict_${conflictMode}_hint`) }}
        </p>
      </div>

      <div
        v-if="gdriveError"
        class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20"
      >
        {{ gdriveError }}
      </div>

      <button
        class="flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="gdriveLoading || !gdriveUrl.trim()"
        @click="startGdriveImport"
      >
        <Cloud :size="16" />
        {{ gdriveLoading ? t('loading') : t('remote.start_import') }}
      </button>
    </template>
  </div>
</template>
