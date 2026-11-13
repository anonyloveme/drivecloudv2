<script setup lang="ts">
/**
 * WebDAVSection — bật/tắt WebDAV.
 */
import { useI18n } from 'vue-i18n'
import { useSetWebDAV } from '../composables/useSettings'
import ConnectionInfo from './ConnectionInfo.vue'
import ToggleSwitch from './ToggleSwitch.vue'

const props = defineProps<{ enabled: boolean; url: string; username: string }>()
const emit = defineEmits<{ toggled: [] }>()
const { t } = useI18n()
const setWebDAVMut = useSetWebDAV()

function toggle() {
  setWebDAVMut.mutate(!props.enabled, { onSuccess: () => emit('toggled') })
}
</script>

<template>
  <div>
    <h3 class="mb-4 text-lg font-semibold">{{ t('webdav_guide') }}</h3>
    <!-- eslint-disable vue/no-v-html -- trusted locale string -->
    <p class="mb-4 text-sm text-slate-500" v-html="t('webdav_desc')" />

    <div class="flex items-center gap-3">
      <ToggleSwitch
        :model-value="enabled"
        :loading="setWebDAVMut.isPending.value"
        :label="t('settings.toggle_label', { name: 'WebDAV' })"
        @update:model-value="toggle"
      />
      <span class="text-sm font-medium">{{ enabled ? t('enabled') : t('disabled') }}</span>
    </div>
    <p class="mt-1 text-xs text-slate-400">{{ t('settings.toggle_note') }}</p>

    <!-- Thông tin kết nối: người dùng cần những giá trị này để nhập vào client -->
    <div class="mt-4 rounded-lg bg-slate-50 p-4 dark:bg-slate-900">
      <p class="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
        {{ t('settings.connection_info') }}
      </p>
      <ConnectionInfo :label="t('settings.server_url')" :value="url" />
      <ConnectionInfo :label="t('settings.username')" :value="username" />
      <p class="mt-2 text-xs text-slate-400">
        {{ t('settings.webdav_password_hint') }}
      </p>
    </div>

    <div class="mt-4 rounded-lg bg-slate-50 p-4 text-sm dark:bg-slate-900">
      <!-- eslint-disable vue/no-v-html -- trusted locale string -->
      <p v-html="t('webdav_note')" />
    </div>
  </div>
</template>
