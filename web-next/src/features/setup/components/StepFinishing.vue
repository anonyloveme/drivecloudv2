<script setup lang="ts">
/**
 * StepFinishing — hiển thị khi đang restart và chờ system ready.
 * `done` được truyền từ wizard để tránh tạo state machine thứ hai.
 */
import { useI18n } from 'vue-i18n'
import { ArrowRight, CheckCircle2, Loader2 } from '@lucide/vue'

defineProps<{ done: boolean }>()

const { t } = useI18n()

function enter() {
  window.location.href = '/'
}
</script>

<template>
  <div class="flex flex-col items-center gap-4 py-8 text-center">
    <template v-if="done">
      <CheckCircle2 :size="48" class="text-emerald-500" />
      <h2 class="text-lg font-extrabold text-emerald-700 dark:text-emerald-300">
        {{ t('setup.complete_title') }}
      </h2>
      <p class="max-w-sm text-sm font-medium text-slate-500 dark:text-slate-400">
        {{ t('setup.complete_desc') }}
      </p>
      <button class="btn-primary mt-2" @click="enter">
        {{ t('setup.done_enter') }}
        <ArrowRight :size="16" />
      </button>
    </template>
    <template v-else>
      <Loader2 :size="48" class="animate-spin text-primary-500" />
      <h2 class="text-lg font-extrabold text-slate-800 dark:text-white">
        {{ t('setup.finishing_title') }}
      </h2>
      <p class="max-w-sm text-sm font-medium text-slate-500 dark:text-slate-400">
        {{ t('setup.finishing_desc') }}
      </p>
    </template>
  </div>
</template>
