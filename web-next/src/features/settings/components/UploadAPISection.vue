<script setup lang="ts">
/**
 * UploadAPISection — Upload API key management.
 */
import { useI18n } from 'vue-i18n'
import { Copy, Check, RefreshCw, Trash2 } from '@lucide/vue'
import { ref } from 'vue'
import ConnectionInfo from './ConnectionInfo.vue'
import ToggleSwitch from './ToggleSwitch.vue'
import { useSetUploadAPI, useRegenerateAPIKey, useDeleteAPIKey } from '../composables/useSettings'
import ConfirmActionDialog from '@/shared/components/ConfirmActionDialog.vue'

const props = defineProps<{ enabled: boolean; baseUrl: string; apiKey: string }>()
const emit = defineEmits<{ toggled: [] }>()
const { t } = useI18n()

const setMut = useSetUploadAPI()
const regenMut = useRegenerateAPIKey()
const deleteMut = useDeleteAPIKey()

const copied = ref(false)
const showRegenConfirm = ref(false)
const showDeleteConfirm = ref(false)
const newKeyResult = ref('')

function toggle() {
  setMut.mutate(!props.enabled, { onSuccess: () => emit('toggled') })
}

async function copyKey() {
  await navigator.clipboard.writeText(props.apiKey)
  copied.value = true
  setTimeout(() => (copied.value = false), 2000)
}

function confirmRegen() {
  regenMut.mutate(undefined, {
    onSuccess: (data) => {
      newKeyResult.value = data.api_key
      showRegenConfirm.value = false
      emit('toggled')
    },
  })
}

function confirmDelete() {
  deleteMut.mutate(undefined, {
    onSuccess: () => {
      showDeleteConfirm.value = false
      emit('toggled')
    },
  })
}
</script>

<template>
  <div>
    <h3 class="mb-4 text-lg font-semibold">{{ t('upload_api') }}</h3>
    <!-- eslint-disable vue/no-v-html -- trusted locale string -->
    <p class="mb-4 text-sm text-slate-500" v-html="t('upload_api_desc')" />

    <!-- Toggle -->
    <div class="mb-4 flex items-center gap-3">
      <ToggleSwitch
        :model-value="enabled"
        :loading="setMut.isPending.value"
        :label="t('settings.toggle_label', { name: 'Upload API' })"
        @update:model-value="toggle"
      />
      <span class="text-sm font-medium">{{ enabled ? t('enabled') : t('disabled') }}</span>
    </div>
    <p class="mt-1 text-xs text-slate-400">{{ t('settings.toggle_note') }}</p>

    <div class="mt-4 rounded-lg bg-slate-50 p-4 dark:bg-slate-900">
      <p class="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
        {{ t('settings.connection_info') }}
      </p>
      <ConnectionInfo :label="t('settings.upload_api_url')" :value="baseUrl" />
      <ConnectionInfo :label="t('settings.api_key')" :value="apiKey" secret />
    </div>

    <!-- API Key display -->
    <div v-if="apiKey" class="w-full min-w-0 max-w-3xl">
      <label class="mb-1 block text-xs font-medium text-slate-500">{{ t('label_api_key') }}</label>
      <div class="flex items-center gap-2">
        <code class="min-w-0 flex-1 truncate rounded-lg bg-slate-100 px-3 py-2 text-sm dark:bg-slate-900">
          {{ apiKey }}
        </code>
        <button class="rounded-lg p-2 text-slate-400 hover:text-primary-500" @click="copyKey">
          <Check v-if="copied" :size="16" class="text-green-500" />
          <Copy v-else :size="16" />
        </button>
      </div>
      <div class="mt-3 flex gap-2">
        <button
          class="flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-sm font-medium text-slate-600 transition-colors hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
          @click="showRegenConfirm = true"
        >
          <RefreshCw :size="14" />
          {{ t('upload_api_regenerate') }}
        </button>
        <button
          class="flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-sm font-medium text-red-600 transition-colors hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-900/20"
          @click="showDeleteConfirm = true"
        >
          <Trash2 :size="14" />
          {{ t('upload_api_delete_key') }}
        </button>
      </div>
      <p class="mt-2 text-xs text-amber-600 dark:text-amber-400">{{ t('upload_api_warning') }}</p>
    </div>
    <p v-else class="text-sm text-slate-400">{{ t('upload_api_no_key') }}</p>

    <!-- New key result -->
    <div v-if="newKeyResult" class="mt-3 rounded-lg bg-green-50 p-3 text-sm dark:bg-green-900/20">
      <p class="font-medium text-green-700 dark:text-green-300">{{ t('api_key_regenerated') }}</p>
      <code class="mt-1 block text-xs">{{ newKeyResult }}</code>
    </div>

    <ConfirmActionDialog
      :open="showRegenConfirm"
      :title="t('upload_api_regenerate')"
      :message="t('api_key_delete_msg')"
      :confirm-label="t('upload_api_regenerate')"
      variant="warning"
      @close="showRegenConfirm = false"
      @confirm="confirmRegen"
    />
    <ConfirmActionDialog
      :open="showDeleteConfirm"
      :title="t('api_key_delete_title')"
      :message="t('api_key_delete_msg')"
      :confirm-label="t('upload_api_delete_key')"
      variant="danger"
      @close="showDeleteConfirm = false"
      @confirm="confirmDelete"
    />
  </div>
</template>
