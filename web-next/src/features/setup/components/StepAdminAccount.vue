<script setup lang="ts">
/**
 * StepAdminAccount — tạo tài khoản quản trị SAU khi bot đã được xác minh.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2, ShieldCheck, UserPlus } from '@lucide/vue'

const props = defineProps<{
  loading: boolean
  username: string
  password: string
  confirm: string
}>()

const emit = defineEmits<{
  'update:username': [value: string]
  'update:password': [value: string]
  'update:confirm': [value: string]
  submit: []
}>()

const { t } = useI18n()
const showError = ref(false)

const validationError = computed(() => {
  if (props.username.trim().length < 3) return t('setup.account_username_short')
  if (props.password.length < 6) return t('setup.account_password_short')
  if (props.password !== props.confirm) return t('setup.account_mismatch')
  return ''
})

watch(
  () => [props.username, props.password, props.confirm],
  () => {
    showError.value = false
  },
)

function submit() {
  showError.value = true
  if (!validationError.value) emit('submit')
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex items-start gap-3 rounded-2xl bg-emerald-50 p-4 dark:bg-emerald-500/10">
      <ShieldCheck :size="20" class="mt-0.5 shrink-0 text-emerald-600 dark:text-emerald-300" />
      <div>
        <h2 class="text-base font-extrabold text-emerald-900 dark:text-emerald-200">
          {{ t('setup.account_title') }}
        </h2>
        <p class="mt-0.5 text-sm font-medium text-emerald-700/80 dark:text-emerald-300/80">
          {{ t('setup.account_desc') }}
        </p>
      </div>
    </div>

    <div class="grid gap-4 sm:grid-cols-2">
      <label class="block sm:col-span-2">
        <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
          {{ t('setup.account_username') }}
        </span>
        <input
          :value="props.username"
          type="text"
          autocomplete="username"
          class="field"
          :placeholder="t('auth.username')"
          @input="emit('update:username', ($event.target as HTMLInputElement).value)"
        />
      </label>

      <label class="block">
        <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
          {{ t('setup.account_password') }}
        </span>
        <input
          :value="props.password"
          type="password"
          autocomplete="new-password"
          class="field"
          placeholder="••••••••"
          @input="emit('update:password', ($event.target as HTMLInputElement).value)"
        />
      </label>

      <label class="block">
        <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
          {{ t('setup.account_confirm') }}
        </span>
        <input
          :value="props.confirm"
          type="password"
          autocomplete="new-password"
          class="field"
          placeholder="••••••••"
          @keydown.enter="submit"
          @input="emit('update:confirm', ($event.target as HTMLInputElement).value)"
        />
      </label>
    </div>

    <p
      v-if="showError && validationError"
      class="rounded-xl bg-rose-50 px-3.5 py-2.5 text-sm font-semibold text-rose-600 dark:bg-rose-500/10 dark:text-rose-300"
    >
      {{ validationError }}
    </p>

    <p class="text-xs font-medium text-slate-400">{{ t('setup.account_note') }}</p>

    <button class="btn-primary w-full" :disabled="props.loading" @click="submit">
      <Loader2 v-if="props.loading" :size="16" class="animate-spin" />
      <UserPlus v-else :size="16" />
      {{ props.loading ? t('setup.account_creating') : t('setup.account_submit') }}
    </button>
  </div>
</template>
