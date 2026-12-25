<script setup lang="ts">
import { nextTick, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowUpFromLine, Check, ChevronDown, Copy, ExternalLink, Link, Shield, X } from '@lucide/vue'
import FileRequestPanel from './FileRequestPanel.vue'
import { useCreateShare } from '../composables/useSharesQuery'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ open: boolean; file: FileItem | null }>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const createShareMut = useCreateShare()
const dialog = ref<HTMLDialogElement | null>(null)
const shareInput = ref<HTMLInputElement | null>(null)
const directInput = ref<HTMLInputElement | null>(null)
const mode = ref<'share' | 'receive'>('share')
const canShowRequests = ref(false)
const shareLink = ref('')
const directLink = ref('')
const requestPanel = ref<InstanceType<typeof FileRequestPanel> | null>(null)
const copied = ref<'share' | 'direct' | null>(null)
const copyFailed = ref(false)
const createFailed = ref(false)
const password = ref('')
const requirePassword = ref(false)
const expiresIn = ref(0)
let revision = 0
let copyTimer: ReturnType<typeof setTimeout> | undefined

const expiryOptions = [
  { hours: 0, key: 'share_expiry_never' },
  { hours: 1, key: 'share_expiry_1h' },
  { hours: 24, key: 'share_expiry_24h' },
  { hours: 168, key: 'share_expiry_7d' },
  { hours: 720, key: 'share_expiry_30d' },
]

function link(prefix: string, token?: string | null) {
  return token ? window.location.origin + '/' + prefix + '/' + token : ''
}

watch([() => props.open, () => props.file?.id], ([open]) => {
  revision++
  clearTimeout(copyTimer)
  mode.value = 'share'
  canShowRequests.value = false
  copied.value = null
  copyFailed.value = false
  createFailed.value = false
  password.value = ''
  requirePassword.value = false
  expiresIn.value = 0
  shareLink.value = open ? link('s', props.file?.share_token) : ''
  directLink.value = open && !props.file?.is_folder ? link('dl', props.file?.direct_token) : ''
}, { immediate: true })

watch([() => props.open, dialog], ([open, element]) => {
  if (!element) return
  if (open && !element.open) element.showModal()
  if (!open && element.open) element.close()
}, { flush: 'post' })

watch(requirePassword, (required) => {
  if (!required) password.value = ''
})
onUnmounted(() => clearTimeout(copyTimer))

function showMode(value: 'share' | 'receive') {
  mode.value = value
  copyFailed.value = false
  if (value === 'receive') canShowRequests.value = true
}

async function createShareLink() {
  const target = props.file
  if (!target || shareLink.value || createShareMut.isPending.value) return
  if (requirePassword.value && !password.value.trim()) return
  const request = revision
  createFailed.value = false
  try {
    const data = await createShareMut.mutateAsync({
      id: target.id,
      password: requirePassword.value ? password.value : undefined,
      expiresIn: expiresIn.value,
    })
    if (request !== revision) return
    shareLink.value = link('s', data.share_token)
    directLink.value = target.is_folder ? '' : link('dl', data.direct_token)
    password.value = ''
    await nextTick()
    if (request === revision && mode.value === 'share') shareInput.value?.focus()
  } catch {
    if (request === revision) createFailed.value = true
  }
}

async function copyLink(kind: 'share' | 'direct') {
  const text = kind === 'share' ? shareLink.value : directLink.value
  if (!text) return
  const request = revision
  copyFailed.value = false
  copied.value = null
  clearTimeout(copyTimer)
  try {
    await navigator.clipboard.writeText(text)
    if (request !== revision) return
    copied.value = kind
    copyTimer = setTimeout(() => (copied.value = null), 2200)
  } catch {
    if (request !== revision) return
    copyFailed.value = true
    const field = kind === 'share' ? shareInput.value : directInput.value
    field?.focus()
    field?.select()
  }
}
</script>

<template>
  <Teleport to="body">
    <dialog
      ref="dialog"
      aria-labelledby="share-dialog-title"
      class="m-auto w-[calc(100%_-_1.5rem)] max-w-lg overflow-visible rounded-2xl bg-transparent p-0 text-slate-900 backdrop:bg-slate-950/55 dark:text-slate-100"
      @cancel.prevent="emit('close')"
      @click.self="emit('close')"
    >
      <div
        v-if="open"
        class="flex max-h-[calc(100dvh_-_1.5rem)] min-w-0 flex-col overflow-hidden rounded-2xl bg-white shadow-2xl ring-1 ring-black/5 sm:max-h-[calc(100dvh_-_3rem)] dark:bg-slate-900 dark:ring-white/15"
      >
        <header class="flex shrink-0 items-start gap-3 border-b border-slate-200 px-4 py-4 sm:px-6 dark:border-slate-800">
          <span class="grid size-11 shrink-0 place-items-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-300">
            <Link :size="20" aria-hidden="true" />
          </span>
          <div class="min-w-0 flex-1">
            <h2 id="share-dialog-title" class="text-lg font-semibold">{{ t('share_modal_title') }}</h2>
            <p v-if="file" class="truncate text-sm text-slate-500 dark:text-slate-400" :title="file.filename">
              {{ file.filename }}
            </p>
          </div>
          <button type="button" :aria-label="t('close')" class="btn-ghost grid size-11 shrink-0 place-items-center !p-0" @click="emit('close')">
            <X :size="19" aria-hidden="true" />
          </button>
        </header>

        <div class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-4 sm:px-6 sm:py-5">
          <div v-if="file?.is_folder" role="group" :aria-label="t('share_ui.mode_label')" class="mb-4 grid grid-cols-2 gap-1 rounded-xl bg-slate-100 p-1 dark:bg-slate-800">
            <button
              type="button"
              :aria-pressed="mode === 'share'"
              :class="mode === 'share' ? 'bg-white text-primary-700 shadow-sm dark:bg-slate-700 dark:text-primary-200' : 'text-slate-600 hover:bg-slate-200 dark:text-slate-300 dark:hover:bg-slate-700'"
              class="flex min-h-11 min-w-0 items-center justify-center gap-2 rounded-lg px-2 py-1.5 text-center text-sm font-semibold"
              @click="showMode('share')"
            >
              <Link :size="15" class="hidden shrink-0 min-[360px]:block" aria-hidden="true" />
              {{ t('share_ui.send_tab') }}
            </button>
            <button
              type="button"
              :aria-pressed="mode === 'receive'"
              :class="mode === 'receive' ? 'bg-white text-primary-700 shadow-sm dark:bg-slate-700 dark:text-primary-200' : 'text-slate-600 hover:bg-slate-200 dark:text-slate-300 dark:hover:bg-slate-700'"
              class="flex min-h-11 min-w-0 items-center justify-center gap-2 rounded-lg px-2 py-1.5 text-center text-sm font-semibold"
              @click="showMode('receive')"
            >
              <ArrowUpFromLine :size="15" class="hidden shrink-0 min-[360px]:block" aria-hidden="true" />
              {{ t('share_ui.receive_tab') }}
            </button>
          </div>

          <div v-show="mode === 'share'" class="space-y-4">
            <p class="rounded-xl bg-slate-50 px-3.5 py-3 text-sm leading-5 text-slate-600 dark:bg-slate-800 dark:text-slate-300">
              {{ t('share_ui.send_help') }}
            </p>

            <form v-if="!shareLink" id="share-link-form" class="space-y-4" @submit.prevent="createShareLink">
              <label class="block text-sm font-medium">
                {{ t('share_expiry_label') }}
                <select v-model.number="expiresIn" class="share-field mt-1.5">
                  <option v-for="opt in expiryOptions" :key="opt.hours" :value="opt.hours">{{ t(opt.key) }}</option>
                </select>
              </label>
              <div class="rounded-xl border border-slate-200 px-3 dark:border-slate-700">
                <label class="flex min-h-11 cursor-pointer items-center gap-2.5 py-1 text-sm font-medium">
                  <input v-model="requirePassword" type="checkbox" class="size-4 shrink-0 accent-primary-600" />
                  <Shield :size="16" class="shrink-0 text-slate-500 dark:text-slate-400" aria-hidden="true" />
                  {{ t('share_password_enable') }}
                </label>
                <label v-if="requirePassword" class="block pb-3 text-sm font-medium">
                  {{ t('share_ui.password') }}
                  <input v-model="password" type="password" required maxlength="72" autocomplete="new-password" class="share-field mt-1.5" />
                </label>
              </div>
              <p v-if="createFailed" class="text-sm text-red-700 dark:text-red-300" role="alert">{{ t('share_ui.create_failed') }}</p>
            </form>

            <div v-else class="space-y-4">
              <div class="rounded-xl border border-slate-200 p-3 dark:border-slate-700">
                <label for="share-link-url" class="mb-1.5 block text-sm font-medium">{{ t('link_share') }}</label>
                <div class="flex min-w-0 flex-col gap-2 min-[400px]:flex-row">
                  <input id="share-link-url" ref="shareInput" :value="shareLink" readonly dir="ltr" class="share-field flex-1" />
                  <button type="button" class="btn-primary min-h-11 shrink-0 justify-center" @click="copyLink('share')">
                    <Check v-if="copied === 'share'" :size="16" aria-hidden="true" />
                    <Copy v-else :size="16" aria-hidden="true" />
                    {{ t(copied === 'share' ? 'done' : 'copy') }}
                  </button>
                </div>
                <a :href="shareLink" target="_blank" rel="noopener noreferrer" class="inline-flex min-h-11 items-center gap-2 text-sm text-primary-700 hover:underline dark:text-primary-300">
                  <ExternalLink :size="15" aria-hidden="true" />
                  {{ t('share_open') }}
                </a>
              </div>
              <details v-if="directLink" class="group rounded-xl border border-slate-200 px-3 dark:border-slate-700">
                <summary class="flex min-h-11 cursor-pointer select-none items-center justify-between gap-2 text-sm font-medium">
                  {{ t('link_direct') }}
                  <ChevronDown :size="16" aria-hidden="true" class="shrink-0 text-slate-500 transition-transform group-open:rotate-180 dark:text-slate-400" />
                </summary>
                <div class="flex min-w-0 flex-col gap-2 pb-3 min-[400px]:flex-row">
                  <input ref="directInput" :value="directLink" readonly dir="ltr" :aria-label="t('link_direct')" class="share-field flex-1" />
                  <button type="button" class="btn-outline min-h-11 shrink-0 justify-center" @click="copyLink('direct')">
                    {{ t(copied === 'direct' ? 'done' : 'copy') }}
                  </button>
                </div>
              </details>
              <p v-if="copyFailed" class="text-sm text-amber-800 dark:text-amber-200" role="status">{{ t('share_ui.copy_manual') }}</p>
              <span v-else-if="copied" role="status" class="sr-only">{{ t('share_ui.copied') }}</span>
            </div>
          </div>

          <FileRequestPanel
            v-if="file?.is_folder && canShowRequests"
            v-show="mode === 'receive'"
            ref="requestPanel"
            :key="file.id"
            :folder-id="file.id"
          />
        </div>

        <footer class="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-slate-200 bg-white px-4 py-3 sm:px-6 dark:border-slate-800 dark:bg-slate-900">
          <button type="button" class="btn-outline min-h-11 justify-center" @click="emit('close')">{{ t('close') }}</button>
          <button
            v-if="mode === 'share' && !shareLink"
            type="submit"
            form="share-link-form"
            class="btn-primary min-h-11 justify-center disabled:opacity-60"
            :disabled="!file || createShareMut.isPending.value || (requirePassword && !password.trim())"
          >
            {{ t(createShareMut.isPending.value ? 'loading' : 'share_ui.create') }}
          </button>
          <button
            v-else-if="mode === 'receive'"
            type="submit"
            form="file-request-form"
            class="btn-primary min-h-11 justify-center disabled:opacity-60"
            :disabled="!requestPanel || requestPanel.busy || requestPanel.loading"
          >
            {{ t(requestPanel?.busy || requestPanel?.loading ? 'loading' : 'file_request.owner.create') }}
          </button>
        </footer>
      </div>
    </dialog>
  </Teleport>
</template>

<style scoped>
@reference "../../../style.css";
.share-field {
  @apply min-h-11 w-full min-w-0 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 focus-visible:border-primary-500 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/35 dark:border-slate-600 dark:bg-slate-950 dark:text-slate-100;
}
</style>
