<script setup lang="ts">
/**
 * StepLoginMethod — chọn phương thức đăng nhập: Phone hoặc QR.
 */
import { useI18n } from 'vue-i18n'
import { Smartphone, QrCode } from '@lucide/vue'

defineProps<{ loading: boolean }>()
const emit = defineEmits<{
  'select-phone': []
  'select-qr': []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold">{{ t('setup.login_method_title') }}</h2>
    <p class="text-sm text-slate-500">{{ t('setup.login_method_desc') }}</p>

    <div class="grid grid-cols-2 gap-3">
      <button
        class="flex flex-col items-center gap-3 rounded-xl border-2 border-slate-200 p-6 transition-all hover:border-primary-400 hover:bg-primary-50 dark:border-slate-700 dark:hover:border-primary-600 dark:hover:bg-primary-900/20"
        :disabled="loading"
        @click="emit('select-phone')"
      >
        <Smartphone :size="32" class="text-primary-500" />
        <span class="text-sm font-medium">{{ t('setup.phone_login') }}</span>
      </button>

      <button
        class="flex flex-col items-center gap-3 rounded-xl border-2 border-slate-200 p-6 transition-all hover:border-primary-400 hover:bg-primary-50 dark:border-slate-700 dark:hover:border-primary-600 dark:hover:bg-primary-900/20"
        :disabled="loading"
        @click="emit('select-qr')"
      >
        <QrCode :size="32" class="text-primary-500" />
        <span class="text-sm font-medium">{{ t('setup.qr_login') }}</span>
      </button>
    </div>
  </div>
</template>
