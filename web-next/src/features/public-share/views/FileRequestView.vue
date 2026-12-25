<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { CheckCircle2, Upload } from '@lucide/vue'
import { neverExpires, requestSize, unlimitedTotal } from '@/features/share/utils/fileRequestOptions'

const { t, locale, n } = useI18n()
const token = String(useRoute().params.token)
const base = '/r/' + encodeURIComponent(token)
const meta = ref<{ password_required: boolean; max_file_bytes: number; max_total_bytes: number; unlimited_total?: boolean; expires_unix?: number; never_expires?: boolean; ready: boolean } | null>(null)
const password = ref('')
const session = ref('')
const files = ref<File[]>([])
const fileInput = ref<HTMLInputElement | null>(null)
const busy = ref(false)
const loading = ref(true)
const status = ref<{ key: string; name?: string } | null>(null)
const results = ref<{ name: string; state: 'received' | 'size' | 'failed' | 'uncertain' }[]>([])
function humanSize(bytes: number) {
  const size = requestSize(bytes)
  return size.invalid ? '—' : n(size.value, { maximumFractionDigits: size.unit === 'B' ? 0 : 1 }) + ' ' + size.unit
}
function expiryDate(unix: number) {
  return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(unix * 1000)
}

function changeLanguage(event: Event) {
  const choice = (event.target as HTMLSelectElement).value
  if (choice !== 'vi' && choice !== 'en') return
  locale.value = choice
  localStorage.setItem('locale', choice)
  document.documentElement.lang = choice
  document.documentElement.removeAttribute('dir')
}

async function load() {
  try {
    const response = await fetch(base + '/meta', { cache: 'no-store' })
    if (!response.ok) throw new Error()
    meta.value = await response.json()
  } catch {
    status.value = { key: 'unavailable' }
  } finally {
    loading.value = false
  }
}

async function unlock() {
  if (busy.value) return
  busy.value = true
  try {
    const response = await fetch(base + '/verify', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password: password.value }),
    })
    if (!response.ok) throw new Error()
    session.value = (await response.json()).session
    password.value = ''
    status.value = null
  } catch {
    status.value = { key: 'unlock_failed' }
  } finally {
    busy.value = false
  }
}

function select(event: Event) {
  files.value = Array.from((event.target as HTMLInputElement).files ?? [])
  results.value = []
  status.value = null
}

async function send() {
  if (busy.value || !meta.value || !files.value.length) return
  busy.value = true
  results.value = []
  try {
    for (const file of files.value) {
      const name = file.name
      if (file.size < 1 || file.size > meta.value.max_file_bytes) {
        results.value.push({ name, state: 'size' })
        continue
      }
      status.value = { key: 'sending', name }
      try {
        const response = await fetch(base + '/upload?filename=' + encodeURIComponent(name), {
          method: 'POST',
          headers: {
            'X-File-Request-Upload': '1',
            'X-File-Request-Session': session.value,
            'Content-Type': 'application/octet-stream',
          },
          body: file,
        })
        results.value.push({ name, state: response.status === 201 ? 'received' : 'failed' })
      } catch {
        results.value.push({ name, state: 'uncertain' })
      }
    }
    status.value = { key: 'finished' }
    files.value = []
    if (fileInput.value) fileInput.value.value = ''
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>

<template>
  <main class="min-h-dvh bg-slate-100 px-4 py-6 sm:py-12 dark:bg-slate-950">
    <section class="mx-auto max-w-lg rounded-2xl bg-white p-4 shadow-sm ring-1 ring-slate-200 sm:p-6 dark:bg-slate-900 dark:ring-slate-800">
      <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        <span class="grid size-11 place-items-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200">
          <Upload :size="21" aria-hidden="true" />
        </span>
        <select :value="locale" :aria-label="t('file_request.guest.language')" class="min-h-11 max-w-full rounded-lg border border-slate-300 bg-white px-2.5 text-sm dark:border-slate-700 dark:bg-slate-950" @change="changeLanguage">
          <option v-if="locale !== 'vi' && locale !== 'en'" :value="locale">{{ locale }}</option>
          <option value="vi">Tiếng Việt</option>
          <option value="en">English</option>
        </select>
      </div>

      <h1 class="text-2xl font-semibold text-slate-900 dark:text-slate-100">{{ t('file_request.guest.title') }}</h1>
      <p class="mt-2 text-sm leading-5 text-slate-600 dark:text-slate-300">{{ t('file_request.guest.description') }}</p>

      <p v-if="loading" class="mt-4 text-sm" role="status">{{ t('loading') }}</p>
      <template v-else-if="meta">
        <p class="mt-4 rounded-xl bg-slate-100 p-3 text-sm leading-5 text-slate-700 dark:bg-slate-800 dark:text-slate-200">
          {{ unlimitedTotal(meta)
            ? t('file_request.guest.limit_unlimited', { file: humanSize(meta.max_file_bytes) })
            : t('file_request.guest.limit_bounded', { file: humanSize(meta.max_file_bytes), total: humanSize(meta.max_total_bytes) }) }}
        </p>
        <p v-if="neverExpires(meta) || (meta.expires_unix != null && meta.expires_unix > 0)" class="mt-2 text-xs text-slate-500 dark:text-slate-400">
          {{ neverExpires(meta) ? t('file_request.guest.expiry_never') : t('file_request.guest.expiry_date', { date: expiryDate(meta.expires_unix!) }) }}
        </p>
        <p v-if="!meta.ready" class="mt-4 text-sm text-amber-800 dark:text-amber-200">{{ t('file_request.guest.storage_wait') }}</p>

        <form v-else-if="meta.password_required && !session" class="mt-5 space-y-3" @submit.prevent="unlock">
          <label class="block text-sm font-medium">
            {{ t('share_ui.password') }}
            <input v-model="password" type="password" required maxlength="72" autocomplete="off" class="mt-1.5 min-h-11 w-full min-w-0 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus-visible:ring-2 focus-visible:ring-primary-500/50 dark:border-slate-600 dark:bg-slate-950" />
          </label>
          <button type="submit" :disabled="busy" class="btn-primary min-h-11 w-full justify-center disabled:opacity-60 sm:w-auto">
            {{ t(busy ? 'loading' : 'file_request.guest.unlock') }}
          </button>
        </form>

        <div v-else class="mt-5 space-y-3">
          <label class="flex min-h-11 cursor-pointer items-center justify-center gap-2 rounded-lg border border-dashed border-slate-400 px-3 text-center text-sm font-medium text-primary-800 hover:bg-primary-50 focus-within:ring-2 focus-within:ring-primary-500/50 dark:border-slate-600 dark:text-primary-200 dark:hover:bg-primary-500/15" :class="busy ? 'pointer-events-none opacity-60' : ''">
            <Upload :size="16" class="shrink-0" aria-hidden="true" />
            {{ t('file_request.guest.pick') }}
            <input ref="fileInput" type="file" multiple :disabled="busy" class="sr-only" @change="select" />
          </label>
          <template v-if="files.length">
            <h2 class="text-sm font-semibold">{{ t('file_request.guest.selected', { count: n(files.length) }) }}</h2>
            <ul class="max-h-40 space-y-1 overflow-y-auto rounded-lg bg-slate-100 p-3 text-sm dark:bg-slate-800">
              <li v-for="(file, index) in files" :key="index" class="break-all">
                <bdi>{{ file.name }}</bdi>
              </li>
            </ul>
          </template>
          <button type="button" :disabled="busy || !files.length" class="btn-primary min-h-11 w-full justify-center disabled:opacity-60 sm:w-auto" @click="send">
            {{ t(busy ? 'loading' : 'file_request.guest.send') }}
          </button>
        </div>
      </template>

      <p v-if="status" role="status" class="mt-4 break-words text-sm text-slate-700 dark:text-slate-200">
        {{ t('file_request.guest.' + status.key, { name: status.name ?? '' }) }}
      </p>
      <ul v-if="results.length" class="mt-3 space-y-2 text-sm">
        <li v-for="(result, index) in results" :key="index" class="flex min-w-0 items-start gap-2 rounded-lg bg-slate-100 p-2.5 dark:bg-slate-800">
          <CheckCircle2 v-if="result.state === 'received'" :size="16" class="mt-0.5 shrink-0 text-green-700 dark:text-green-300" aria-hidden="true" />
          <div class="min-w-0 break-words">
            <bdi class="font-medium">{{ result.name }}</bdi>
            <p>{{ t('file_request.guest.result.' + result.state) }}</p>
          </div>
        </li>
      </ul>
    </section>
  </main>
</template>
