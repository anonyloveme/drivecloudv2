<script setup lang="ts">
/**
 * StepPhoneInput — nhập số điện thoại Telegram.
 */
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  loading: boolean
  phone: string
}>()

const emit = defineEmits<{
  'update:phone': [value: string]
  submit: []
  back: []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold">{{ t('setup.phone_title') }}</h2>
    <p class="text-sm text-slate-500">{{ t('setup.phone_desc') }}</p>

    <input
      :value="props.phone"
      type="tel"
      class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
      placeholder="+84912345678"
      @input="emit('update:phone', ($event.target as HTMLInputElement).value)"
      @keydown.enter="emit('submit')"
    />

    <div class="flex gap-3">
      <button
        class="rounded-lg px-4 py-2.5 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
        @click="emit('back')"
      >
        {{ t('setup.back') }}
      </button>
      <button
        class="flex-1 rounded-lg bg-primary-600 px-4 py-2.5 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="props.loading || !props.phone.trim()"
        @click="emit('submit')"
      >
        {{ t('setup.send_code') }}
      </button>
    </div>
  </div>
</template>
