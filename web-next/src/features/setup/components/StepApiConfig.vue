<script setup lang="ts">
/**
 * StepApiConfig — bước 1: cấu hình Telegram API ID + Hash.
 */
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  loading: boolean
  hasDefaultApi: boolean
  apiId: string
  apiHash: string
  siteUrl: string
}>()

const emit = defineEmits<{
  'update:apiId': [value: string]
  'update:apiHash': [value: string]
  'update:siteUrl': [value: string]
  submit: []
  'use-default': []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold">{{ t('setup.api_config_title') }}</h2>
    <p class="text-sm text-slate-500">{{ t('setup.api_config_desc') }}</p>

    <div>
      <label class="mb-1 block text-sm font-medium">{{ t('setup.api_id') }}</label>
      <input
        :value="props.apiId"
        type="number"
        class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
        placeholder="12345678"
        @input="emit('update:apiId', ($event.target as HTMLInputElement).value)"
      />
    </div>

    <div>
      <label class="mb-1 block text-sm font-medium">{{ t('setup.api_hash') }}</label>
      <input
        :value="props.apiHash"
        type="text"
        class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
        placeholder="abcdef1234567890abcdef1234567890"
        @input="emit('update:apiHash', ($event.target as HTMLInputElement).value)"
      />
    </div>

    <div>
      <label class="mb-1 block text-sm font-medium"
        >{{ t('setup.site_url') }} ({{ t('common.optional') }})</label
      >
      <input
        :value="props.siteUrl"
        type="text"
        class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
        placeholder="https://drive.example.com"
        @input="emit('update:siteUrl', ($event.target as HTMLInputElement).value)"
      />
    </div>

    <p class="text-xs text-slate-400">
      {{ t('setup.api_config_help') }}
      <a href="https://my.telegram.org/apps" target="_blank" class="text-primary-600 underline"
        >my.telegram.org</a
      >
    </p>

    <div class="flex gap-3 pt-2">
      <button
        v-if="props.hasDefaultApi"
        class="flex-1 rounded-lg border border-primary-300 px-4 py-2.5 text-sm font-medium text-primary-600 transition hover:bg-primary-50 disabled:opacity-50 dark:border-primary-700 dark:text-primary-400 dark:hover:bg-primary-900/20"
        :disabled="props.loading"
        @click="emit('use-default')"
      >
        {{ t('setup.use_default') }}
      </button>
      <button
        class="flex-1 rounded-lg bg-primary-600 px-4 py-2.5 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="props.loading || !props.apiId || !props.apiHash"
        @click="emit('submit')"
      >
        {{ t('setup.next') }}
      </button>
    </div>
  </div>
</template>
