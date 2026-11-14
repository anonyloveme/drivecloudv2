<script setup lang="ts">
/**
 * StepBotTokens — nhập bot tokens (từ @BotFather).
 */
import { useI18n } from 'vue-i18n'
import { CheckCircle2, XCircle } from '@lucide/vue'
import type { BotVerifyResult } from '../api/setupApi'

const props = defineProps<{
  loading: boolean
  tokens: string
  results: BotVerifyResult[]
}>()

const emit = defineEmits<{
  'update:tokens': [value: string]
  submit: []
  skip: []
  back: []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold">{{ t('setup.bot_title') }}</h2>
    <p class="text-sm text-slate-500">{{ t('setup.bot_desc') }}</p>

    <textarea
      :value="props.tokens"
      rows="4"
      class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm font-mono focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
      placeholder="123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11&#10;987654:XYZ-abc..."
      @input="emit('update:tokens', ($event.target as HTMLTextAreaElement).value)"
    />
    <p class="text-xs text-slate-400">{{ t('setup.bot_help') }}</p>

    <p class="rounded-xl bg-primary-50 px-3.5 py-2.5 text-xs font-semibold leading-relaxed text-primary-700 dark:bg-primary-500/10 dark:text-primary-200">
      {{ t('setup.bot_next_hint') }}
    </p>

    <!-- Results -->
    <div v-if="props.results.length > 0" class="space-y-2">
      <div
        v-for="(r, i) in props.results"
        :key="i"
        class="flex items-center gap-2 rounded-lg px-3 py-2 text-sm"
        :class="
          r.status === 'success'
            ? 'bg-green-50 text-green-700 dark:bg-green-900/20 dark:text-green-300'
            : 'bg-red-50 text-red-700 dark:bg-red-900/20 dark:text-red-400'
        "
      >
        <CheckCircle2 v-if="r.status === 'success'" :size="16" />
        <XCircle v-else :size="16" />
        <span class="truncate font-mono text-xs">{{ r.token.slice(0, 20) }}...</span>
        <span v-if="r.error" class="text-xs">— {{ r.error }}</span>
      </div>
    </div>

    <div class="flex gap-3 pt-2">
      <button
        class="rounded-lg px-4 py-2.5 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
        :disabled="props.loading"
        @click="emit('back')"
      >
        {{ t('setup.back') }}
      </button>
      <button
        class="rounded-lg px-4 py-2.5 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
        :disabled="props.loading"
        @click="emit('skip')"
      >
        {{ t('setup.skip') }}
      </button>
      <button
        class="flex-1 rounded-lg bg-primary-600 px-4 py-2.5 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="props.loading"
        @click="emit('submit')"
      >
        {{ t('setup.verify_bots') }}
      </button>
    </div>
  </div>
</template>
