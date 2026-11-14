<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { AlertCircle, Fingerprint, Loader2, LockKeyhole, User } from '@lucide/vue'
import AuthShell from '@/shared/components/AuthShell.vue'
import { api } from '@/shared/api/apiClient'
import { changePassword } from '@/features/settings/api/settingsApi'
import { invalidateSystemStatus } from '@/app/router'

const { t } = useI18n()
const router = useRouter()
const route = useRoute()

const username = ref('')
const password = ref('')
const error = ref('')
const loading = ref(false)
const passkeyLoading = ref(false)

// Forced first-login password change (child accounts, reset passwords).
const mustChangePassword = ref(false)
const newPassword = ref('')
const confirmNewPassword = ref('')
const passkeySupported = typeof window !== 'undefined' && 'PublicKeyCredential' in window

const busy = computed(() => loading.value || passkeyLoading.value)
const nextPath = computed(() => {
  const next = route.query.next
  if (typeof next === 'string' && next.startsWith('/') && !next.startsWith('//')) return next
  return '/'
})

onMounted(async () => {
  try {
    const status = await api.get<{
      admin_exists: boolean
      ready: boolean
      authenticated?: boolean
    }>('/api/system/status')

    if (!status.admin_exists) {
      await router.replace('/v2/setup')
      return
    }
    if (status.authenticated) {
      await router.replace(status.ready ? nextPath.value : '/v2/setup/telegram')
    }
  } catch {
    // Keep the form visible; the login request will surface real errors.
  }
})

async function afterLogin() {
  invalidateSystemStatus()
  await router.replace(nextPath.value)
}

async function handleLogin() {
  if (!username.value.trim() || !password.value) return

  loading.value = true
  error.value = ''

  try {
    const resp = await api.postForm<{ status: string; error?: string }>('/login', {
      username: username.value.trim(),
      password: password.value,
    })

    if (resp.status === 'success') {
      await afterLogin()
    } else if (resp.status === 'force_password_change') {
      // The server already issued a session; only the password change API is
      // allowed until the new password is stored.
      mustChangePassword.value = true
      error.value = ''
      password.value = ''
    } else {
      error.value = resp.error || t('auth.login_failed')
    }
  } catch (e: unknown) {
    const err = e as { status?: number }
    if (err.status === 401) {
      error.value = t('auth.invalid_credentials')
    } else if (err.status === 429) {
      error.value = t('auth.too_many_attempts')
    } else {
      error.value = t('auth.login_failed')
    }
  } finally {
    loading.value = false
  }
}

async function handleForcedPasswordChange() {
  error.value = ''

  if (newPassword.value.length < 6) {
    error.value = t('password_too_short')
    return
  }
  if (newPassword.value !== confirmNewPassword.value) {
    error.value = t('toast_pass_mismatch')
    return
  }

  loading.value = true
  try {
    // force_password_change skips old-password verification server-side.
    await changePassword('', newPassword.value)
    await afterLogin()
  } catch (e: unknown) {
    const err = e as { status?: number; body?: { error?: string } }
    error.value =
      err.body?.error === 'password_too_short' ? t('password_too_short') : t('auth.login_failed')
  } finally {
    loading.value = false
  }
}

function base64UrlToBuffer(value: string): ArrayBuffer {
  const normalized = value.replace(/-/g, '+').replace(/_/g, '/')
  const padded = normalized + '='.repeat((4 - (normalized.length % 4)) % 4)
  const binary = atob(padded)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i)
  return bytes.buffer
}

function bufferToBase64Url(value: ArrayBuffer): string {
  const bytes = new Uint8Array(value)
  let binary = ''
  for (let i = 0; i < bytes.length; i += 1) binary += String.fromCharCode(bytes[i] ?? 0)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

async function handlePasskey() {
  if (!passkeySupported) {
    error.value = t('auth.passkey_not_supported')
    return
  }
  if (busy.value) return

  passkeyLoading.value = true
  error.value = ''

  try {
    const begin = await api.get<{ publicKey: Record<string, unknown> }>(
      '/api/passkey/login/begin',
      username.value.trim() ? { username: username.value.trim() } : undefined,
    )

    const publicKey = begin.publicKey as Record<string, any>
    publicKey.challenge = base64UrlToBuffer(publicKey.challenge as string)
    if (Array.isArray(publicKey.allowCredentials)) {
      publicKey.allowCredentials = (publicKey.allowCredentials as Array<Record<string, any>>).map(
        (credential) => ({ ...credential, id: base64UrlToBuffer(credential.id as string) }),
      )
    }

    const credential = (await navigator.credentials.get({
      publicKey: publicKey as unknown as PublicKeyCredentialRequestOptions,
    })) as PublicKeyCredential | null
    if (!credential) throw new Error(t('auth.passkey_failed'))

    const response = credential.response as AuthenticatorAssertionResponse
    const result = await api.post<{ status: string; error?: string }>('/api/passkey/login/finish', {
      id: credential.id,
      rawId: bufferToBase64Url(credential.rawId),
      type: credential.type,
      response: {
        authenticatorData: bufferToBase64Url(response.authenticatorData),
        clientDataJSON: bufferToBase64Url(response.clientDataJSON),
        signature: bufferToBase64Url(response.signature),
        userHandle: response.userHandle ? bufferToBase64Url(response.userHandle) : null,
      },
    })

    if (result.status === 'success') {
      await afterLogin()
    } else if (result.status === 'force_password_change') {
      error.value = t('auth.force_password_change')
    } else {
      error.value = result.error || t('auth.passkey_failed')
    }
  } catch (e: unknown) {
    const err = e as { name?: string; status?: number; message?: string }
    if (err.name === 'NotAllowedError' || err.name === 'AbortError') return
    error.value = err.status === 401 ? t('auth.invalid_credentials') : err.message || t('auth.passkey_failed')
  } finally {
    passkeyLoading.value = false
  }
}
</script>

<template>
  <AuthShell :title="t('auth.welcome_back')" :subtitle="t('auth.login_subtitle')">
    <form v-if="!mustChangePassword" class="space-y-4" @submit.prevent="handleLogin">
      <label class="block">
        <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
          {{ t('auth.username') }}
        </span>
        <div class="relative">
          <User
            :size="16"
            class="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-slate-400"
          />
          <input
            v-model="username"
            type="text"
            autocomplete="username"
            class="field pl-9"
            :placeholder="t('auth.username')"
          />
        </div>
      </label>

      <label class="block">
        <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
          {{ t('auth.password') }}
        </span>
        <div class="relative">
          <LockKeyhole
            :size="16"
            class="pointer-events-none absolute left-3.5 top-1/2 -translate-y-1/2 text-slate-400"
          />
          <input
            v-model="password"
            type="password"
            autocomplete="current-password"
            class="field pl-9"
            placeholder="••••••••"
          />
        </div>
      </label>

      <p
        v-if="error"
        class="flex items-start gap-2 rounded-xl bg-rose-50 px-3.5 py-2.5 text-sm font-semibold text-rose-600 dark:bg-rose-500/10 dark:text-rose-300"
      >
        <AlertCircle :size="16" class="mt-0.5 shrink-0" />
        {{ error }}
      </p>

      <button
        type="submit"
        class="btn-primary w-full"
        :disabled="busy || !username.trim() || !password"
      >
        <Loader2 v-if="loading" :size="16" class="animate-spin" />
        {{ loading ? t('auth.logging_in') : t('auth.login') }}
      </button>

      <div class="relative flex items-center gap-3 py-1">
        <span class="h-px flex-1 bg-slate-200 dark:bg-white/10" />
        <span class="text-[10px] font-extrabold uppercase tracking-[0.2em] text-slate-400">
          {{ t('auth.or') }}
        </span>
        <span class="h-px flex-1 bg-slate-200 dark:bg-white/10" />
      </div>

      <button type="button" class="btn-outline w-full" :disabled="busy" @click="handlePasskey">
        <Loader2 v-if="passkeyLoading" :size="16" class="animate-spin" />
        <Fingerprint v-else :size="17" />
        {{ passkeyLoading ? t('auth.passkey_loading') : t('auth.passkey_login') }}
      </button>
    </form>

    <!-- Forced password change on first login / after an admin reset -->
    <form v-else class="space-y-4" @submit.prevent="handleForcedPasswordChange">
      <div class="rounded-2xl bg-amber-50 p-4 dark:bg-amber-500/10">
        <h2 class="text-base font-extrabold text-amber-900 dark:text-amber-200">
          {{ t('force_password_change_title') }}
        </h2>
        <p class="mt-0.5 text-sm font-medium text-amber-700/80 dark:text-amber-300/80">
          {{ t('force_password_change_msg') }}
        </p>
      </div>

      <label class="block">
        <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
          {{ t('new_password') }}
        </span>
        <input
          v-model="newPassword"
          type="password"
          autocomplete="new-password"
          class="field"
          placeholder="••••••••"
        />
      </label>

      <label class="block">
        <span class="mb-1.5 block text-xs font-extrabold uppercase tracking-wide text-slate-500 dark:text-slate-400">
          {{ t('confirm_password') }}
        </span>
        <input
          v-model="confirmNewPassword"
          type="password"
          autocomplete="new-password"
          class="field"
          placeholder="••••••••"
        />
      </label>

      <p
        v-if="error"
        class="flex items-start gap-2 rounded-xl bg-rose-50 px-3.5 py-2.5 text-sm font-semibold text-rose-600 dark:bg-rose-500/10 dark:text-rose-300"
      >
        <AlertCircle :size="16" class="mt-0.5 shrink-0" />
        {{ error }}
      </p>

      <button type="submit" class="btn-primary w-full" :disabled="loading || !newPassword">
        <Loader2 v-if="loading" :size="16" class="animate-spin" />
        {{ loading ? t('save_changes') : t('change_password') }}
      </button>
    </form>

    <template #footer>
      <p>{{ t('auth.legacy_login_hint') }}</p>
      <a
        href="/login"
        class="mt-1 inline-block font-extrabold text-primary-600 hover:underline dark:text-primary-400"
      >
        {{ t('auth.legacy_login') }}
      </a>
    </template>
  </AuthShell>
</template>
