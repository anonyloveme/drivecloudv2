<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { FolderOpen } from '@lucide/vue'
import type { GoogleImportProgress } from '@/shared/types/task'
import { gdriveOpenTaskDestination } from '../api/remoteApi'
import { googleImportTitle } from '../utils/googleImportProgress'

const props = withDefaults(defineProps<{ taskId: string; progress: GoogleImportProgress; status: string; showTitle?: boolean }>(), { showTitle: true })
const { locale } = useI18n({ useScope: 'global' })
const router = useRouter()
const vi = {
  listing: 'Đang kiểm tra nguồn Google Drive…', items: 'mục đã xử lý', uploaded: 'Tệp đã lưu', folders: 'Thư mục đã tạo', skipped: 'Bỏ qua', failed: 'Thất bại',
  known: 'Dung lượng nguồn đã biết (dự kiến)', unknown: 'tệp chưa biết kích thước', dest: 'Thư mục đích đã xác nhận', open: 'Mở thư mục đích',
  opening: 'Đang xác minh…', unavailable: 'Không xác minh được thư mục đích. Thư mục có thể đã đổi, bị xóa hoặc tác vụ đã hết hạn.',
  pendingCancel: 'Đã yêu cầu hủy. Đây là số mục đã xác nhận đến lúc này; đang chờ kết quả cuối.',
  folder: 'Thư mục Google Drive', file: 'Tệp Google Drive', complete: 'Số liệu phản ánh các mục thực sự được xác nhận, không phải tốc độ truyền.',
}
const en: typeof vi = {
  listing: 'Checking the Google Drive source…', items: 'items processed', uploaded: 'Files saved', folders: 'Folders created', skipped: 'Skipped', failed: 'Failed',
  known: 'Known planned source size', unknown: 'files with unknown size', dest: 'Confirmed destination folder', open: 'Open destination',
  opening: 'Verifying…', unavailable: 'Could not verify the destination. It may have moved, been deleted, or the task may have expired.',
  pendingCancel: 'Cancellation requested. These are the items confirmed so far; the final result is pending.',
  folder: 'Google Drive folder', file: 'Google Drive file', complete: 'Counts represent confirmed items, not transfer speed.',
}
const ui = computed(() => locale.value.startsWith('vi') ? vi : en)
const busy = ref(false), failed = ref(false)
let controller: AbortController | null = null
function formatBytes(bytes: number) {
  const gib = bytes >= 1073741824, mib = bytes >= 1048576
  const divisor = gib ? 1073741824 : mib ? 1048576 : 1
  return new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }).format(bytes / divisor) + (gib ? ' GiB' : mib ? ' MiB' : ' B')
}
async function openDestination() {
  if (busy.value || !props.progress.destination_ready) return
  const id = props.taskId
  controller = new AbortController(); const request = controller
  busy.value = true; failed.value = false
  try {
    const path = await gdriveOpenTaskDestination(id, request.signal)
    if (request.signal.aborted || id !== props.taskId) return
    await router.push({ name: 'files', query: { path } })
  } catch { if (!request.signal.aborted) failed.value = true }
  finally { if (controller === request) { controller = null; busy.value = false } }
}
onBeforeUnmount(() => controller?.abort())
</script>

<template>
  <section class="mt-2 min-w-0 space-y-2 text-xs text-slate-600 dark:text-slate-300" aria-live="polite">
    <div v-if="showTitle">
      <p class="break-all text-sm font-semibold">{{ googleImportTitle(progress) }}</p>
    </div>
    <p v-if="progress.source_kind">{{ progress.source_kind === 'folder' ? ui.folder : ui.file }}</p>
    <p v-if="!progress.plan_ready">{{ ui.listing }}</p>
    <template v-else>
      <p class="font-semibold">{{ progress.completed_items }} / {{ progress.planned_items }} {{ ui.items }}</p>
      <dl class="grid grid-cols-2 gap-x-2 gap-y-1">
        <div><dt>{{ ui.uploaded }}</dt><dd class="font-semibold">{{ progress.imported_files }} / {{ progress.planned_files }}</dd></div>
        <div><dt>{{ ui.folders }}</dt><dd class="font-semibold">{{ progress.created_folders }} / {{ progress.planned_folders }}</dd></div>
        <div><dt>{{ ui.skipped }}</dt><dd class="font-semibold">{{ progress.skipped_items }}</dd></div>
        <div><dt>{{ ui.failed }}</dt><dd class="font-semibold">{{ progress.failed_items }}</dd></div>
      </dl>
      <p class="break-words">{{ ui.known }}: <strong>{{ formatBytes(progress.known_bytes) }}</strong><span v-if="progress.unknown_sizes"> · {{ progress.unknown_sizes }} {{ ui.unknown }}</span></p>
    </template>
    <div v-if="progress.destination_ready && progress.destination_path" class="space-y-1 rounded-lg bg-slate-100 p-2 dark:bg-white/5">
      <p class="font-medium">{{ ui.dest }}</p>
      <p class="break-all">{{ progress.destination_path }}</p>
      <button type="button" class="inline-flex min-h-11 max-w-full items-center gap-2 rounded-lg px-2 font-semibold text-primary-600 hover:bg-white disabled:opacity-50 dark:text-primary-300 dark:hover:bg-white/10" :disabled="busy" @click="openDestination">
        <FolderOpen :size="16" class="shrink-0" /> <span>{{ busy ? ui.opening : ui.open }}</span>
      </button>
      <p v-if="failed" role="alert" class="break-words text-red-600 dark:text-red-300">{{ ui.unavailable }}</p>
    </div>
    <p v-if="status === 'cancelled' && !progress.finished" role="status" class="text-amber-700 dark:text-amber-300">{{ ui.pendingCancel }}</p>
  </section>
</template>
