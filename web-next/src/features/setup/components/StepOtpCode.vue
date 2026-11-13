<script setup lang="ts">
/**
 * StepOtpCode — nhập mã OTP từ Telegram.
 */
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  loading: boolean
  code: string
  transientError: string
}>()

const emit = defineEmits<{
  'update:code': [value: string]
  submit: []
  cancel: []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold">{{ t('setup.otp_title') }}</h2>
    <p class="text-sm text-slate-500">{{ t('setup.otp_desc') }}</p>

    <div
      v-if="props.transientError === 'PHONE_CODE_INVALID'"
      class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20 dark:text-red-400"
    >
      {{ t('setup.otp_invalid') }}
    </div>

    <input
      :value="props.code"
      type="text"
      inputmode="numeric"
      maxlength="6"
      class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-center text-lg font-mono tracking-widest focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
      placeholder="12345"
      @input="emit('update:code', ($event.target as HTMLInputElement).value)"
      @keydown.enter="emit('submit')"
    />

    <div class="flex gap-3">
      <button
        class="rounded-lg px-4 py-2.5 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
        @click="emit('cancel')"
      >
        {{ t('cancel') }}
      </button>
      <button
        class="flex-1 rounded-lg bg-primary-600 px-4 py-2.5 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="props.loading || !props.code.trim()"
        @click="emit('submit')"
      >
        {{ t('setup.verify') }}
      </button>
    </div>
  </div>
</template>
