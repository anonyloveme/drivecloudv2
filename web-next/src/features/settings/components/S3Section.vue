<script setup lang="ts">
/**
 * S3Section — S3 API config + credentials.
 */
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Copy, Check, Eye, EyeOff } from '@lucide/vue'
import { useSetS3, useSetS3Credentials } from '../composables/useSettings'
import ConnectionInfo from './ConnectionInfo.vue'
import ToggleSwitch from './ToggleSwitch.vue'

const props = defineProps<{
  enabled: boolean
  endpoint: string
  accessKey: string
  secretKey: string
}>()
const emit = defineEmits<{ toggled: [] }>()
const { t } = useI18n()

const setS3Mut = useSetS3()
const setCredsMut = useSetS3Credentials()

const localAccessKey = ref(props.accessKey)
const localSecretKey = ref(props.secretKey)
const showSecret = ref(false)
const copied = ref<'access' | 'secret' | null>(null)

function toggle() {
  setS3Mut.mutate(!props.enabled, { onSuccess: () => emit('toggled') })
}

function saveCredentials() {
  setCredsMut.mutate({ accessKey: localAccessKey.value, secretKey: localSecretKey.value })
}

async function copyValue(val: string, type: 'access' | 'secret') {
  await navigator.clipboard.writeText(val)
  copied.value = type
  setTimeout(() => (copied.value = null), 2000)
}
</script>

<template>
  <div>
    <h3 class="mb-4 text-lg font-semibold">{{ t('s3_doc_title') }}</h3>
    <!-- eslint-disable vue/no-v-html -- trusted locale string -->
    <p class="mb-4 text-sm text-slate-500" v-html="t('s3_desc')" />

    <!-- Toggle -->
    <div class="mb-4 flex items-center gap-3">
      <ToggleSwitch
        :model-value="enabled"
        :loading="setS3Mut.isPending.value"
        :label="t('settings.toggle_label', { name: 'S3 API' })"
        @update:model-value="toggle"
      />
      <span class="text-sm font-medium">{{ enabled ? t('enabled') : t('disabled') }}</span>
    </div>
    <p class="mt-1 text-xs text-slate-400">{{ t('settings.toggle_note') }}</p>

    <div class="mt-4 rounded-lg bg-slate-50 p-4 dark:bg-slate-900">
      <p class="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">
        {{ t('settings.connection_info') }}
      </p>
      <ConnectionInfo :label="t('settings.s3_endpoint')" :value="endpoint" />
      <ConnectionInfo :label="t('settings.access_key')" :value="accessKey" />
      <ConnectionInfo :label="t('settings.secret_key')" :value="secretKey" secret />
    </div>

    <!-- Credentials -->
    <div class="w-full max-w-3xl space-y-3">
      <div>
        <label class="mb-1 block text-xs font-medium text-slate-500">{{
          t('s3_access_key')
        }}</label>
        <div class="flex gap-2">
          <input
            v-model="localAccessKey"
            class="flex-1 rounded-lg border border-slate-300 px-3 py-2 text-sm font-mono dark:border-slate-600 dark:bg-slate-700"
          />
          <button
            class="rounded-lg px-2 text-slate-400 hover:text-slate-600"
            @click="copyValue(localAccessKey, 'access')"
          >
            <Check v-if="copied === 'access'" :size="16" class="text-green-500" />
            <Copy v-else :size="16" />
          </button>
        </div>
      </div>
      <div>
        <label class="mb-1 block text-xs font-medium text-slate-500">{{
          t('s3_secret_key')
        }}</label>
        <div class="flex gap-2">
          <input
            v-model="localSecretKey"
            :type="showSecret ? 'text' : 'password'"
            class="flex-1 rounded-lg border border-slate-300 px-3 py-2 text-sm font-mono dark:border-slate-600 dark:bg-slate-700"
          />
          <button
            class="rounded-lg px-2 text-slate-400 hover:text-slate-600"
            @click="showSecret = !showSecret"
          >
            <EyeOff v-if="showSecret" :size="16" />
            <Eye v-else :size="16" />
          </button>
          <button
            class="rounded-lg px-2 text-slate-400 hover:text-slate-600"
            @click="copyValue(localSecretKey, 'secret')"
          >
            <Check v-if="copied === 'secret'" :size="16" class="text-green-500" />
            <Copy v-else :size="16" />
          </button>
        </div>
      </div>
      <button
        class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
        @click="saveCredentials"
      >
        {{ t('save_changes') }}
      </button>
    </div>
  </div>
</template>
