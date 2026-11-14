<script setup lang="ts">
/**
 * StepLogGroup — xác minh nhóm Telegram dùng làm kho lưu trữ/log.
 * Bước này bắt buộc trước khi tạo admin (backend VerifyLogGroup từ chối nếu trống).
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Hash, Loader2, ShieldCheck } from '@lucide/vue'

const props = defineProps<{
  loading: boolean
  logGroupId: string
}>()

const emit = defineEmits<{
  'update:logGroupId': [value: string]
  submit: []
  back: []
}>()

const { t } = useI18n()
const showError = ref(false)

watch(
  () => props.logGroupId,
  () => {
    showError.value = false
  },
)

function submit() {
  showError.value = true
  if (!props.logGroupId.trim()) return
  emit('submit')
}
</script>

<template>
  <div class="space-y-4">
    <div>
      <h2 class="text-base font-extrabold text-slate-900 dark:text-white">
        {{ t('setup.log_title') }}
      </h2>
      <p class="mt-1 text-sm font-medium text-slate-500 dark:text-slate-400">
        {{ t('setup.log_desc') }}
      </p>
    </div>

    <label class="block">
      <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
        Log Group ID
      </span>
      <div class="relative">
        <Hash
          :size="16"
          class="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-slate-400"
        />
        <input
          :value="props.logGroupId"
          type="text"
          class="field pl-9 font-mono"
          :placeholder="t('setup.log_placeholder')"
          @keydown.enter="submit"
          @input="emit('update:logGroupId', ($event.target as HTMLInputElement).value)"
        />
      </div>
    </label>

    <p
      v-if="showError && !props.logGroupId.trim()"
      class="rounded-xl bg-rose-50 px-3.5 py-2.5 text-sm font-semibold text-rose-600 dark:bg-rose-500/10 dark:text-rose-300"
    >
      {{ t('setup.log_required') }}
    </p>

    <div class="flex items-start gap-2.5 rounded-2xl bg-primary-50 p-3.5 dark:bg-primary-500/10">
      <ShieldCheck :size="17" class="mt-0.5 shrink-0 text-primary-500 dark:text-primary-300" />
      <p class="text-xs font-medium leading-relaxed text-primary-700/80 dark:text-primary-200/80">
        {{ t('setup.log_hint') }}
      </p>
    </div>

    <div class="flex gap-3">
      <button
        class="rounded-xl px-4 py-2.5 text-sm font-semibold text-slate-600 transition hover:bg-slate-100 disabled:opacity-40 dark:text-slate-300 dark:hover:bg-white/10"
        :disabled="props.loading"
        @click="emit('back')"
      >
        {{ t('setup.back') }}
      </button>
      <button class="btn-primary flex-1" :disabled="props.loading" @click="submit">
        <Loader2 v-if="props.loading" :size="16" class="animate-spin" />
        {{ props.loading ? t('loading') : t('setup.log_verify') }}
      </button>
    </div>
  </div>
</template>
