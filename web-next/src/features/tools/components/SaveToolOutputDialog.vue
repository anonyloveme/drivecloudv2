<script setup lang="ts">
import { computed, inject, onBeforeUnmount, onMounted, ref, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/shared/api/apiClient'
import type { FileItem, FilesResponse, UserSettings } from '@/shared/types'
import { useUploadQueue } from '@/features/upload/composables/useUploadQueue'
import { createToolSaveAdmission, safeToolSaveName, ToolSaveError, toolFolderPath, verifyToolDestination, type ToolFolder } from '../lib/toolSave'

const props = defineProps<{ file: File }>()
const emit = defineEmits<{ close: []; queued: [taskIds: string[]] }>()
const { locale } = useI18n({ useScope: 'global' })
const en = {
  title: 'Save to DriveCloud', root: 'My Files', back: 'Parent folder', here: 'Save in this folder',
  cancel: 'Cancel', load: 'Checking your folders…', err: 'Could not load your folders.', retry: 'Try again', empty: 'No subfolders.',
  note: 'Only the result is sent to the selected folder through your usual DriveCloud upload queue. Nothing is uploaded unless you confirm.',
  failed: 'No upload task was submitted. Check your connection and try again, or download the result instead.',
  destination: 'This folder was moved, removed or is no longer available to your account. Go back or choose another folder.',
  session: 'Your account changed. Close this dialog and sign in again before saving.', name: 'This result has an unsupported filename. Download it and rename it before uploading.',
  submitting: 'Verifying the destination and adding an upload task…', tasks: 'After submission, check Tasks for the final result.',
}
const vi: typeof en = {
  title: 'Lưu vào DriveCloud', root: 'Tệp của tôi', back: 'Thư mục cha', here: 'Lưu vào thư mục này',
  cancel: 'Hủy', load: 'Đang kiểm tra thư mục…', err: 'Không tải được danh sách thư mục của bạn.', retry: 'Thử lại', empty: 'Không có thư mục con.',
  note: 'Chỉ tệp kết quả được gửi vào thư mục đã chọn qua hàng đợi tải lên của DriveCloud. Tệp chưa được tải lên cho tới khi bạn xác nhận.',
  failed: 'Chưa gửi tác vụ tải lên nào. Hãy kiểm tra kết nối rồi thử lại hoặc tải kết quả về máy.',
  destination: 'Thư mục đã được di chuyển, xóa hoặc không còn thuộc tài khoản của bạn. Hãy quay lại hoặc chọn thư mục khác.',
  session: 'Tài khoản của bạn đã thay đổi. Hãy đóng hộp thoại và đăng nhập lại trước khi lưu.', name: 'Tên tệp kết quả không được hỗ trợ. Hãy tải về, đổi tên rồi tải lên.',
  submitting: 'Đang xác minh thư mục và thêm tác vụ tải lên…', tasks: 'Sau khi gửi, xem kết quả cuối trong Tác vụ.',
}
const c = computed(() => locale.value.toLowerCase().startsWith('vi') ? vi : en)
const dialog = ref<HTMLDialogElement | null>(null)
const stack = ref<ToolFolder[]>([])
const folders = ref<ToolFolder[]>([])
const owner = ref('')
const path = computed(() => '/' + stack.value.map(f => f.filename).join('/'))
const queue = useUploadQueue()
const collapsed = inject<Ref<boolean>>('uploadPanelCollapsed')
const busy = ref(false)
const loading = ref(true)
const ready = ref(false)
const issue = ref<'err' | 'destination' | 'session' | 'name' | 'failed' | ''>('')
const invalidName = computed(() => !safeToolSaveName(props.file.name))
const admission = createToolSaveAdmission()
let controller: AbortController | null = null
let mounted = true

// Both requests are authenticated same-origin reads. Do not use the general
// file-browser cache for a sensitive destination or a potentially switched account.
function reader(signal: AbortSignal) {
  return {
    async session(): Promise<string> {
      const res = await api.get<UserSettings>('/api/settings/user', undefined, { cache: 'no-store', signal })
      if (typeof res?.username !== 'string' || !res.username) throw new ToolSaveError('session')
      return res.username
    },
    async list(path: string): Promise<FileItem[]> {
      const res = await api.get<FilesResponse>('/api/files', { path }, { cache: 'no-store', signal })
      // Go serializes a nil slice as null (empty folder).
      if (res?.files === null) return []
      if (!Array.isArray(res?.files)) throw new Error('invalid folder listing')
      return res.files
    },
  }
}
function requestError(error: unknown, fallback: 'err' | 'failed') {
  if (error instanceof ToolSaveError) {
    issue.value = error.code === 'admission' ? 'failed' : error.code
  } else issue.value = fallback
}
async function browse(next: ToolFolder[]) {
  if (busy.value) return
  controller?.abort()
  const request = new AbortController()
  controller = request
  const timer = window.setTimeout(() => request.abort(), 20000)
  loading.value = true; ready.value = false; issue.value = ''; folders.value = []
  try {
    toolFolderPath(next)
    stack.value = next
    const apiReader = reader(request.signal)
    const current = owner.value || await apiReader.session()
    const verified = await verifyToolDestination(apiReader, current, next)
    request.signal.throwIfAborted()
    if (!mounted || controller !== request) return
    owner.value = current
    folders.value = verified.folders
    ready.value = true
  } catch (error) {
    if (mounted && controller === request) requestError(error, 'err')
  } finally {
    window.clearTimeout(timer)
    if (mounted && controller === request) loading.value = false
  }
}
function close() {
  if (busy.value) return
  controller?.abort()
  dialog.value?.close()
  emit('close')
}
async function save() {
  if (busy.value || loading.value || !ready.value || invalidName.value) return
  // Synchronous guard + native modal keep every parent action blocked while
  // validating or admitting. Leave the dialog open until exact IDs arrive.
  busy.value = true; issue.value = ''
  const request = new AbortController()
  controller = request
  const timer = window.setTimeout(() => request.abort(), 20000)
  try {
    const ids = await admission({
      ...reader(request.signal),
      enqueue: (file, destination, expectedOwner) => queue.enqueueFiles([file], destination, { awaitProcessing: false, expectedOwner }),
    }, owner.value, stack.value.map(f => ({ ...f })), props.file, request.signal)
    if (!ids) return
    // Actual admission, including duplicate-name checking tasks, is distinct
    // from Telegram transfer success. Releasing the native modal now exposes
    // the global conflict resolver and upload task panel.
    if (collapsed) collapsed.value = false
    if (!mounted) return
    dialog.value?.close()
    emit('queued', ids)
    emit('close')
  } catch (error) {
    if (!mounted) return
    requestError(error, 'failed')
    if (error instanceof ToolSaveError && (error.code === 'destination' || error.code === 'session')) {
      ready.value = false
      folders.value = []
    }
  } finally {
    window.clearTimeout(timer)
    if (mounted) busy.value = false
  }
}
onMounted(() => {
  dialog.value?.showModal()
  void browse([])
})
onBeforeUnmount(() => {
  mounted = false
  controller?.abort()
})
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" aria-labelledby="tool-save-title" :aria-busy="busy || loading" class="m-auto w-[calc(100%_-_1.5rem)] max-w-lg rounded-2xl border border-slate-200 bg-white p-0 text-slate-900 shadow-xl backdrop:bg-slate-950/60 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100" @cancel.prevent="close">
      <div class="flex max-h-[85dvh] min-w-0 flex-col">
        <header class="border-b border-slate-200 p-4 dark:border-slate-700">
          <h2 id="tool-save-title" class="text-lg font-bold">{{ c.title }}</h2>
          <p class="mt-1 break-all text-sm"><bdi>{{ file.name }}</bdi></p>
          <p class="mt-2 text-sm text-slate-600 dark:text-slate-300">{{ c.note }}</p>
        </header>
        <div class="min-h-0 overflow-y-auto p-4">
          <p class="mb-3 break-all text-sm font-semibold">{{ c.root }}<bdi>{{ path === '/' ? '' : path }}</bdi></p>
          <button v-if="stack.length" type="button" class="btn-outline mb-2 min-h-11" :disabled="busy" @click="browse(stack.slice(0, -1))">← {{ c.back }}</button>
          <p v-if="loading" role="status">{{ c.load }}</p>
          <div v-else-if="!ready" role="alert">
            <p>{{ issue ? c[issue] : c.err }}</p>
            <button v-if="issue !== 'session'" type="button" class="btn-outline mt-2 min-h-11" :disabled="busy" @click="browse([...stack])">{{ c.retry }}</button>
          </div>
          <p v-else-if="!folders.length" class="py-3 text-sm text-slate-500 dark:text-slate-400">{{ c.empty }}</p>
          <ul v-else class="divide-y divide-slate-100 dark:divide-slate-800">
            <li v-for="folder in folders" :key="folder.id"><button type="button" class="flex min-h-11 w-full items-center justify-between gap-3 rounded-lg px-2 text-start hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-50" :disabled="busy" @click="browse([...stack, folder])"><bdi class="truncate">{{ folder.filename }}</bdi><span aria-hidden="true">›</span></button></li>
          </ul>
          <p v-if="invalidName" role="alert" class="mt-3 text-sm text-red-700 dark:text-red-300">{{ c.name }}</p>
          <p v-else-if="issue && ready" role="alert" class="mt-3 text-sm text-red-700 dark:text-red-300">{{ c[issue] }}</p>
          <p v-if="busy" role="status" aria-live="polite" class="mt-3 text-sm font-semibold">{{ c.submitting }}</p>
          <p class="mt-3 text-sm text-slate-500 dark:text-slate-400">{{ c.tasks }}</p>
        </div>
        <footer class="flex flex-wrap justify-end gap-2 border-t border-slate-200 p-3 dark:border-slate-700">
          <button type="button" class="btn-outline min-h-11" :disabled="busy" @click="close">{{ c.cancel }}</button>
          <button type="button" class="btn-primary min-h-11" :disabled="busy || loading || !ready || invalidName" @click="save">{{ busy ? c.submitting : c.here }}</button>
        </footer>
      </div>
    </dialog>
  </Teleport>
</template>
