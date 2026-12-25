<script setup lang="ts">
import { computed, ref, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Cloud, ExternalLink, Folder, ChevronUp, RefreshCw, CheckCircle2 } from '@lucide/vue'
import { driveDestinationReady, joinDriveDestination, validGoogleImportTaskID, type DriveDestinationFolder } from '../utils/gdriveDestination'
import { gdriveStatus, gdriveImport, gdrivePreview, gdriveDestination, gdriveOAuthStart, type GDriveStatus, type GDrivePreview, type DriveAuthMode, type ConflictMode, type GDriveBrowseEntry } from '../api/remoteApi'
import GDriveBrowser from './GDriveBrowser.vue'

const { locale } = useI18n()
const vi = {
  title: 'Nhập từ Google Drive', subtitle: 'Dán liên kết tệp hoặc thư mục. Các tệp được sao chép vào DriveCloud; nguồn Google không thay đổi.',
  checking: 'Đang kiểm tra kết nối…', retry: 'Kiểm tra lại', failed: 'Không thể kiểm tra kết nối.',
  unconfigured: 'Google Drive chưa được cấu hình. Quản trị viên cần thiết lập API key cho tệp công khai hoặc kết nối OAuth.',
  unconfiguredUser: 'Google Drive chưa sẵn sàng cho tài khoản này. Liên hệ quản trị viên để bật nhập từ liên kết công khai.',
  public: 'Liên kết công khai', private: 'Google Drive đã kết nối (chỉ tài khoản quản trị)', connect: 'Kết nối Google Drive',
  reconnect: 'Kết nối lại Google Drive', reconnectHint: 'Kết nối Google cũ chưa được xác minh cho tài khoản này nên không được sử dụng. Thông tin cấu hình OAuth vẫn được giữ nguyên. Hãy kết nối lại để xác nhận quyền chỉ đọc.',
  browse: 'Chọn trên Google Drive', drop: 'Kéo liên kết Google Drive vào ô trên, hoặc chọn trực tiếp khi kết nối OAuth.', dropInvalid: 'Không nhận được liên kết Google Drive hợp lệ. Chọn tệp bằng nút bên trên; tệp từ máy dùng tính năng Tệp của tôi.',
  url: 'Liên kết Google Drive hoặc ID', dest: 'Chọn thư mục đích', up: 'Thư mục cha', empty: 'Không có thư mục con', folderError: 'Không tải được thư mục đích.',
  conflict: 'Khi trùng tên tệp', rename: 'Giữ cả hai', skip: 'Bỏ qua tệp trùng', conflictHint: 'Thư mục nhập luôn được tạo bản riêng để giữ nguyên dữ liệu cũ.',
  review: 'Kiểm tra nguồn', importing: 'Đang chuẩn bị nhập…', confirm: 'Xác nhận nhập vào DriveCloud', reviewed: 'Thông tin nguồn', files: 'Tệp', folders: 'Thư mục', skipped: 'Bỏ qua', estimated: 'Dung lượng đã biết', unknown: 'tệp chưa biết kích thước',
  sample: 'Một số tệp sẽ được nhập', noContent: 'Không có tệp hoặc thư mục nào được phép nhập.', limitations: 'Google Docs, Sheets, Slides chuyển sang DOCX, XLSX, PPTX (tối đa 10 MB mỗi tệp chuyển đổi); lối tắt, tệp bị Google cấm tải và loại không hỗ trợ sẽ bị bỏ qua. Tối đa 50.000 mục và 32 GiB mỗi tệp trong một lượt.',
  importUnconfirmed: 'Không xác nhận được tác vụ đã tạo. Kiểm tra Tác vụ trước khi thử lại.',
  previewFailed: 'Không thể kiểm tra nguồn hoặc thư mục đích. Kiểm tra quyền tải, cấu hình và liên kết.', success: 'Đã tạo tác vụ nhập. Theo dõi trạng thái để biết kết quả thực tế.', noPrivate: 'Liên kết riêng chỉ dùng được với kết nối Google của đúng quản trị viên. Không dùng tài khoản Google của người khác.',
}
const en: typeof vi = {
  title: 'Import from Google Drive', subtitle: 'Paste a file or folder link. Files are copied into DriveCloud; Google Drive is not changed.',
  checking: 'Checking connection…', retry: 'Check again', failed: 'Could not check the connection.',
  unconfigured: 'Google Drive is not configured. An administrator must configure a public API key or connect OAuth.',
  unconfiguredUser: 'Google Drive is not available for this account. Ask your administrator to enable public link import.',
  public: 'Public link', private: 'Connected Google Drive (administrator only)', connect: 'Connect Google Drive',
  reconnect: 'Reconnect Google Drive', reconnectHint: 'The previous Google connection is not verified for this account and is not used. OAuth configuration is preserved. Reconnect to confirm read-only access.',
  browse: 'Choose from Google Drive', drop: 'Drag a Google Drive link into the field above, or browse directly with OAuth.', dropInvalid: 'No valid Google Drive link received. Use the chooser above; for local files use My Files.',
  url: 'Google Drive link or ID', dest: 'Choose destination folder', up: 'Parent folder', empty: 'No subfolders', folderError: 'Unable to load the destination folder.',
  conflict: 'When file names match', rename: 'Keep both', skip: 'Skip matching files', conflictHint: 'Imported folder trees are created separately to preserve existing data.',
  review: 'Review source', importing: 'Preparing import…', confirm: 'Confirm import into DriveCloud', reviewed: 'Source details', files: 'Files', folders: 'Folders', skipped: 'Skipped', estimated: 'Known size', unknown: 'files with unknown size',
  sample: 'Sample files to import', noContent: 'No accessible files or folders to import.', limitations: 'Docs, Sheets and Slides are converted to DOCX, XLSX and PPTX (10 MB per export); shortcuts, restricted downloads and unsupported types are skipped. At most 50,000 entries and 32 GiB per file per import.',
  importUnconfirmed: 'Could not confirm task creation. Check Tasks before trying again.',
  previewFailed: 'Could not review source or destination. Check the download permission, configuration and link.', success: 'Import task created. Follow its status for the actual result.', noPrivate: 'Private links require the same administrator’s connected Google account. Another user’s grant is never used.',
}
const ui = computed(() => locale.value.startsWith('vi') ? vi : en)
function connectGoogle() { window.location.href = gdriveOAuthStart() }
const destPath = defineModel<string>('destPath', { default: '/' })
const emit = defineEmits<{ taskStarted: [taskId: string] }>()
const status = ref<GDriveStatus | null>(null)
const statusBusy = ref(true), statusError = ref(false)
const mode = ref<DriveAuthMode>('public')
const source = ref('')
const browseOpen = ref(false)
function chooseGoogle(entry: GDriveBrowseEntry) {
  mode.value = 'private'
  const address = entry.kind === 'folder' ? 'https://drive.google.com/drive/folders/' : 'https://drive.google.com/file/d/'
  source.value = address + encodeURIComponent(entry.id) + (entry.resource_key ? '?resourcekey=' + encodeURIComponent(entry.resource_key) : '')
  browseOpen.value = false
}
function handleGoogleDrop(event: DragEvent) {
  if (busy.value || !ready.value || !event.dataTransfer) return
  const raw = (event.dataTransfer.getData('text/uri-list') || event.dataTransfer.getData('text/plain')).split(/\r?\n/).find(line => line.trim() && !line.startsWith('#'))?.trim() || ''
  try {
    const url = new URL(raw)
    if (url.protocol !== 'https:' || (url.host !== 'drive.google.com' && url.host !== 'docs.google.com') || url.username || url.password) throw Error()
    source.value = url.href
  } catch { error.value = ui.value.dropInvalid }
}
const conflict = ref<ConflictMode>('rename')
const preview = ref<GDrivePreview | null>(null)
const busy = ref(false), error = ref(''), submitted = ref(false)
const folders = ref<DriveDestinationFolder[]>([])
const verifiedDestination = ref<string | null>(null)
const foldersBusy = ref(false), folderError = ref(false)
const destinationReady = computed(() => driveDestinationReady(verifiedDestination.value, destPath.value, foldersBusy.value, folderError.value))
let folderSeq = 0, previewSeq = 0

async function loadStatus() {
  statusBusy.value = true; statusError.value = false
  ++previewSeq; preview.value = null; browseOpen.value = false
  try {
    status.value = await gdriveStatus()
    if (!status.value.api_key_set && status.value.oauth_connected) mode.value = 'private'
    if (!status.value.oauth_connected) mode.value = 'public'
  } catch { status.value = null; statusError.value = true }
  finally { statusBusy.value = false }
}
async function loadFolders() {
  const request = ++folderSeq
  const requested = destPath.value
  verifiedDestination.value = null
  foldersBusy.value = true; folderError.value = false; folders.value = []
  try {
    const result = await gdriveDestination(requested)
    if (request === folderSeq && requested === destPath.value) {
      folders.value = result.folders
      verifiedDestination.value = result.path
    }
  } catch { if (request === folderSeq) folderError.value = true }
  finally { if (request === folderSeq) foldersBusy.value = false }
}
function openChild(f: DriveDestinationFolder) {
  if (!destinationReady.value || busy.value) return
  const next = joinDriveDestination(destPath.value, f.filename)
  if (next !== null) destPath.value = next
}
function openParent() {
  if (foldersBusy.value || busy.value) return
  destPath.value = destPath.value.slice(0, destPath.value.lastIndexOf('/')) || '/'
}
const ready = computed(() => status.value?.configured === true && (mode.value === 'public' ? status.value.api_key_set : status.value.oauth_connected))
watch(destPath, loadFolders)
watch([source, mode, destPath, conflict], () => {
  ++previewSeq; preview.value = null; error.value = ''; submitted.value = false
})
onMounted(() => { void loadStatus(); void loadFolders() })
async function review() {
  if (!ready.value || !source.value.trim() || !destinationReady.value || busy.value) return
  const seq = ++previewSeq
  busy.value = true; error.value = ''; preview.value = null; submitted.value = false
  try {
    const data = await gdrivePreview(source.value.trim(), destPath.value, mode.value, conflict.value)
    if (seq === previewSeq) preview.value = data
  } catch { if (seq === previewSeq) error.value = ui.value.previewFailed }
  finally { busy.value = false }
}
async function confirmImport() {
  if (!preview.value || preview.value.files + preview.value.folders === 0 || !ready.value || busy.value || !destinationReady.value) return
  busy.value = true; error.value = ''
  try {
    const resp = await gdriveImport(source.value.trim(), destPath.value, conflict.value, mode.value)
    if (!validGoogleImportTaskID(resp?.task_id)) throw Error('import_unconfirmed')
    emit('taskStarted', resp.task_id)
    preview.value = null; submitted.value = true
  } catch { preview.value = null; error.value = ui.value.importUnconfirmed }
  finally { busy.value = false }
}
function formatSize(n: number) {
  return new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }).format(n / 1048576) + ' MiB'
}
</script>

<template>
  <div class="w-full min-w-0 space-y-5">
    <header>
      <h2 class="text-lg font-semibold">{{ ui.title }}</h2>
      <p class="mt-1 text-sm text-slate-600 dark:text-slate-300">{{ ui.subtitle }}</p>
    </header>
    <div class="rounded-xl border border-slate-200 p-4 dark:border-slate-700" role="status">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="text-sm font-medium">
          {{ statusBusy ? ui.checking : statusError ? ui.failed : status?.configured ? ui.title : status?.can_configure ? ui.unconfigured : ui.unconfiguredUser }}
        </p>
        <button type="button" class="min-h-11 rounded-lg px-3 text-sm font-semibold text-primary-600 dark:text-primary-300" :disabled="busy || statusBusy" @click="loadStatus">
          <RefreshCw :size="16" class="mr-1 inline" />{{ ui.retry }}
        </button>
      </div>
      <p v-if="status?.needs_reconnect" class="mt-2 rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-200">{{ ui.reconnectHint }}</p>
      <button v-if="status?.can_connect && !status.oauth_connected" type="button" class="mt-2 inline-flex min-h-11 items-center gap-2 rounded-lg bg-primary-600 px-3 text-sm font-semibold text-white" @click="connectGoogle">
        <ExternalLink :size="15" /> {{ status.needs_reconnect ? ui.reconnect : ui.connect }}
      </button>
    </div>
    <template v-if="status?.configured && !statusBusy">
      <fieldset class="space-y-2" :disabled="busy">
        <legend class="sr-only">{{ ui.title }}</legend>
        <div class="flex flex-wrap gap-2">
          <label v-if="status.api_key_set" class="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg border p-3 text-sm">
            <input v-model="mode" type="radio" name="gdrive-auth" value="public" /> {{ ui.public }}
          </label>
          <label v-if="status.oauth_connected" class="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg border p-3 text-sm">
            <input v-model="mode" type="radio" name="gdrive-auth" value="private" /> {{ ui.private }}
          </label>
        </div>
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ ui.noPrivate }}</p>
        <button v-if="mode === 'private' && status.oauth_connected" type="button" class="inline-flex min-h-11 items-center gap-2 rounded-lg border border-primary-300 px-3 text-sm font-semibold text-primary-600 dark:text-primary-300" @click="browseOpen = true"><Folder :size="18" />{{ ui.browse }}</button>
        <label for="gdrive-source-url" class="block text-sm font-medium">{{ ui.url }}</label>
        <input id="gdrive-source-url" v-model="source" class="w-full min-h-11 rounded-lg border border-slate-300 px-3 text-sm dark:border-slate-600 dark:bg-slate-800" placeholder="https://drive.google.com/..." @keydown.enter.prevent="review" @dragover.prevent @drop.prevent="handleGoogleDrop" />
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ ui.drop }}</p>
      </fieldset>
      <section class="space-y-2 rounded-xl border border-slate-200 p-3 dark:border-slate-700" :aria-label="ui.dest">
        <h3 class="text-sm font-semibold">{{ ui.dest }}</h3>
        <div class="flex min-h-11 items-center gap-2 rounded-lg bg-slate-100 px-3 dark:bg-white/5">
          <Folder :size="18" class="shrink-0 text-primary-500" /><span class="min-w-0 break-all text-sm">{{ destPath }}</span>
        </div>
        <button v-if="destPath !== '/'" type="button" :disabled="busy || foldersBusy" class="flex min-h-11 items-center gap-2 text-sm text-primary-600 dark:text-primary-300" @click="openParent">
          <ChevronUp :size="16" />{{ ui.up }}
        </button>
        <p v-if="foldersBusy" class="text-sm" role="status">{{ ui.checking }}</p>
        <div v-else-if="folderError" class="text-sm text-red-600" role="alert">{{ ui.folderError }} <button type="button" class="min-h-11 underline" @click="loadFolders">{{ ui.retry }}</button></div>
        <ul v-else-if="folders.length" class="max-h-56 space-y-1 overflow-y-auto">
          <li v-for="folder in folders" :key="folder.id">
            <button type="button" :disabled="busy" class="flex min-h-11 w-full items-center gap-2 rounded-lg px-3 text-left text-sm hover:bg-slate-100 dark:hover:bg-white/10" @click="openChild(folder)">
              <Folder :size="16" class="shrink-0" /><span class="min-w-0 break-all">{{ folder.filename }}</span>
            </button>
          </li>
        </ul>
        <p v-else class="text-xs text-slate-500">{{ ui.empty }}</p>
      </section>
      <fieldset :disabled="busy" class="space-y-2">
        <legend class="text-sm font-medium">{{ ui.conflict }}</legend>
        <div class="flex flex-wrap gap-2">
          <label v-for="option in (['rename', 'skip'] as const)" :key="option" class="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm">
            <input v-model="conflict" type="radio" name="gdrive-conflict" :value="option" />{{ ui[option] }}
          </label>
        </div>
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ ui.conflictHint }}</p>
      </fieldset>
      <p class="rounded-lg bg-slate-100 p-3 text-xs text-slate-600 dark:bg-white/5 dark:text-slate-300">{{ ui.limitations }}</p>
      <button type="button" class="inline-flex min-h-11 items-center gap-2 rounded-lg bg-primary-600 px-4 text-sm font-semibold text-white disabled:opacity-50" :disabled="busy || !ready || !source.trim() || !destinationReady" @click="review">
        <Cloud :size="18" />{{ busy ? ui.importing : ui.review }}
      </button>
      <section v-if="preview" class="space-y-3 rounded-xl border border-primary-200 p-4 dark:border-primary-800" aria-live="polite">
        <h3 class="font-semibold">{{ ui.reviewed }}: <span class="break-all">{{ preview.name }}</span></h3>
        <dl class="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div><dt class="text-xs text-slate-500">{{ ui.files }}</dt><dd class="font-semibold">{{ preview.files }}</dd></div>
          <div><dt class="text-xs text-slate-500">{{ ui.folders }}</dt><dd class="font-semibold">{{ preview.folders }}</dd></div>
          <div><dt class="text-xs text-slate-500">{{ ui.skipped }}</dt><dd class="font-semibold">{{ preview.skipped }}</dd></div>
          <div><dt class="text-xs text-slate-500">{{ ui.estimated }}</dt><dd class="font-semibold">{{ formatSize(preview.bytes) }}</dd></div>
        </dl>
        <p v-if="preview.unknown_sizes" class="text-xs text-slate-500">{{ preview.unknown_sizes }} {{ ui.unknown }}</p>
        <div v-if="preview.sample.length"><p class="text-xs font-semibold">{{ ui.sample }}</p><ul class="mt-1 max-h-40 overflow-auto text-xs"><li v-for="(name,i) in preview.sample" :key="i" class="break-all py-1">{{ name }}</li></ul></div>
        <p class="text-sm"><strong>{{ ui.dest }}:</strong> <span class="break-all">{{ destPath }}</span></p>
        <p v-if="!preview.files && !preview.folders" class="text-sm text-amber-600">{{ ui.noContent }}</p>
        <button type="button" class="inline-flex min-h-11 items-center gap-2 rounded-lg bg-primary-600 px-4 text-sm font-bold text-white disabled:opacity-50" :disabled="busy || !ready || !destinationReady || (!preview.files && !preview.folders)" @click="confirmImport">
          <CheckCircle2 :size="18" />{{ ui.confirm }}
        </button>
      </section>
      <p v-if="error" role="alert" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">{{ error }}</p>
      <p v-if="submitted" role="status" class="rounded-lg bg-green-50 p-3 text-sm text-green-700 dark:bg-green-900/20 dark:text-green-300">{{ ui.success }}</p>
      <GDriveBrowser v-if="browseOpen && status.oauth_connected && mode === 'private'" @close="browseOpen = false" @selected="chooseGoogle" />
    </template>
  </div>
</template>
