<script setup lang="ts">
/**
 * GDriveSection — cấu hình OAuth cho Google Drive import.
 *
 * Google Drive cần 3 giá trị lấy từ Google Cloud Console:
 *   client_id, client_secret, redirect_uri
 * Sau khi lưu, admin bấm "Kết nối" để đi qua luồng OAuth của Google.
 */
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Cloud, ExternalLink, Check, AlertTriangle } from '@lucide/vue'
import {
  gdriveOAuthStatus,
  gdriveSetOAuthConfig,
  gdriveOAuthStart,
  gdriveDisconnect,
  gdriveSetApiKey,
  type GDriveOAuthStatus,
} from '@/features/remote/api/remoteApi'

const { t, locale } = useI18n()

const status = ref<GDriveOAuthStatus | null>(null)
const clientId = ref('')
const clientSecret = ref('')
const redirectUri = ref('')
const apiKey = ref('')
const apiKeySaved = ref(false)
const loading = ref(false)
const saving = ref(false)
const msg = ref('')
const err = ref('')

/** Gợi ý redirect URI mặc định dựa trên origin hiện tại. */
const suggestedRedirect = `${window.location.origin}/api/gdrive/oauth/callback`

async function load() {
  loading.value = true
  try {
    status.value = await gdriveOAuthStatus()
    if (!redirectUri.value) redirectUri.value = suggestedRedirect
  } catch {
    /* ignore */
  } finally {
    loading.value = false
  }
}

async function saveConfig() {
  msg.value = ''
  err.value = ''
  if (!clientId.value.trim() || !clientSecret.value.trim() || !redirectUri.value.trim()) {
    err.value = t('gdrive.err_required')
    return
  }
  saving.value = true
  try {
    await gdriveSetOAuthConfig(
      clientId.value.trim(),
      clientSecret.value.trim(),
      redirectUri.value.trim(),
    )
    msg.value = t('gdrive.saved')
    await load()
  } catch (e: unknown) {
    err.value = (e as { body?: { error?: string } }).body?.error ?? 'save_failed'
  } finally {
    saving.value = false
  }
}

async function saveApiKey() {
  msg.value = ''
  err.value = ''
  if (!apiKey.value.trim()) return
  saving.value = true
  try {
    await gdriveSetApiKey(apiKey.value.trim())
    apiKeySaved.value = true
    msg.value = t('gdrive.saved')
    apiKey.value = ''
    await load()
  } catch (e: unknown) {
    err.value = (e as { body?: { error?: string } }).body?.error ?? 'save_failed'
  } finally {
    saving.value = false
  }
}

function connect() {
  window.location.href = gdriveOAuthStart()
}

async function disconnect() {
  saving.value = true
  try {
    await gdriveDisconnect()
    msg.value = t('gdrive.disconnected')
    await load()
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="space-y-5">
    <div class="rounded-xl border border-slate-200 p-5 dark:border-slate-700">
      <div class="mb-1 flex items-center gap-2">
        <Cloud :size="18" class="text-primary-600" />
        <h3 class="text-base font-semibold">{{ t('gdrive.title') }}</h3>
      </div>
      <p class="mb-4 text-sm text-slate-500 dark:text-slate-400">{{ t('gdrive.desc') }}</p>

      <!-- Trạng thái -->
      <div class="mb-4 flex flex-wrap items-center gap-3 text-sm">
        <span class="flex items-center gap-1.5">
          <span
            class="h-2 w-2 rounded-full"
            :class="status?.connected ? 'bg-green-500' : 'bg-slate-400'"
          />
          {{ status?.connected ? t('gdrive.status_connected') : t('gdrive.status_not_connected') }}
        </span>
        <span class="flex items-center gap-1.5">
          <span
            class="h-2 w-2 rounded-full"
            :class="status?.config_complete ? 'bg-green-500' : 'bg-amber-500'"
          />
          {{
            status?.config_complete ? t('gdrive.status_configured') : t('gdrive.status_unconfigured')
          }}
        </span>
      </div>

      <!-- Nút hành động -->
      <p v-if="status?.needs_reconnect" role="status" class="mb-3 rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-200">{{ locale.startsWith('vi') ? 'Kết nối Google cũ chưa được xác minh cho tài khoản này nên không được sử dụng. Cấu hình OAuth đã lưu vẫn giữ nguyên. Bấm Kết nối lại và xác nhận quyền chỉ đọc trên Google.' : 'The previous Google connection is not verified for this account and is not used. Saved OAuth configuration is unchanged. Reconnect and confirm read-only access with Google.' }}</p>
      <div class="flex flex-wrap gap-2">
        <button
          v-if="status?.config_complete && !status?.connected"
          class="flex min-h-11 items-center gap-1.5 rounded-lg bg-primary-600 px-3 py-2 text-sm font-medium text-white hover:bg-primary-700"
          @click="connect"
        >
          <ExternalLink :size="14" />
          {{ status?.needs_reconnect ? (locale.startsWith('vi') ? 'Kết nối lại Google Drive' : 'Reconnect Google Drive') : t('gdrive.connect') }}
        </button>
        <button
          v-if="status?.connected"
          class="rounded-lg border border-slate-300 px-3 py-2 text-sm font-medium hover:bg-slate-50 dark:border-slate-600 dark:hover:bg-slate-800"
          :disabled="saving"
          @click="disconnect"
        >
          {{ t('gdrive.disconnect') }}
        </button>
      </div>
    </div>

    <!-- Hướng dẫn -->
    <div class="rounded-xl border border-slate-200 p-5 dark:border-slate-700">
      <h4 class="mb-2 text-sm font-semibold">{{ t('gdrive.howto_title') }}</h4>
      <ol class="list-inside list-decimal space-y-1.5 text-sm text-slate-600 dark:text-slate-300">
        <li>{{ t('gdrive.howto_1') }}</li>
        <li>{{ t('gdrive.howto_2') }}</li>
        <li>{{ t('gdrive.howto_3') }}</li>
        <li>{{ t('gdrive.howto_4') }}</li>
      </ol>
      <p class="mt-3 text-xs text-slate-500">
        {{ t('gdrive.redirect_hint') }}
        <code class="rounded bg-slate-100 px-1.5 py-0.5 dark:bg-slate-800">{{
          suggestedRedirect
        }}</code>
      </p>
    </div>

    <!-- Form OAuth -->
    <div class="space-y-3 rounded-xl border border-slate-200 p-5 dark:border-slate-700">
      <h4 class="text-sm font-semibold">{{ t('gdrive.oauth_title') }}</h4>

      <div>
        <label class="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-400">
          Client ID
        </label>
        <input
          v-model="clientId"
          class="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-600 dark:bg-slate-700"
          placeholder="123456789-abc.apps.googleusercontent.com"
        />
      </div>

      <div>
        <label class="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-400">
          Client Secret
        </label>
        <input
          v-model="clientSecret"
          type="password"
          class="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-600 dark:bg-slate-700"
          placeholder="GOCSPX-..."
        />
      </div>

      <div>
        <label class="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-400">
          {{ t('gdrive.redirect_uri') }}
        </label>
        <input
          v-model="redirectUri"
          class="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-600 dark:bg-slate-700"
        />
      </div>

      <button
        class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="saving"
        @click="saveConfig"
      >
        {{ saving ? t('saving') : t('save') }}
      </button>
    </div>

    <!-- API key thay thế -->
    <div class="space-y-3 rounded-xl border border-slate-200 p-5 dark:border-slate-700">
      <h4 class="text-sm font-semibold">{{ t('gdrive.apikey_title') }}</h4>
      <p class="text-xs text-slate-500">{{ t('gdrive.apikey_hint') }}</p>
      <div class="flex gap-2">
        <input
          v-model="apiKey"
          type="password"
          class="flex-1 rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-600 dark:bg-slate-700"
          placeholder="AIza..."
        />
        <button
          class="rounded-lg border border-slate-300 px-3 py-2 text-sm font-medium hover:bg-slate-50 disabled:opacity-50 dark:border-slate-600 dark:hover:bg-slate-800"
          :disabled="saving || !apiKey.trim()"
          @click="saveApiKey"
        >
          {{ t('save') }}
        </button>
      </div>
      <p v-if="apiKeySaved" class="flex items-center gap-1.5 text-xs text-green-600">
        <Check :size="13" /> {{ t('gdrive.saved') }}
      </p>
    </div>

    <!-- Thông báo -->
    <p v-if="msg" class="flex items-center gap-1.5 text-sm text-green-600">
      <Check :size="15" /> {{ msg }}
    </p>
    <p v-if="err" class="flex items-center gap-1.5 text-sm text-red-600">
      <AlertTriangle :size="15" /> {{ err }}
    </p>
  </div>
</template>
