<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  ArrowDownToLine,
  ArrowLeftRight,
  CheckCircle2,
  Clipboard,
  FileCode,
  FileUp,
  FolderOpen,
  ShieldCheck,
  Trash2,
} from '@lucide/vue'
import {
  ConversionError,
  decodeDocument,
  encodeDocument,
  MAX_FILE_BYTES,
  MAX_INPUT_CHARS,
  PREVIEW_CHARS,
  renderDocument,
  safeDownloadName,
  type DecodedDocument,
  type EncodedDocument,
  type ErrorCode,
  type OutputFormat,
} from '../lib/base64'
import { planFolder, storedZip } from '../lib/storedZip'

const { locale } = useI18n({ useScope: 'global' })
const en = {
  title: 'Base64 Converter',
  subtitle: 'Convert a file or folder to Base64, or restore the original file.',
  private: 'Processed on this device',
  privacy:
    'Files and code stay in your browser. Nothing is uploaded, saved to Drive or sent to Telegram.',
  max: 'Up to 10 MiB per file or resulting ZIP. Base64 is about 33% larger; this is encoding, not encryption.',
  encode: 'File → Base64',
  decode: 'Base64 → File',
  choose: 'Choose a source',
  file: 'Choose file',
  folder: 'Choose folder',
  drop: 'Choose a file or drop it here',
  folderNote:
    'Folders become a ZIP without compression. Empty folders are not included by the browser file picker.',
  fileCount: 'Files in ZIP',
  source: 'Selected source',
  start: 'Convert to Base64',
  restore: 'Restore file',
  busy: 'Processing…',
  result: 'Result',
  noOutput: 'The result will appear here when you convert a file.',
  noDecode: 'Your restored file will appear here.',
  packet: '.b64 package',
  packetNote:
    'Includes file name, type, size and SHA-256. Compatible with your original converter.',
  dataurl: 'Data URL',
  dataurlNote: 'Includes the MIME type in a data: URL.',
  raw: 'Raw Base64',
  rawNote: 'Only the Base64 code, without metadata.',
  preview: 'Preview only. Copy and download include the complete code.',
  empty: 'Empty file: the raw Base64 code is an empty string.',
  bytes: 'Original size',
  chars: 'Code characters',
  digest: 'SHA-256',
  copy: 'Copy full code',
  download: 'Download code',
  clear: 'Clear',
  copied: 'Full code copied.',
  copyFailed: 'Clipboard access failed. Use Download code instead.',
  downloadStarted: 'Download requested. Check your browser for the save result.',
  paste: 'Paste Base64 or choose a code file',
  placeholder: 'Paste raw Base64, a Data URL, or a complete .b64 package…',
  chooseCode: 'Choose .b64 / .txt file',
  loaded: 'Long code has been captured without displaying it in the text field.',
  selectedCode: 'Code file selected',
  name: 'Save as',
  verified: 'Original size and SHA-256 verified.',
  unverified:
    'Decoded successfully. No original SHA-256 was included, so integrity cannot be compared.',
  saveFile: 'Download restored file',
  safe: 'Decoded content is downloaded as a file, not opened or executed.',
  fileTooLarge: 'This source exceeds the 10 MiB limit. Split it into smaller files.',
  inputTooLarge: 'The Base64 input exceeds the supported size.',
  invalidBase64: 'Invalid Base64 or Data URL. Check the characters and padding.',
  badPackage: 'The .b64 package is incomplete or has invalid metadata.',
  sizeMismatch: 'The restored size does not match the package. Download blocked.',
  hashMismatch: 'SHA-256 does not match the package. Download blocked.',
  hashUnavailable: 'SHA-256 needs a secure connection (HTTPS or localhost).',
  invalidFolder: 'Folder selection has an invalid or duplicate file path.',
  tooManyFiles: 'Choose a folder containing at most 1,000 files.',
  readFailed: 'Cannot read or process this file. Choose it again.',
  singleFile: 'Choose or drop one file, or use Choose folder.',
  largeHint:
    'For files over 10 MiB (up to 50 MiB), you can switch to Base64 vault if you intend to store the original in Telegram.',
}
const vi: typeof en = {
  title: 'Chuyển đổi Base64',
  subtitle: 'Chuyển tệp hoặc thư mục sang Base64, hoặc khôi phục tệp gốc.',
  private: 'Xử lý ngay trên thiết bị',
  privacy:
    'Tệp và mã chỉ ở trong trình duyệt. Không tải lên, không lưu vào Drive hay gửi Telegram.',
  max: 'Tối đa 10 MiB cho một tệp hoặc ZIP sau khi đóng gói. Base64 lớn hơn khoảng 33%; đây là mã hóa định dạng, không phải mã hóa bảo mật.',
  encode: 'Tệp → Base64',
  decode: 'Base64 → Tệp',
  choose: 'Chọn nguồn chuyển đổi',
  file: 'Chọn tệp',
  folder: 'Chọn thư mục',
  drop: 'Chọn hoặc kéo thả tệp vào đây',
  folderNote:
    'Thư mục được đóng gói ZIP không nén. Trình chọn thư mục của trình duyệt không lấy được thư mục rỗng.',
  fileCount: 'Số tệp trong ZIP',
  source: 'Nguồn đã chọn',
  start: 'Chuyển sang Base64',
  restore: 'Khôi phục tệp',
  busy: 'Đang xử lý…',
  result: 'Kết quả',
  noOutput: 'Kết quả sẽ hiển thị ở đây sau khi chuyển đổi.',
  noDecode: 'Tệp khôi phục sẽ hiển thị ở đây.',
  packet: 'Gói .b64',
  packetNote: 'Gồm tên tệp, loại, dung lượng và SHA-256. Tương thích bộ chuyển đổi gốc của anh.',
  dataurl: 'Data URL',
  dataurlNote: 'Kèm loại MIME trong URL data:.',
  raw: 'Base64 thuần',
  rawNote: 'Chỉ chứa mã Base64, không kèm thông tin tệp.',
  preview: 'Chỉ hiển thị bản xem trước. Nút sao chép và tải xuống dùng toàn bộ mã.',
  empty: 'Tệp rỗng: mã Base64 thuần là chuỗi rỗng.',
  bytes: 'Dung lượng gốc',
  chars: 'Số ký tự mã',
  digest: 'SHA-256',
  copy: 'Sao chép toàn bộ',
  download: 'Tải mã xuống',
  clear: 'Xóa',
  copied: 'Đã sao chép toàn bộ mã.',
  copyFailed: 'Không thể truy cập clipboard. Hãy tải mã xuống.',
  downloadStarted: 'Đã yêu cầu tải xuống. Kiểm tra kết quả lưu trong trình duyệt.',
  paste: 'Dán mã Base64 hoặc chọn tệp mã',
  placeholder: 'Dán Base64 thuần, Data URL hoặc toàn bộ gói .b64…',
  chooseCode: 'Chọn tệp .b64 / .txt',
  loaded: 'Đã nhận mã dài mà không hiển thị toàn bộ trong ô văn bản.',
  selectedCode: 'Tệp mã đã chọn',
  name: 'Lưu với tên',
  verified: 'Đã xác minh dung lượng gốc và SHA-256.',
  unverified: 'Đã giải mã. Không có SHA-256 gốc để đối chiếu tính toàn vẹn.',
  saveFile: 'Tải tệp khôi phục xuống',
  safe: 'Nội dung giải mã chỉ được tải xuống, không mở hoặc chạy tự động.',
  fileTooLarge: 'Nguồn vượt giới hạn 10 MiB. Hãy chia thành các tệp nhỏ hơn.',
  inputTooLarge: 'Mã Base64 vượt giới hạn hỗ trợ.',
  invalidBase64: 'Base64 hoặc Data URL không hợp lệ. Kiểm tra ký tự và phần đệm.',
  badPackage: 'Gói .b64 bị thiếu hoặc thông tin tệp không hợp lệ.',
  sizeMismatch: 'Dung lượng khôi phục không khớp gói mã. Đã chặn tải xuống.',
  hashMismatch: 'SHA-256 không khớp gói mã. Đã chặn tải xuống.',
  hashUnavailable: 'SHA-256 cần kết nối an toàn (HTTPS hoặc localhost).',
  invalidFolder: 'Thư mục chứa đường dẫn không hợp lệ hoặc bị trùng.',
  tooManyFiles: 'Chọn thư mục chứa tối đa 1.000 tệp.',
  readFailed: 'Không thể đọc hoặc xử lý tệp. Hãy chọn lại.',
  singleFile: 'Chọn hoặc kéo thả một tệp, hoặc dùng nút Chọn thư mục.',
  largeHint:
    'Với tệp lớn hơn 10 MiB (tối đa 50 MiB), có thể chuyển sang Kho Base64 nếu muốn lưu bản gốc vào Telegram.',
}
const text = computed(() => (locale.value === 'vi' ? vi : en))
type Notice = ErrorCode | 'singleFile' | 'copyFailed'
type Status = 'copied' | 'downloadStarted'
const mode = ref<'encode' | 'decode'>('encode')
const format = ref<OutputFormat>('packet')
const source = shallowRef<File[]>([])
const folder = ref(false)
const sourceName = ref('')
const sourceSize = ref(0)
const encoded = shallowRef<EncodedDocument | null>(null)
const decoded = shallowRef<DecodedDocument | null>(null)
const decodedName = ref('')
const inputText = ref('')
const largeText = ref<string | null>(null)
const inputFile = shallowRef<File | null>(null)
const dragActive = ref(false)
const busy = ref(false)
const error = ref<Notice | null>(null)
const status = ref<Status | null>(null)
let generation = 0

const formats: OutputFormat[] = ['packet', 'dataurl', 'raw']
const output = computed(() => (encoded.value ? renderDocument(encoded.value, format.value) : ''))
const preview = computed(() => output.value.slice(0, PREVIEW_CHARS))
const canDecode = computed(
  () => inputFile.value !== null || largeText.value !== null || inputText.value.length > 0,
)
const formatNote = computed(
  () =>
    ({ packet: text.value.packetNote, dataurl: text.value.dataurlNote, raw: text.value.rawNote })[
      format.value
    ],
)
function sizeLabel(n: number) {
  return n >= 1048576
    ? (n / 1048576).toLocaleString(locale.value, { maximumFractionDigits: 2 }) + ' MiB'
    : n >= 1024
      ? (n / 1024).toLocaleString(locale.value, { maximumFractionDigits: 1 }) + ' KiB'
      : n + ' B'
}
function clearMessages() {
  error.value = null
  status.value = null
}
function reset() {
  generation++
  busy.value = false
  clearMessages()
  source.value = []
  folder.value = false
  sourceName.value = ''
  sourceSize.value = 0
  encoded.value = null
  decoded.value = null
  decodedName.value = ''
  inputText.value = ''
  largeText.value = null
  inputFile.value = null
  dragActive.value = false
}
function changeMode(next: typeof mode.value) {
  if (mode.value === next) return
  reset()
  mode.value = next
}
function useFormat(next: OutputFormat) {
  format.value = next
  clearMessages()
}
onBeforeUnmount(reset)
function notice(exception: unknown): Notice {
  return exception instanceof ConversionError ? exception.code : 'readFailed'
}
function selectFiles(files: File[], isFolder: boolean) {
  reset()
  if (files.length === 0) return
  try {
    if (isFolder) {
      const plan = planFolder(files)
      sourceName.value = plan.name
      sourceSize.value = plan.size
    } else {
      if (files.length !== 1) {
        error.value = 'singleFile'
        return
      }
      const file = files[0]!
      if (file.size > MAX_FILE_BYTES) throw new ConversionError('fileTooLarge')
      sourceName.value = file.name
      sourceSize.value = file.size
    }
    folder.value = isFolder
    source.value = files
  } catch (exception) {
    error.value = notice(exception)
  }
}
function pick(event: Event, isFolder: boolean) {
  const input = event.target as HTMLInputElement
  if (input.files?.length) selectFiles(Array.from(input.files), isFolder)
  input.value = ''
}
function drop(event: DragEvent) {
  dragActive.value = false
  if (!busy.value && event.dataTransfer?.files.length)
    selectFiles(Array.from(event.dataTransfer.files), false)
}
async function runEncode() {
  if (!source.value.length || busy.value) return
  clearMessages()
  busy.value = true
  encoded.value = null
  const id = ++generation
  try {
    const file = source.value[0]!
    const original = folder.value
      ? await storedZip(source.value, () => id !== generation)
      : { bytes: new Uint8Array(await file.arrayBuffer()), name: file.name, mime: file.type }
    if (id !== generation) return
    const doc = await encodeDocument(original.bytes, original.name, original.mime)
    if (id === generation) encoded.value = doc
  } catch (exception) {
    if (id === generation) error.value = notice(exception)
  } finally {
    if (id === generation) busy.value = false
  }
}
function wipeDecode() {
  decoded.value = null
  decodedName.value = ''
  clearMessages()
}
function selectCode(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  reset()
  if (file.size > MAX_INPUT_CHARS) {
    error.value = 'inputTooLarge'
    return
  }
  inputFile.value = file
}
function pasteCode(event: ClipboardEvent) {
  const pasted = event.clipboardData?.getData('text/plain')
  if (pasted === undefined) return
  const area = event.target as HTMLTextAreaElement
  const start = area.selectionStart ?? 0,
    end = area.selectionEnd ?? start
  const length = inputText.value.length - (end - start) + pasted.length
  if (length > MAX_INPUT_CHARS) {
    event.preventDefault()
    wipeDecode()
    error.value = 'inputTooLarge'
    return
  }
  if (length > PREVIEW_CHARS) {
    event.preventDefault()
    largeText.value = inputText.value.slice(0, start) + pasted + inputText.value.slice(end)
    inputText.value = ''
    wipeDecode()
  }
}
async function runDecode() {
  if (!canDecode.value || busy.value) return
  wipeDecode()
  busy.value = true
  const id = ++generation
  try {
    const value = inputFile.value
      ? await inputFile.value.text()
      : (largeText.value ?? inputText.value)
    if (id !== generation) return
    const doc = await decodeDocument(value)
    if (id === generation) {
      decoded.value = doc
      decodedName.value = doc.name
    }
  } catch (exception) {
    if (id === generation) error.value = notice(exception)
  } finally {
    if (id === generation) busy.value = false
  }
}
async function copyCode() {
  if (!encoded.value) return
  const id = generation
  clearMessages()
  try {
    if (!navigator.clipboard?.writeText) throw new Error('clipboard unavailable')
    await navigator.clipboard.writeText(output.value)
    if (id === generation) status.value = 'copied'
  } catch {
    if (id === generation) error.value = 'copyFailed'
  }
}
function saveBlob(blob: Blob, name: string) {
  clearMessages()
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = name
  link.hidden = true
  document.body.appendChild(link)
  try {
    link.click()
    status.value = 'downloadStarted'
  } finally {
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 30000)
  }
}
function downloadCode() {
  if (!encoded.value) return
  const extension =
    format.value === 'packet' ? '.b64' : format.value === 'raw' ? '.base64.txt' : '.dataurl.txt'
  const baseName = Array.from(encoded.value.name).slice(0, 150).join('')
  saveBlob(new Blob([output.value], { type: 'text/plain;charset=utf-8' }), baseName + extension)
}
function downloadFile() {
  if (!decoded.value) return
  saveBlob(
    new Blob([decoded.value.bytes], { type: 'application/octet-stream' }),
    safeDownloadName(decodedName.value),
  )
}
</script>

<template>
  <div class="h-full min-w-0 w-full overflow-y-auto p-4 md:p-6">
    <div class="workspace-fluid space-y-4 pb-6">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div class="flex min-w-0 items-start gap-3">
          <div
            class="flex h-12 w-12 shrink-0 items-center justify-center rounded-2xl bg-primary-100 text-primary-700 dark:bg-primary-900/40 dark:text-primary-200"
          >
            <FileCode :size="25" />
          </div>
          <div class="min-w-0">
            <h1 class="text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
              {{ text.title }}
            </h1>
            <p class="mt-1 text-sm leading-6 text-slate-500 dark:text-slate-400">
              {{ text.subtitle }}
            </p>
          </div>
        </div>
        <span
          class="inline-flex items-center gap-2 rounded-full bg-emerald-50 px-3 py-2 text-xs font-semibold text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-200"
          ><ShieldCheck :size="16" />{{ text.private }}</span
        >
      </header>
      <aside
        class="rounded-2xl border border-slate-200 bg-white/70 p-4 text-sm leading-6 text-slate-600 dark:border-white/10 dark:bg-slate-900/40 dark:text-slate-300"
      >
        <p class="font-medium">{{ text.privacy }}</p>
        <p>{{ text.max }}</p>
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ text.largeHint }}</p>
      </aside>
      <div
        class="grid grid-cols-2 gap-1 rounded-2xl border border-slate-200 bg-white p-1.5 dark:border-white/10 dark:bg-slate-900/60"
      >
        <button
          v-for="item in ['encode', 'decode'] as const"
          :key="item"
          type="button"
          :aria-pressed="mode === item"
          class="flex min-h-12 min-w-0 items-center justify-center gap-2 rounded-xl px-2 text-center text-sm font-semibold focus-visible:outline-2 focus-visible:outline-primary-500"
          :class="
            mode === item
              ? 'bg-primary-600 text-white'
              : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-white/10'
          "
          @click="changeMode(item)"
        >
          <ArrowLeftRight :size="17" class="shrink-0" /><span>{{ text[item] }}</span>
        </button>
      </div>

      <div class="workspace-tool-grid min-w-0">
        <section
          class="min-w-0 space-y-4 rounded-2xl border border-slate-200 bg-white p-4 shadow-sm dark:border-white/10 dark:bg-slate-900/60 md:p-5"
        >
          <div class="flex items-center justify-between gap-2">
            <h2 class="text-lg font-semibold text-slate-900 dark:text-white">
              {{ mode === 'encode' ? text.choose : text.paste }}
            </h2>
            <button type="button" class="b64-secondary shrink-0" @click="reset">
              <Trash2 :size="16" />{{ text.clear }}
            </button>
          </div>
          <template v-if="mode === 'encode'">
            <div
              class="rounded-2xl border-2 border-dashed p-5 text-center transition-colors"
              :class="
                dragActive
                  ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20'
                  : 'border-slate-200 bg-slate-50/60 dark:border-white/15 dark:bg-white/5'
              "
              @dragover.prevent="dragActive = true"
              @dragleave.prevent="dragActive = false"
              @drop.prevent="drop"
            >
              <FileUp :size="32" class="mx-auto text-primary-600 dark:text-primary-300" />
              <p class="my-3 text-sm font-medium text-slate-700 dark:text-slate-200">
                {{ text.drop }}
              </p>
              <div class="grid gap-2 sm:grid-cols-2">
                <label
                  class="b64-secondary cursor-pointer justify-center"
                  :class="{ 'pointer-events-none opacity-50': busy }"
                >
                  <FileCode :size="17" />{{ text.file
                  }}<input
                    type="file"
                    class="sr-only"
                    :disabled="busy"
                    @change="pick($event, false)"
                  />
                </label>
                <label
                  class="b64-secondary cursor-pointer justify-center"
                  :class="{ 'pointer-events-none opacity-50': busy }"
                >
                  <FolderOpen :size="17" />{{ text.folder
                  }}<input
                    type="file"
                    webkitdirectory
                    multiple
                    class="sr-only"
                    :disabled="busy"
                    @change="pick($event, true)"
                  />
                </label>
              </div>
            </div>
            <p class="text-xs leading-5 text-slate-500 dark:text-slate-400">
              {{ text.folderNote }}
            </p>
            <div v-if="source.length" class="rounded-xl bg-slate-50 p-3 text-sm dark:bg-white/5">
              <p class="text-xs font-medium text-slate-500 dark:text-slate-400">
                {{ text.source }}
              </p>
              <p class="mt-1 break-all font-medium text-slate-800 dark:text-slate-100">
                {{ sourceName }}
              </p>
              <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">
                {{ sizeLabel(sourceSize)
                }}<span v-if="folder"> · {{ text.fileCount }}: {{ source.length }}</span>
              </p>
            </div>
            <button
              type="button"
              class="b64-primary w-full"
              :disabled="!source.length || busy"
              @click="runEncode"
            >
              <FileCode :size="18" />{{ busy ? text.busy : text.start }}
            </button>
          </template>
          <template v-else>
            <textarea
              v-if="!inputFile && largeText === null"
              v-model="inputText"
              :aria-label="text.paste"
              :placeholder="text.placeholder"
              :disabled="busy"
              :maxlength="MAX_INPUT_CHARS"
              class="b64-input min-h-44 resize-y font-mono text-xs"
              @input="wipeDecode"
              @paste="pasteCode"
            />
            <div
              v-else
              class="rounded-xl bg-slate-50 p-3 text-sm text-slate-700 dark:bg-white/5 dark:text-slate-200"
            >
              <p class="font-semibold">{{ inputFile ? text.selectedCode : text.loaded }}</p>
              <p v-if="inputFile" class="mt-1 break-all">
                {{ inputFile.name }} · {{ sizeLabel(inputFile.size) }}
              </p>
              <p v-else class="mt-1">
                {{ text.chars }}: {{ (largeText?.length ?? 0).toLocaleString(locale) }}
              </p>
            </div>
            <label
              class="b64-secondary w-full cursor-pointer justify-center"
              :class="{ 'pointer-events-none opacity-50': busy }"
              ><FileUp :size="18" />{{ text.chooseCode
              }}<input
                type="file"
                accept=".b64,.txt,text/plain"
                class="sr-only"
                :disabled="busy"
                @change="selectCode"
            /></label>
            <button
              type="button"
              class="b64-primary w-full"
              :disabled="!canDecode || busy"
              @click="runDecode"
            >
              <ArrowLeftRight :size="18" />{{ busy ? text.busy : text.restore }}
            </button>
          </template>
        </section>

        <section
          class="min-w-0 space-y-4 rounded-2xl border border-slate-200 bg-white p-4 shadow-sm dark:border-white/10 dark:bg-slate-900/60 md:p-5"
        >
          <h2 class="text-lg font-semibold text-slate-900 dark:text-white">{{ text.result }}</h2>
          <template v-if="mode === 'encode'">
            <div
              class="grid grid-cols-3 gap-1 rounded-xl bg-slate-100 p-1 dark:bg-white/5"
              role="group"
              :aria-label="text.result"
            >
              <button
                v-for="choice in formats"
                :key="choice"
                type="button"
                :aria-pressed="format === choice"
                class="min-h-11 min-w-0 rounded-lg px-1.5 text-center text-xs font-semibold focus-visible:outline-2 focus-visible:outline-primary-500"
                :class="
                  format === choice
                    ? 'bg-white text-primary-700 shadow-sm dark:bg-slate-700 dark:text-primary-100'
                    : 'text-slate-600 dark:text-slate-300'
                "
                @click="useFormat(choice)"
              >
                {{ text[choice] }}
              </button>
            </div>
            <p class="text-xs leading-5 text-slate-500 dark:text-slate-400">{{ formatNote }}</p>
            <template v-if="encoded">
              <div
                class="grid grid-cols-2 gap-2 rounded-xl bg-slate-50 p-3 text-sm dark:bg-white/5"
              >
                <div>
                  <p class="text-xs text-slate-500 dark:text-slate-400">{{ text.bytes }}</p>
                  <p class="font-semibold text-slate-800 dark:text-slate-100">
                    {{ sizeLabel(encoded.size) }}
                  </p>
                </div>
                <div>
                  <p class="text-xs text-slate-500 dark:text-slate-400">{{ text.chars }}</p>
                  <p class="font-semibold text-slate-800 dark:text-slate-100">
                    {{ output.length.toLocaleString(locale) }}
                  </p>
                </div>
                <div class="col-span-2">
                  <p class="text-xs text-slate-500 dark:text-slate-400">{{ text.digest }}</p>
                  <p class="break-all font-mono text-xs text-slate-700 dark:text-slate-300">
                    {{ encoded.sha256 }}
                  </p>
                </div>
              </div>
              <p
                v-if="output.length > PREVIEW_CHARS"
                class="rounded-lg bg-amber-50 p-2 text-xs leading-5 text-amber-900 dark:bg-amber-900/30 dark:text-amber-200"
              >
                {{ text.preview }}
              </p>
              <p v-if="!output" class="text-sm text-slate-500 dark:text-slate-400">
                {{ text.empty }}
              </p>
              <textarea
                v-else
                :value="preview"
                :aria-label="text.result"
                readonly
                spellcheck="false"
                class="b64-input min-h-32 resize-y font-mono text-xs"
              />
              <div class="grid gap-2 sm:grid-cols-2">
                <button class="b64-secondary justify-center" type="button" @click="copyCode">
                  <Clipboard :size="17" />{{ text.copy }}</button
                ><button class="b64-primary" type="button" @click="downloadCode">
                  <ArrowDownToLine :size="17" />{{ text.download }}
                </button>
              </div>
            </template>
            <p
              v-else
              class="rounded-xl border border-dashed border-slate-200 p-6 text-center text-sm leading-6 text-slate-500 dark:border-white/10 dark:text-slate-400"
            >
              {{ text.noOutput }}
            </p>
          </template>
          <template v-else>
            <template v-if="decoded">
              <div
                class="rounded-xl border p-3 text-sm leading-6"
                :class="
                  decoded.verified
                    ? 'border-emerald-200 bg-emerald-50 text-emerald-900 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-200'
                    : 'border-slate-200 bg-slate-50 text-slate-700 dark:border-white/10 dark:bg-white/5 dark:text-slate-200'
                "
              >
                <CheckCircle2 :size="18" class="mr-1 inline" />{{
                  decoded.verified ? text.verified : text.unverified
                }}
              </div>
              <dl class="space-y-2 text-sm text-slate-700 dark:text-slate-200">
                <div>
                  <dt class="text-xs text-slate-500 dark:text-slate-400">{{ text.bytes }}</dt>
                  <dd>{{ sizeLabel(decoded.size) }}</dd>
                </div>
                <div>
                  <dt class="text-xs text-slate-500 dark:text-slate-400">{{ text.digest }}</dt>
                  <dd class="break-all font-mono text-xs">{{ decoded.sha256 }}</dd>
                </div>
              </dl>
              <label class="block text-sm font-medium text-slate-700 dark:text-slate-200"
                >{{ text.name
                }}<input v-model="decodedName" class="b64-input mt-1 min-h-11" maxlength="180"
              /></label>
              <button type="button" class="b64-primary w-full" @click="downloadFile">
                <ArrowDownToLine :size="17" />{{ text.saveFile }}
              </button>
              <p class="text-xs leading-5 text-slate-500 dark:text-slate-400">{{ text.safe }}</p>
            </template>
            <p
              v-else
              class="rounded-xl border border-dashed border-slate-200 p-6 text-center text-sm leading-6 text-slate-500 dark:border-white/10 dark:text-slate-400"
            >
              {{ text.noDecode }}
            </p>
          </template>
        </section>
      </div>
      <p
        v-if="error"
        role="alert"
        class="rounded-xl border border-red-200 bg-red-50 p-3 text-sm font-medium text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200"
      >
        {{ text[error] }}
      </p>
      <p
        v-if="status"
        role="status"
        class="rounded-xl border border-emerald-200 bg-emerald-50 p-3 text-sm text-emerald-900 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-200"
      >
        {{ text[status] }}
      </p>
    </div>
  </div>
</template>

<style scoped>
.b64-primary,
.b64-secondary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  min-height: 44px;
  padding: 0.625rem 0.875rem;
  border-radius: 0.75rem;
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.3;
  transition: background-color 0.2s;
  text-align: center;
}
.b64-primary {
  color: white;
  background: var(--color-primary-600, #2563eb);
}
.b64-primary:hover:not(:disabled) {
  background: var(--color-primary-700, #1d4ed8);
}
.b64-secondary {
  color: #475569;
  border: 1px solid #cbd5e1;
  background: transparent;
}
.b64-secondary:hover {
  background: #f1f5f9;
}
.b64-input {
  display: block;
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  border: 1px solid #cbd5e1;
  padding: 0.75rem;
  border-radius: 0.75rem;
  color: #1e293b;
  background: #fff;
  overflow-wrap: anywhere;
}
.b64-primary:disabled,
.b64-secondary:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.b64-primary:focus-visible,
.b64-secondary:focus-visible,
.b64-secondary:focus-within,
.b64-input:focus-visible {
  outline: 2px solid var(--color-primary-500, #3b82f6);
  outline-offset: 2px;
}
:global(.dark) .b64-secondary {
  color: #e2e8f0;
  border-color: #475569;
}
:global(.dark) .b64-secondary:hover {
  background: #334155;
}
:global(.dark) .b64-input {
  border-color: #475569;
  background: #0f172a;
  color: #e2e8f0;
}
</style>
