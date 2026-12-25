<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useQueryClient } from '@tanstack/vue-query'
import { HOME_QUERY_KEY } from '@/features/home/composables/useHomeQuery'
import { Clock3, Copy, LockKeyhole, RefreshCw, Shield, Upload } from '@lucide/vue'
import { api } from '@/shared/api/apiClient'
import {
  DEFAULT_REQUEST_HOURS, DEFAULT_TOTAL_MIB, DURATION_PRESETS, QUOTA_PRESETS,
  MAX_FILE_MIB, MAX_TOTAL_MIB, buildCreatePayload, buildExpiryPayload,
  maxAllowedFileMiB, quotaMiB, unlimitedTotal, neverExpires, validateCreate, requestSize,
  type QuotaOption,
} from '../utils/fileRequestOptions'

const props = defineProps<{ folderId: number }>()
const { t, locale, n } = useI18n()
const qc = useQueryClient()
const refreshHome = () => { void qc.invalidateQueries({ queryKey: HOME_QUERY_KEY }) }

interface RequestLink {
  token: string
  expires_unix: number
  never_expires?: boolean
  used_bytes: number
  max_total_bytes: number
  unlimited_total?: boolean
  max_file_bytes: number
  password_required: boolean
}
const items = ref<RequestLink[]>([])
const hours = ref(DEFAULT_REQUEST_HOURS)
const quota = ref<QuotaOption>(DEFAULT_TOTAL_MIB)
const customMiB = ref(1024)
const maxFileMiB = ref(MAX_FILE_MIB)
const password = ref('')
const status = ref('')
const failed = ref(false)
const pendingDelete = ref('')
const editingToken = ref('')
const editingDuration = ref<number | null>(null)
const busy = ref(false)
const loading = ref(true)
defineExpose({ busy, loading })
const base = () => '/api/folders/' + props.folderId + '/file-requests'
const link = (token: string) => window.location.origin + '/r/' + encodeURIComponent(token)
const date = (unix: number) => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(unix * 1000)
function humanSize(bytes: number) {
  const size = requestSize(bytes)
  return size.invalid ? '—' : n(size.value, { maximumFractionDigits: size.unit === 'B' ? 0 : 1 }) + ' ' + size.unit
}
watch([quota, customMiB], () => {
  const limit = maxAllowedFileMiB(quotaMiB(quota.value, customMiB.value))
  if (maxFileMiB.value > limit) maxFileMiB.value = limit
})
function expiryLabel(item: RequestLink) {
  return neverExpires(item) ? t('file_request.owner.expiry_never') : t('file_request.owner.expires', { date: date(item.expires_unix) })
}
function notify(key: string, isError = false) {
  status.value = key
  failed.value = isError
}

async function load() {
  loading.value = true
  try {
    items.value = await api.get<RequestLink[]>(base())
  } catch (error) {
    if ((error as { status?: number } | null)?.status === 404) {
      items.value = []
      refreshHome()
    }
    notify('load_failed', true)
  } finally {
    loading.value = false
  }
}

async function create() {
  if (busy.value || loading.value) return
  if (editingToken.value || pendingDelete.value) {
    notify('finish_edit_first', true)
    return
  }
  const options = {
    hours: hours.value,
    quota: quota.value,
    customMiB: customMiB.value,
    maxFileMiB: maxFileMiB.value,
    password: password.value,
  }
  const invalid = validateCreate(options)
  if (invalid) {
    notify(invalid, true)
    return
  }
  busy.value = true
  notify('')
  try {
    await api.post(base(), buildCreatePayload(options))
    refreshHome()
    password.value = ''
    notify('created')
    await load()
  } catch {
    notify('create_failed', true)
  } finally {
    busy.value = false
  }
}

function beginExpiryEdit(item: RequestLink) {
  if (busy.value) return
  notify('')
  pendingDelete.value = ''
  editingToken.value = item.token
  // Require a deliberate choice: opening edit never changes any existing link.
  editingDuration.value = null
}
function cancelExpiryEdit() {
  if (!busy.value) {
    editingToken.value = ''
    editingDuration.value = null
  }
}
async function changeExpiry(item: RequestLink) {
  if (busy.value || editingToken.value !== item.token || editingDuration.value === null) return
  busy.value = true
  notify('')
  try {
    const response = await api.patch<{ token: string; expires_unix: number; never_expires?: boolean }>(
      '/api/file-requests/' + encodeURIComponent(item.token),
      buildExpiryPayload(editingDuration.value),
    )
    if (response.token !== item.token) throw new Error('unexpected_token')
    // Only expiry may change; keep quota, usage, password and link itself.
    items.value = items.value.map((row) => row.token === item.token
      ? { ...row, expires_unix: response.expires_unix, never_expires: neverExpires(response) }
      : row)
    editingToken.value = ''
    editingDuration.value = null
    notify('expiry_updated')
    refreshHome()
    await load()
  } catch (error) {
    if ((error as { status?: number } | null)?.status === 404) {
      items.value = items.value.filter((row) => row.token !== item.token)
      editingToken.value = ''
      editingDuration.value = null
      notify('expiry_inactive', true)
      refreshHome()
    } else {
      notify('expiry_failed', true)
    }
  } finally {
    busy.value = false
  }
}

async function revoke(token: string) {
  if (busy.value || pendingDelete.value !== token) return
  busy.value = true
  notify('')
  try {
    await api.del('/api/file-requests/' + encodeURIComponent(token))
    pendingDelete.value = ''
    notify('revoked')
    refreshHome()
    await load()
  } catch (error) {
    if ((error as { status?: number } | null)?.status === 404) {
      items.value = items.value.filter((row) => row.token !== token)
      pendingDelete.value = ''
      refreshHome()
    }
    notify('revoke_failed', true)
  } finally {
    busy.value = false
  }
}

function beginRevoke(item: RequestLink) {
  if (busy.value) return
  editingToken.value = ''
  editingDuration.value = null
  pendingDelete.value = item.token
  notify('')
}

async function copy(token: string, event: MouseEvent) {
  const field = (event.currentTarget as HTMLElement).closest('[data-request-link]')?.querySelector('input')
  try {
    await navigator.clipboard.writeText(link(token))
    notify('copied')
  } catch {
    notify('copy_manual')
    field?.focus()
    field?.select()
  }
}

onMounted(load)
</script>

<template>
  <section class="space-y-4">
    <div class="flex gap-2.5 rounded-xl bg-primary-50 px-3.5 py-3 text-sm leading-5 text-primary-900 dark:bg-primary-500/15 dark:text-primary-100">
      <Upload :size="17" class="mt-0.5 shrink-0" aria-hidden="true" />
      <p>{{ t('file_request.owner.description') }}</p>
    </div>
    <form id="file-request-form" class="space-y-3" @submit.prevent="create">
      <div class="grid grid-cols-1 gap-3 min-[400px]:grid-cols-2">
        <label class="block min-w-0 text-sm font-medium">
          {{ t('file_request.owner.duration') }}
          <select v-model="hours" class="request-field mt-1.5">
            <option v-for="choice in DURATION_PRESETS" :key="choice.value" :value="choice.value">
              {{ t('file_request.duration.' + choice.key) }}
            </option>
          </select>
        </label>
        <label class="block min-w-0 text-sm font-medium">
          {{ t('file_request.owner.total_quota') }}
          <select v-model="quota" class="request-field mt-1.5">
            <option :value="0">{{ t('file_request.owner.unlimited') }}</option>
            <option v-for="preset in QUOTA_PRESETS" :key="preset" :value="preset">{{ preset / 1024 }} GiB</option>
            <option value="custom">{{ t('file_request.owner.custom') }}</option>
          </select>
        </label>
        <label v-if="quota === 'custom'" class="block min-w-0 text-sm font-medium min-[400px]:col-span-2">
          {{ t('file_request.owner.custom_mib') }}
          <input v-model.number="customMiB" type="number" min="1" :max="MAX_TOTAL_MIB" step="1" required class="request-field mt-1.5" />
          <span class="mt-1 block text-xs font-normal text-slate-500 dark:text-slate-400">{{ t('file_request.owner.custom_hint') }}</span>
        </label>
        <label class="block min-w-0 text-sm font-medium">
          {{ t('file_request.owner.file_mib') }}
          <input v-model.number="maxFileMiB" type="number" min="1" step="1" :max="maxAllowedFileMiB(quotaMiB(quota, customMiB))" required class="request-field mt-1.5" />
        </label>
        <label class="block min-w-0 text-sm font-medium">
          {{ t('file_request.owner.optional_password') }}
          <input v-model="password" maxlength="72" type="password" autocomplete="new-password" class="request-field mt-1.5" />
        </label>
      </div>
      <div class="flex items-start gap-2 rounded-lg bg-slate-100 p-2.5 text-xs leading-5 text-slate-600 dark:bg-slate-800 dark:text-slate-200">
        <Shield :size="16" class="mt-0.5 shrink-0 text-slate-500 dark:text-slate-300" aria-hidden="true" />
        <p>{{ t('file_request.owner.safety_limits') }}</p>
      </div>
    </form>

    <p v-if="status && !(status === 'expiry_failed' && editingToken)" class="rounded-lg px-3 py-2 text-sm" :class="failed ? 'bg-red-50 text-red-800 dark:bg-red-500/15 dark:text-red-200' : 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-200'" :role="failed ? 'alert' : 'status'">
      {{ t('file_request.owner.' + status) }}
    </p>

    <div class="space-y-2 border-t border-slate-200 pt-3 dark:border-slate-800">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{{ t('file_request.owner.active_links') }}</h3>
        <button type="button" :disabled="busy || loading" class="btn-outline min-h-11 !px-2.5" @click="load">
          <RefreshCw :size="15" :class="loading ? 'animate-spin' : ''" aria-hidden="true" />{{ t('file_request.owner.refresh_links') }}
        </button>
      </div>
      <p v-if="loading" class="text-sm text-slate-600 dark:text-slate-300" role="status">{{ t('loading') }}</p>
      <p v-else-if="!items.length && !failed" class="text-sm text-slate-600 dark:text-slate-300">{{ t('file_request.owner.empty') }}</p>

      <div v-for="item in items" :key="item.token" data-request-link class="space-y-3 rounded-xl border border-slate-200 p-3 dark:border-slate-700">
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-600 dark:text-slate-300">
          <p class="flex min-w-0 items-center gap-1.5"><Clock3 :size="13" class="shrink-0" aria-hidden="true" />{{ expiryLabel(item) }}</p>
          <span v-if="item.password_required" class="inline-flex items-center gap-1 rounded-full bg-slate-100 px-2 py-1 font-medium dark:bg-slate-800">
            <LockKeyhole :size="12" aria-hidden="true" />
            {{ t('file_request.owner.protected') }}
          </span>
        </div>
        <div class="space-y-1 text-xs text-slate-600 dark:text-slate-300">
          <p v-if="unlimitedTotal(item)">
            {{ t('file_request.owner.usage_unlimited', { used: humanSize(item.used_bytes) }) }}
          </p>
          <template v-else>
            <p>{{ t('file_request.owner.usage_bounded', { used: humanSize(item.used_bytes), total: humanSize(item.max_total_bytes) }) }}</p>
            <div class="h-1.5 overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800" aria-hidden="true">
              <div class="h-full bg-primary-600" :style="{ width: Math.min(100, Math.max(0, item.used_bytes / item.max_total_bytes * 100)) + '%' }"></div>
            </div>
          </template>
          <p>{{ t('file_request.owner.per_file', { max: humanSize(item.max_file_bytes) }) }}</p>
        </div>
        <div class="flex min-w-0 flex-col gap-2 min-[400px]:flex-row">
          <input :value="link(item.token)" :aria-label="t('file_request.owner.link')" readonly dir="ltr" class="request-field flex-1" />
          <button type="button" class="btn-outline min-h-11 shrink-0 justify-center" @click="copy(item.token, $event)">
            <Copy :size="15" aria-hidden="true" />
            {{ t('copy') }}
          </button>
        </div>

        <div v-if="editingToken === item.token" class="space-y-2 rounded-lg bg-slate-100 p-2.5 dark:bg-slate-800">
          <form class="space-y-2" @submit.prevent="changeExpiry(item)">
            <label class="block text-sm font-medium">
              {{ t('file_request.owner.new_duration') }}
              <select v-model="editingDuration" required class="request-field mt-1.5" :disabled="busy">
                <option :value="null" disabled>{{ t('file_request.owner.choose_duration') }}</option>
                <option v-for="choice in DURATION_PRESETS" :key="choice.value" :value="choice.value">{{ t('file_request.duration.' + choice.key) }}</option>
              </select>
            </label>
            <p class="text-xs leading-5 text-slate-600 dark:text-slate-300">{{ t('file_request.owner.edit_hint') }}</p>
            <p v-if="status === 'expiry_failed'" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t('file_request.owner.expiry_failed') }}</p>
            <div class="flex flex-wrap justify-end gap-2">
              <button type="button" :disabled="busy" class="btn-outline min-h-11" @click="cancelExpiryEdit">{{ t('cancel') }}</button>
              <button type="submit" :disabled="busy || editingDuration === null" class="btn-primary min-h-11">{{ t(busy ? 'loading' : 'file_request.owner.save_expiry') }}</button>
            </div>
          </form>
        </div>
        <div v-else-if="pendingDelete === item.token" class="flex flex-wrap items-center justify-end gap-2">
          <p class="w-full text-sm text-red-700 dark:text-red-300">{{ t('file_request.owner.revoke_prompt') }}</p>
          <button type="button" :disabled="busy" class="btn-outline min-h-11" @click="pendingDelete = ''">{{ t('cancel') }}</button>
          <button type="button" :disabled="busy" class="min-h-11 rounded-lg bg-red-700 px-3 py-2 text-sm font-semibold text-white hover:bg-red-800 disabled:opacity-60" @click="revoke(item.token)">
            {{ t('file_request.owner.revoke') }}
          </button>
        </div>
        <div v-else class="flex flex-wrap justify-end gap-2">
          <button type="button" :disabled="busy" class="btn-outline min-h-11" @click="beginExpiryEdit(item)"><Clock3 :size="15" aria-hidden="true" />{{ t('file_request.owner.edit_expiry') }}</button>
          <button type="button" :disabled="busy" class="min-h-11 rounded-lg px-2 text-sm font-medium text-red-700 hover:bg-red-50 disabled:opacity-60 dark:text-red-300 dark:hover:bg-red-500/15" @click="beginRevoke(item)">
            {{ t('file_request.owner.revoke') }}
          </button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
@reference "../../../style.css";
.request-field {
  @apply min-h-11 w-full min-w-0 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 focus-visible:border-primary-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/35 dark:border-slate-600 dark:bg-slate-950 dark:text-slate-100;
}
</style>
