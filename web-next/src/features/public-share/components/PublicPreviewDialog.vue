<script setup lang="ts">
import { onMounted, onUnmounted, ref, shallowRef, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { Download, ExternalLink, File, X } from '@lucide/vue'
import { previewKind } from '../utils/publicShare'
import { mediaFailureText, mediaPlaybackFailure, type MediaPlaybackFailure } from '@/features/media/utils/mediaPlayback'

const props = defineProps<{
  filename: string
  mime?: string | null
  size: number
  source: string
  download: string
}>()
const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const dialog = ref<HTMLDialogElement | null>(null)
const kind = previewKind(props.mime, props.filename)
const loading = ref(false)
const failure = ref('')
const mediaFailure = ref<MediaPlaybackFailure | null>(null)
const content = ref('')
const truncated = ref(false)
const objectUrl = ref('')
const officeViewer = shallowRef<Component | null>(null)
const version = ref(0)
let controller: AbortController | undefined
const TEXT_LIMIT = 1024 * 1024
const DOCUMENT_LIMIT = 32 * 1024 * 1024

/** Bound downloaded preview data even if metadata or response length is wrong. */
async function readBounded(response: Response, limit: number, allowTruncate: boolean) {
  const reader = response.body?.getReader()
  if (!reader) throw new Error('preview_failed')
  const chunks: Uint8Array[] = []
  let total = 0
  let cut = false
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      if (!value) continue
      const room = limit - total
      if (value.byteLength > room) {
        if (!allowTruncate) throw new Error('preview_too_large')
        if (room > 0) chunks.push(value.slice(0, room))
        total += Math.max(0, room)
        cut = true
        break
      }
      chunks.push(value)
      total += value.byteLength
    }
  } finally {
    try { await reader.cancel() } catch { /* connection already closed */ }
  }
  const buffer = new ArrayBuffer(total)
  const output = new Uint8Array(buffer)
  let offset = 0
  for (const chunk of chunks) { output.set(chunk, offset); offset += chunk.length }
  return { buffer, cut }
}

function clearPreview() {
  if (objectUrl.value) URL.revokeObjectURL(objectUrl.value)
  objectUrl.value = ''
  content.value = ''
  truncated.value = false
  officeViewer.value = null
}
async function loadPreview() {
  controller?.abort()
  clearPreview()
  failure.value = ''
  mediaFailure.value = null
  version.value++
  if (!kind) { failure.value = 'preview_failed'; return }
  if (!['pdf', 'office', 'text'].includes(kind)) return
  if (kind !== 'text' && props.size > DOCUMENT_LIMIT) {
    failure.value = 'preview_too_large'
    return
  }
  const request = new AbortController()
  controller = request
  loading.value = true
  try {
    const response = await fetch(props.source, { credentials: 'same-origin', cache: 'no-store', signal: request.signal })
    if (!response.ok) throw new Error('preview_failed')
    const { buffer, cut } = await readBounded(response, kind === 'text' ? TEXT_LIMIT : DOCUMENT_LIMIT, kind === 'text')
    if (request.signal.aborted) return
    if (kind === 'text') {
      const text = new TextDecoder().decode(buffer)
      content.value = text.slice(0, 200000)
      truncated.value = cut || text.length > 200000
    } else if (kind === 'pdf') {
      // Render only a bounded blob that actually resembles a PDF, never
      // arbitrary HTML from a stream URL in a same-origin frame.
      const prefix = new TextDecoder().decode(buffer.slice(0, 1024))
      if (!prefix.includes('%PDF-')) throw new Error('preview_failed')
      objectUrl.value = URL.createObjectURL(new Blob([buffer], { type: 'application/pdf' }))
    } else {
      const extension = props.filename.split('.').pop()?.toLowerCase() || ''
      let viewer: Component | null = null
      if (extension === 'docx' || extension === 'doc') viewer = (await import('@vue-office/docx')).default
      if (extension === 'xlsx' || extension === 'xls') viewer = (await import('@vue-office/excel')).default
      if (extension === 'pptx' || extension === 'ppt') viewer = (await import('@vue-office/pptx')).default
      if (!viewer) throw new Error('preview_failed')
      if (request.signal.aborted) return
      officeViewer.value = viewer
      objectUrl.value = URL.createObjectURL(new Blob([buffer]))
    }
  } catch (error) {
    if (!request.signal.aborted) failure.value = error instanceof Error && error.message === 'preview_too_large' ? 'preview_too_large' : 'preview_failed'
  } finally {
    if (controller === request) loading.value = false
  }
}
function onMediaError(event: Event) {
  mediaFailure.value = mediaPlaybackFailure((event.currentTarget as HTMLMediaElement).error)
  failure.value = 'preview_failed'
}
function close() { dialog.value?.close(); emit('close') }
onMounted(() => { dialog.value?.showModal(); void loadPreview() })
onUnmounted(() => { controller?.abort(); clearPreview() })
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" aria-labelledby="public-preview-title"
      class="m-auto w-[calc(100%_-_1.5rem)] max-w-5xl overflow-visible rounded-2xl bg-transparent p-0 text-slate-900 backdrop:bg-slate-950/75 dark:text-slate-100"
      @cancel.prevent="close"
      @click.self="close"
    >
      <div class="flex max-h-[calc(100dvh_-_1.5rem)] min-w-0 flex-col overflow-hidden rounded-2xl bg-white shadow-2xl dark:bg-slate-900">
        <header class="flex shrink-0 items-start gap-3 border-b border-slate-200 p-4 dark:border-slate-800">
          <File :size="23" aria-hidden="true" class="mt-1 shrink-0 text-primary-600 dark:text-primary-300" />
          <div class="min-w-0 flex-1">
            <p class="text-xs font-medium text-slate-500 dark:text-slate-400">{{ t('public_share.preview') }}</p>
            <h2 id="public-preview-title" class="break-words font-semibold [overflow-wrap:anywhere]"><bdi>{{ filename }}</bdi></h2>
          </div>
          <button type="button" class="btn-ghost grid size-11 shrink-0 place-items-center !p-0" :aria-label="t('close')" @click="close"><X :size="20" aria-hidden="true" /></button>
        </header>

        <div class="min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain p-4">
          <p v-if="loading" role="status" class="py-12 text-center text-sm text-slate-500">{{ t('loading') }}</p>
          <div v-else-if="failure" role="alert" class="rounded-xl bg-slate-100 p-6 text-center text-sm dark:bg-slate-800">
            <p>{{ mediaFailure ? mediaFailureText(String(locale), mediaFailure) : t('public_share.' + failure) }}</p>
            <button v-if="failure !== 'preview_too_large' && mediaFailure !== 'unsupported'" type="button" class="btn-outline mt-3 min-h-11" @click="loadPreview">{{ t('retry') }}</button>
          </div>
          <img v-else-if="kind === 'image'" :key="version" :src="source" :alt="filename" referrerpolicy="no-referrer" class="mx-auto max-h-[65dvh] w-full rounded-xl bg-slate-100 object-contain dark:bg-slate-800" @error="failure = 'preview_failed'" />
          <video v-else-if="kind === 'video'" :key="version" :src="source" controls preload="metadata" class="max-h-[65dvh] w-full rounded-xl bg-black" @error="onMediaError" />
          <audio v-else-if="kind === 'audio'" :key="version" :src="source" controls preload="metadata" class="mt-6 w-full" @error="onMediaError" />
          <template v-else-if="kind === 'pdf' && objectUrl">
            <iframe :src="objectUrl" :title="filename" sandbox="allow-same-origin" class="h-[58dvh] w-full rounded-lg border border-slate-200 dark:border-slate-700" />
            <a :href="objectUrl" target="_blank" rel="noopener noreferrer" class="btn-outline mt-3 min-h-11"><ExternalLink :size="16" aria-hidden="true" />{{ t('public_share.pdf_new_tab') }}</a>
          </template>
          <template v-else-if="kind === 'text'">
            <p v-if="truncated" class="mb-2 text-xs text-slate-500">{{ t('public_share.preview_partial') }}</p>
            <pre class="max-h-[65dvh] overflow-auto whitespace-pre-wrap break-words rounded-lg bg-slate-100 p-3 text-start text-xs [overflow-wrap:anywhere] dark:bg-slate-800">{{ content }}</pre>
          </template>
          <component v-else-if="officeViewer && objectUrl" :is="officeViewer" :src="objectUrl" class="max-h-[65dvh] min-w-0 overflow-auto" />
        </div>

        <footer class="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-slate-200 p-3 dark:border-slate-800">
          <button type="button" class="btn-outline min-h-11" @click="close">{{ t('close') }}</button>
          <a :href="download" class="btn-primary min-h-11"><Download :size="17" aria-hidden="true" />{{ t('download') }}</a>
        </footer>
      </div>
    </dialog>
  </Teleport>
</template>
