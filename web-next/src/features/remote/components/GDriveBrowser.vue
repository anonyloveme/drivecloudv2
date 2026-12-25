<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Folder, File, X, ChevronLeft, ChevronRight, Check } from '@lucide/vue'
import { gdriveBrowse, type GDriveBrowseEntry } from '../api/remoteApi'

const { locale } = useI18n()
const vi = {
  title: 'Chọn từ Google Drive', scope: 'Duyệt My Drive bằng kết nối chỉ đọc của đúng quản trị viên. Không sửa hay xóa dữ liệu Google.',
  root: 'Drive của tôi', back: 'Thư mục cha', close: 'Đóng', open: 'Mở thư mục', choose: 'Chọn', unsupported: 'Không được phép tải hoặc loại chưa hỗ trợ',
  empty: 'Thư mục trống', more: 'Xem thêm', loading: 'Đang tải danh sách…', error: 'Không tải được danh sách. Kiểm tra kết nối OAuth và quyền Google Drive.',
  retry: 'Thử lại', hint: 'Chọn một tệp hoặc cả thư mục; sau đó kiểm tra nguồn và xác nhận nhập bên ngoài hộp thoại này.',
}
const en: typeof vi = {
  title: 'Choose from Google Drive', scope: 'Browse My Drive with the connected administrator’s read-only access. Google data is never changed or deleted.',
  root: 'My Drive', back: 'Parent folder', close: 'Close', open: 'Open folder', choose: 'Choose', unsupported: 'Download unavailable or unsupported type',
  empty: 'Empty folder', more: 'Load more', loading: 'Loading files…', error: 'Could not list files. Check OAuth connection and Google Drive permissions.',
  retry: 'Try again', hint: 'Choose one file or a whole folder; then review the source and confirm the import outside this dialog.',
}
const ui = computed(() => locale.value.startsWith('vi') ? vi : en)
const emit = defineEmits<{ close: []; selected: [entry: GDriveBrowseEntry] }>()
const dialog = ref<HTMLDialogElement | null>(null)
const crumbs = ref([{ id: 'root', name: '' }])
const entries = ref<GDriveBrowseEntry[]>([])
const next = ref('')
const busy = ref(false), failed = ref(false)
let request = 0
let opener: HTMLElement | null = null
const current = computed(() => crumbs.value[crumbs.value.length - 1]!)
async function load(append = false) {
  if (busy.value) return
  const seq = ++request
  const id = current.value.id
  busy.value = true; failed.value = false
  if (!append) { entries.value = []; next.value = '' }
  try {
    const page = await gdriveBrowse(id, append ? next.value : '')
    if (seq !== request || id !== current.value.id) return
    const seen = new Set(entries.value.map(e => e.id))
    entries.value.push(...page.entries.filter(e => !seen.has(e.id)))
    next.value = page.next_page
  } catch { if (seq === request) failed.value = true }
  finally { if (seq === request) busy.value = false }
}
function open(entry: GDriveBrowseEntry) {
  if (busy.value || entry.kind !== 'folder') return
  crumbs.value.push({ id: entry.id, name: entry.name }); void load()
}
function back() {
  if (busy.value || crumbs.value.length <= 1) return
  crumbs.value.pop(); void load()
}
function choose(entry: GDriveBrowseEntry) { if (!busy.value && entry.selectable) emit('selected', entry) }
function backdrop(e: MouseEvent) {
  if (!dialog.value || e.target !== dialog.value) return
  const box = dialog.value.getBoundingClientRect()
  if (e.clientX < box.left || e.clientX > box.right || e.clientY < box.top || e.clientY > box.bottom) emit('close')
}
onMounted(async () => {
  opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
  await nextTick()
  dialog.value?.showModal()
  void load()
})
onBeforeUnmount(() => {
  ++request
  dialog.value?.close()
  opener?.focus()
})
</script>

<template>
  <dialog ref="dialog" class="m-auto max-h-[90dvh] w-[min(94vw,44rem)] max-w-full rounded-2xl border border-slate-200 bg-white p-0 text-slate-900 shadow-2xl backdrop:bg-slate-900/60 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-50" aria-labelledby="drive-browser-title" @cancel.prevent="emit('close')" @click="backdrop">
    <div class="flex max-h-[90dvh] min-h-0 flex-col">
      <header class="flex items-start justify-between gap-3 border-b border-slate-200 p-4 dark:border-slate-700">
        <div class="min-w-0">
          <h2 id="drive-browser-title" class="text-lg font-bold">{{ ui.title }}</h2>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ ui.scope }}</p>
        </div>
        <button type="button" autofocus class="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg hover:bg-slate-100 dark:hover:bg-white/10" :aria-label="ui.close" @click="emit('close')"><X :size="20" /></button>
      </header>
      <section class="min-h-0 flex-1 space-y-3 overflow-auto p-4">
        <div class="flex items-center gap-2">
          <button v-if="crumbs.length > 1" type="button" :disabled="busy" :aria-label="ui.back" class="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg border hover:bg-slate-100 dark:hover:bg-white/10" @click="back"><ChevronLeft :size="20" /></button>
          <div class="min-w-0 break-all rounded-lg bg-slate-100 p-3 text-sm font-semibold dark:bg-white/5">{{ crumbs.map(c => c.name || ui.root).join(' / ') }}</div>
        </div>
        <p v-if="busy" role="status" class="text-sm">{{ ui.loading }}</p>
        <div v-if="failed" role="alert" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">
          {{ ui.error }} <button type="button" class="min-h-11 font-semibold underline" :disabled="busy" @click="load(entries.length > 0)">{{ ui.retry }}</button>
        </div>
        <p v-if="!busy && !failed && !entries.length" class="text-sm text-slate-500">{{ ui.empty }}</p>
        <ul class="divide-y divide-slate-200 rounded-xl border border-slate-200 dark:divide-slate-700 dark:border-slate-700">
          <li v-for="entry in entries" :key="entry.id" class="flex min-w-0 flex-wrap items-center gap-2 p-2 sm:flex-nowrap">
            <div class="flex min-w-0 flex-1 items-center gap-2">
              <Folder v-if="entry.kind === 'folder'" :size="20" class="shrink-0 text-primary-500" />
              <File v-else :size="20" class="shrink-0 text-slate-500" />
              <span class="min-w-0 break-all text-sm font-medium">{{ entry.name }}</span>
            </div>
            <div class="flex shrink-0 items-center gap-1">
              <button v-if="entry.kind === 'folder'" type="button" :disabled="busy" :aria-label="ui.open + ': ' + entry.name" class="flex min-h-11 items-center gap-1 rounded-lg px-2 text-xs font-semibold text-primary-600 hover:bg-slate-100 dark:text-primary-300 dark:hover:bg-white/10" @click="open(entry)"><ChevronRight :size="17" />{{ ui.open }}</button>
              <button v-if="entry.selectable" type="button" :disabled="busy" :aria-label="ui.choose + ': ' + entry.name" class="flex min-h-11 items-center gap-1 rounded-lg bg-primary-600 px-3 text-sm font-semibold text-white disabled:opacity-50" @click="choose(entry)"><Check :size="16" />{{ ui.choose }}</button>
              <span v-else class="max-w-36 text-xs text-slate-500">{{ ui.unsupported }}</span>
            </div>
          </li>
        </ul>
        <button v-if="next && !failed" type="button" :disabled="busy" class="min-h-11 w-full rounded-lg border px-3 text-sm font-semibold hover:bg-slate-100 dark:hover:bg-white/10" @click="load(true)">{{ ui.more }}</button>
      </section>
      <footer class="border-t border-slate-200 p-4 text-xs text-slate-500 dark:border-slate-700 dark:text-slate-400">{{ ui.hint }}</footer>
    </div>
  </dialog>
</template>
