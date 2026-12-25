<script setup lang="ts">
/**
 * AccountSection — change password + appearance (light / dark / system).
 */
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, KeyRound, MonitorSmartphone, Moon, Sun, type LucideIcon } from '@lucide/vue'
import { useChangePassword, useSetTheme, useUserSettingsQuery } from '../composables/useSettings'
import { useTheme, type ThemeMode } from '@/shared/composables/useTheme'

const { t } = useI18n()
const { data: userSettings } = useUserSettingsQuery()
const changePassMut = useChangePassword()
const setThemeMut = useSetTheme()
const { mode, setMode } = useTheme()

const oldPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const passError = ref('')
const passSuccess = ref(false)

function handleChangePassword() {
  passError.value = ''
  passSuccess.value = false

  if (!oldPassword.value || !newPassword.value) {
    passError.value = t('settings.fill_all_fields')
    return
  }
  if (newPassword.value !== confirmPassword.value) {
    passError.value = t('toast_pass_mismatch')
    return
  }
  if (newPassword.value.length < 4) {
    passError.value = t('settings.password_too_short')
    return
  }

  changePassMut.mutate(
    { oldPassword: oldPassword.value, newPassword: newPassword.value },
    {
      onSuccess: () => {
        passSuccess.value = true
        oldPassword.value = ''
        newPassword.value = ''
        confirmPassword.value = ''
      },
      onError: () => {
        passError.value = t('err_incorrect_old_password')
      },
    },
  )
}

// ── Appearance ──
const themes = computed<Array<{ key: ThemeMode; label: string; icon: LucideIcon }>>(() => [
  { key: 'light', label: t('theme_light'), icon: Sun },
  { key: 'dark', label: t('theme_dark'), icon: Moon },
  { key: 'system', label: t('theme_system'), icon: MonitorSmartphone },
])

watch(
  userSettings,
  (value) => {
    const saved = value?.theme
    if (saved === 'light' || saved === 'dark' || saved === 'system') setMode(saved)
  },
  { immediate: true },
)

function handleThemeChange(theme: ThemeMode) {
  setMode(theme)
  setThemeMut.mutate(theme)
}
</script>

<template>
  <div class="workspace-account-grid min-w-0">
    <!-- Appearance -->
    <div class="min-w-0 rounded-xl border border-slate-200 p-4 dark:border-slate-800">
      <h3 class="mb-1 flex items-center gap-2 text-sm font-extrabold text-slate-800 dark:text-white">
        <Sun :size="16" class="text-primary-500" />
        {{ t('appearance') }}
      </h3>
      <p class="mb-3 text-xs font-semibold text-slate-500 dark:text-slate-400">
        {{ t('appearance_desc') }}
      </p>
      <div class="grid w-full max-w-lg grid-cols-3 gap-2">
        <button
          v-for="theme in themes"
          :key="theme.key"
          class="group relative flex flex-col items-center gap-2 rounded-2xl border-2 px-3 py-4 text-xs font-extrabold transition-all"
          :class="
            mode === theme.key
              ? 'border-primary-400 bg-primary-50/70 text-primary-700 dark:border-primary-400/50 dark:bg-primary-500/10 dark:text-primary-300'
              : 'border-slate-200 text-slate-500 hover:border-slate-300 hover:bg-slate-50 dark:border-white/10 dark:text-slate-400 dark:hover:bg-white/5'
          "
          @click="handleThemeChange(theme.key)"
        >
          <span
            v-if="mode === theme.key"
            class="absolute right-2 top-2 flex h-4 w-4 items-center justify-center rounded-full bg-primary-600 text-white"
          >
            <Check :size="10" :stroke-width="3" />
          </span>
          <span
            class="flex h-9 w-9 items-center justify-center rounded-xl transition-transform group-hover:scale-105"
            :class="
              mode === theme.key
                ? 'bg-primary-600 text-white shadow-md shadow-primary-500/30'
                : 'bg-slate-100 text-slate-500 dark:bg-white/10 dark:text-slate-300'
            "
          >
            <component :is="theme.icon" :size="17" />
          </span>
          {{ theme.label }}
        </button>
      </div>
    </div>

    <!-- Change password -->
    <div class="min-w-0 rounded-xl border border-slate-200 p-4 dark:border-slate-800">
      <h3 class="mb-1 flex items-center gap-2 text-sm font-extrabold text-slate-800 dark:text-white">
        <KeyRound :size="16" class="text-primary-500" />
        {{ t('change_password') }}
      </h3>

      <div class="w-full max-w-md space-y-3">
        <input
          v-model="oldPassword"
          type="password"
          :placeholder="t('old_password')"
          :aria-label="t('old_password')"
          class="field"
        />
        <input
          v-model="newPassword"
          type="password"
          :placeholder="t('new_password')"
          :aria-label="t('new_password')"
          class="field"
        />
        <input
          v-model="confirmPassword"
          type="password"
          :placeholder="t('confirm_password')"
          :aria-label="t('confirm_password')"
          class="field"
          @keydown.enter="handleChangePassword"
        />
        <p v-if="passError" class="text-sm font-bold text-rose-500">{{ passError }}</p>
        <p v-if="passSuccess" class="text-sm font-bold text-emerald-600 dark:text-emerald-400">
          {{ t('toast_pass_changed') }}
        </p>
        <button
          class="btn-primary"
          :disabled="changePassMut.isPending.value"
          @click="handleChangePassword"
        >
          {{ changePassMut.isPending.value ? t('loading') : t('change_password') }}
        </button>
      </div>
    </div>
  </div>
</template>
