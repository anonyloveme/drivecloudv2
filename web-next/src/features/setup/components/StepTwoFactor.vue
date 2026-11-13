<script setup lang="ts">
/**
 * StepTwoFactor — nhập mật khẩu 2FA.
 */
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  loading: boolean
  password: string
  transientError: string
}>()

const emit = defineEmits<{
  'update:password': [value: string]
  submit: []
  cancel: []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold">{{ t('setup.two_factor_title') }}</h2>
    <p class="text-sm text-slate-500">{{ t('setup.two_factor_desc') }}</p>

    <div
      v-if="props.transientError === 'PASSWORD_HASH_INVALID'"
      class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20 dark:text-red-400"
    >
      {{ t('setup.two_factor_invalid') }}
    </div>

    <input
      :value="props.password"
      type="password"
      class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
      :placeholder="t('auth.password')"
      @input="emit('update:password', ($event.target as HTMLInputElement).value)"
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
        :disabled="props.loading || !props.password"
        @click="emit('submit')"
      >
        {{ t('setup.verify') }}
      </button>
    </div>
  </div>
</template>
