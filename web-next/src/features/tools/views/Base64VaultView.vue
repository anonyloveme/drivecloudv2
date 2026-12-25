<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowDownToLine, Cloud, FileUp, RefreshCw, ShieldCheck, Trash2, X } from '@lucide/vue'
import { vaultApi } from '../lib/vaultClient'
import {
  downloadPath,
  isPending,
  isDownloadable,
  isDeletable,
  needsReconciliation,
  percent,
  MAX_VAULT_BYTES,
  vaultErrorCode,
  vaultDiagnosticCode,
  type VaultDiagnostic,
  type VaultAsset,
  type VaultInventory,
  type VaultErrorCode,
  type VaultFormat,
  type VaultState,
  type UploadHandle,
} from '../lib/vaultContracts'
const emit = defineEmits<{ transfer: [active: boolean] }>()
const { locale } = useI18n({ useScope: 'global' })
const en = {
  title: 'Base64 vault',
  subtitle: 'Store the original file once, then convert it to Base64 when you download.',
  retention: 'Drive account restricted • kept until you delete',
  notice:
    'This mode stores the selected original in your Telegram storage, separately from My Files. The server streams the Base64 code when you download; no inflated copy is saved. Anyone with access to the configured Telegram storage group (or privileged administrators) may see or retrieve the original. Separate Drive inventory is not Telegram-level privacy or encryption.',
  limits:
    '50 MiB per file in this release, with quota protection. Folder upload, server decoding and pause/resume are not supported yet. You can cancel an active upload.',
  storage: 'Vault storage',
  assets: 'Assets',
  choose: 'Select one file',
  drop: 'Choose or drop a file',
  file: 'Choose file',
  upload: 'Store original in vault',
  selected: 'Selected file',
  selectedNone: 'No file selected',
  estimate: 'Approximate Base64 size',
  uploadExplanation:
    'The selected file will be sent to your Telegram storage. Click Store original only if you intend to retain it and accept who can access the Telegram original.',
  sending: 'Transferring…',
  unavailable: 'Vault unavailable',
  refresh: 'Refresh',
  loading: 'Loading inventory…',
  empty: 'Your vault is empty. Store a file to get started.',
  inventory: 'Your Base64 assets',
  receivingBytes: 'Received by server',
  telegramBytes: 'Sent to Telegram',
  browserBytes: 'Sent by this browser',
  hash: 'SHA-256',
  reserved: 'Waiting to upload',
  receiving: 'Receiving file',
  storing: 'Storing original in Telegram',
  ready: 'Ready',
  failed: 'Failed — not stored',
  cancelled: 'Cancelled',
  uncertain: 'Requires reconciliation',
  delete_pending: 'Deletion pending',
  raw: 'Raw Base64',
  dataurl: 'Data URL',
  packet: 'Full .b64 package',
  download: 'Download code',
  cancel: 'Cancel transfer',
  remove: 'Delete original',
  retryDelete: 'Retry verified deletion',
  recoveredNotice: 'The original bytes were verified by SHA-256, but Telegram returned a different filename. A ready asset can be downloaded; automatic deletion is blocked and the asset remains in quota. Keep this reference for an administrator.',
  recovered_filename_deletion_blocked: 'Automatic deletion is blocked because the Telegram filename differed from the original marker.',
  confirmTitle: 'Delete this vault asset?',
  confirmText:
    'This removes access and deletes the original only if its exact Telegram document is verified. If deletion cannot be verified, the asset stays in the inventory.',
  confirm: 'Delete original',
  keep: 'Keep asset',
  reconcile:
    'The Telegram result is uncertain. The server will not delete an unknown document. Use Reconcile to verify only the exact stored marker and original hash; you may request verified deletion. Unverified assets retain quota and cannot be silently forgotten. If it remains unresolved, provide the asset reference to the administrator.',
  pendingDelete:
    'This asset cannot be downloaded while deletion is pending. Retry only verified deletion; the backend retains unresolved records.',
  pending: 'An upload is already reserved or active. Wait or cancel it before adding another file.',
  reference: 'Copy asset reference',
  reconcileAction: 'Reconcile',
  diagnosticLabel: 'Diagnostic code (no remote data):',
  reconciled: 'Exact original verified. Inventory updated.',
  stillPending:
    'Exact document verified but deletion is still pending. Retry verified deletion or retain the reference.',
  copied: 'Reference copied.',
  copyFailed: 'Unable to copy. You can select the reference shown below.',
  requested: 'Download requested. Check the browser’s download list.',
  cancelRequested:
    'Cancellation requested. The final state may need reconciliation; see the inventory.',
  complete: 'Original stored and verified. Base64 download is ready.',
  deleted: 'Asset deleted.',
  noPause: 'Pause/resume is not available in this version.',
  invalidFile: 'Choose one file no larger than 50 MiB.',
  unmount: 'A transfer is in progress. Leaving may interrupt it; review the vault if that happens.',
  asset_not_found: 'This asset is unavailable for your account.',
  invalid_input: 'Invalid request or file. Check the 50 MiB limit.',
  vault_limit: 'Vault quota or asset limit reached. Delete unused assets to free space.',
  vault_busy: 'A transfer or reservation is active. Try again shortly.',
  vault_rate_limit: 'Too many requests. Wait a minute, then refresh.',
  vault_state_conflict: 'This asset changed state. Refresh the inventory.',
  storage_unavailable:
    'The verified Telegram storage is unavailable. Check setup or try again later.',
  integrity_mismatch: 'Integrity verification failed. No unverified download is provided.',
  staging_capacity: 'Server temporary storage is too low.',
  reconciliation_required:
    'This asset requires reconciliation. No unknown Telegram document was deleted.',
  vault_unavailable: 'This server does not have the vault enabled.',
  vault_cancelled: 'Transfer cancelled; check the asset state.',
  unauthorized: 'Session expired. Sign in again.',
  csrf: 'Session security token unavailable. Refresh the page before trying again.',
  network: 'Connection interrupted. Refresh the inventory before retrying; do not resend blindly.',
  invalid_response: 'Unexpected server response. Refresh to verify actual state.',
  vault_failed: 'The operation could not finish. Refresh to check the real state.',
}
const vi: typeof en = {
  title: 'Kho Base64',
  subtitle: 'Lưu tệp gốc một lần, chuyển đổi Base64 theo nhu cầu khi tải xuống.',
  retention: 'Giới hạn theo tài khoản Drive • giữ đến khi xóa',
  notice:
    'Chế độ này lưu tệp gốc đã chọn trong Telegram, tách biệt khỏi Tệp của tôi. Máy chủ tạo luồng mã Base64 khi tải xuống, không lưu thêm bản mã phình dung lượng. Người có quyền truy cập nhóm Telegram lưu trữ hoặc quản trị viên có đặc quyền vẫn có thể xem/lấy tệp gốc. Kho riêng trên Drive không đồng nghĩa riêng tư ở Telegram hoặc mã hóa bảo mật.',
  limits:
    'Bản này hỗ trợ tối đa 50 MiB mỗi tệp, có giới hạn dung lượng để bảo vệ hệ thống. Chưa hỗ trợ tải thư mục, giải mã trên máy chủ hoặc tạm dừng/tiếp tục. Có thể hủy lượt tải đang chạy.',
  storage: 'Dung lượng kho',
  assets: 'Tài sản',
  choose: 'Chọn một tệp',
  drop: 'Chọn hoặc kéo thả tệp',
  file: 'Chọn tệp',
  upload: 'Lưu tệp gốc vào kho',
  selected: 'Tệp đã chọn',
  selectedNone: 'Chưa chọn tệp',
  estimate: 'Dung lượng Base64 ước tính',
  uploadExplanation:
    'Tệp được chọn sẽ gửi vào bộ lưu trữ Telegram. Chỉ bấm Lưu tệp gốc khi muốn giữ tệp và chấp nhận quyền truy cập tệp gốc trên Telegram.',
  sending: 'Đang chuyển…',
  unavailable: 'Kho chưa khả dụng',
  refresh: 'Làm mới',
  loading: 'Đang tải danh sách…',
  empty: 'Kho của bạn đang trống. Hãy lưu một tệp để bắt đầu.',
  inventory: 'Tài sản Base64 của bạn',
  receivingBytes: 'Máy chủ đã nhận',
  telegramBytes: 'Đã gửi đến Telegram',
  browserBytes: 'Trình duyệt đã gửi',
  hash: 'SHA-256',
  reserved: 'Đang chờ gửi',
  receiving: 'Đang nhận tệp',
  storing: 'Đang lưu tệp gốc vào Telegram',
  ready: 'Sẵn sàng',
  failed: 'Thất bại — chưa lưu',
  cancelled: 'Đã hủy',
  uncertain: 'Cần đối soát',
  delete_pending: 'Chờ xóa',
  raw: 'Base64 thuần',
  dataurl: 'Data URL',
  packet: 'Gói .b64 đầy đủ',
  download: 'Tải mã xuống',
  cancel: 'Hủy lượt tải',
  remove: 'Xóa tệp gốc',
  retryDelete: 'Thử xóa đã xác minh',
  recoveredNotice: 'Đã kiểm tra SHA-256 đúng với tệp gốc, nhưng Telegram trả về tên tệp khác. Có thể tải xuống nếu tệp ở trạng thái Sẵn sàng; hệ thống chặn xóa tự động và vẫn tính dung lượng tệp. Hãy giữ mã tham chiếu cho quản trị viên.',
  recovered_filename_deletion_blocked: 'Không thể xóa tự động vì tên tệp Telegram khác với marker ban đầu.',
  confirmTitle: 'Xóa tài sản này khỏi kho?',
  confirmText:
    'Hệ thống ngừng cấp quyền truy cập và chỉ xóa tệp gốc khi xác minh đúng tài liệu Telegram. Nếu không xác minh được, tài sản vẫn ở trong danh sách.',
  confirm: 'Xóa tệp gốc',
  keep: 'Giữ tài sản',
  reconcile:
    'Kết quả trên Telegram chưa rõ. Máy chủ không xóa tài liệu không xác định. Bấm Đối soát để xác minh đúng marker lưu trữ và SHA-256 gốc; có thể yêu cầu xóa đã xác minh. Tài sản chưa xác minh vẫn tính dung lượng, không thể bỏ qua âm thầm. Nếu chưa xử lý được, gửi mã tham chiếu tài sản cho quản trị viên.',
  pendingDelete:
    'Không thể tải xuống trong lúc tài sản chờ xóa. Chỉ thử lại xóa đã xác minh; máy chủ giữ bản ghi chưa xử lý được.',
  pending: 'Đã có một lượt đang chờ hoặc đang tải. Chờ hoàn tất hoặc hủy trước khi thêm tệp.',
  reference: 'Sao chép mã tham chiếu',
  reconcileAction: 'Đối soát',
  diagnosticLabel: 'Mã chẩn đoán (không chứa dữ liệu Telegram):',
  reconciled: 'Đã xác minh đúng tệp gốc. Danh sách đã cập nhật.',
  stillPending:
    'Đã xác minh đúng tài liệu nhưng vẫn chờ xóa. Thử xóa đã xác minh hoặc giữ mã tham chiếu.',
  copied: 'Đã sao chép mã tham chiếu.',
  copyFailed: 'Không thể sao chép. Có thể chọn mã tham chiếu hiển thị bên dưới.',
  requested: 'Đã yêu cầu tải xuống. Kiểm tra danh sách tải xuống trên trình duyệt.',
  cancelRequested: 'Đã yêu cầu hủy. Trạng thái cuối có thể cần đối soát; hãy xem danh sách.',
  complete: 'Đã lưu và xác minh tệp gốc. Có thể tải mã Base64 xuống.',
  deleted: 'Đã xóa tài sản.',
  noPause: 'Phiên bản này chưa hỗ trợ tạm dừng và tiếp tục.',
  invalidFile: 'Chọn một tệp không vượt quá 50 MiB.',
  unmount: 'Có lượt tải đang chạy. Rời trang có thể làm gián đoạn; hãy kiểm tra kho sau đó.',
  asset_not_found: 'Tài sản không khả dụng cho tài khoản của bạn.',
  invalid_input: 'Yêu cầu hoặc tệp không hợp lệ. Kiểm tra giới hạn 50 MiB.',
  vault_limit:
    'Đã đạt giới hạn dung lượng hoặc số tài sản. Xóa tài sản không cần để giải phóng chỗ.',
  vault_busy: 'Có lượt tải hoặc đặt chỗ đang chạy. Hãy thử lại sau.',
  vault_rate_limit: 'Quá nhiều yêu cầu. Chờ một phút rồi làm mới.',
  vault_state_conflict: 'Trạng thái tài sản đã đổi. Hãy làm mới danh sách.',
  storage_unavailable:
    'Không thể kết nối bộ lưu trữ Telegram đã xác minh. Kiểm tra thiết lập hoặc thử lại.',
  integrity_mismatch: 'Kiểm tra toàn vẹn không đạt. Không cấp bản tải xuống chưa xác minh.',
  staging_capacity: 'Dung lượng tạm trên máy chủ không đủ.',
  reconciliation_required: 'Tài sản cần đối soát. Không xóa tài liệu Telegram chưa xác định.',
  vault_unavailable: 'Máy chủ hiện chưa bật kho Base64.',
  vault_cancelled: 'Đã hủy lượt tải; hãy xem trạng thái tài sản.',
  unauthorized: 'Phiên đăng nhập đã hết hạn. Hãy đăng nhập lại.',
  csrf: 'Không có mã bảo mật phiên. Làm mới trang trước khi thử lại.',
  network:
    'Kết nối gián đoạn. Làm mới danh sách trước khi thử lại, không gửi trùng khi chưa rõ trạng thái.',
  invalid_response: 'Phản hồi máy chủ không đúng định dạng. Làm mới để xác minh trạng thái thực.',
  vault_failed: 'Không thể hoàn tất thao tác. Làm mới để kiểm tra trạng thái thật.',
}
const text = computed(() => (locale.value === 'vi' ? vi : en))
type Notice = VaultErrorCode | 'invalidFile' | 'copyFailed'
type Status =
  | 'copied'
  | 'requested'
  | 'cancelRequested'
  | 'complete'
  | 'deleted'
  | 'reconciled'
  | 'stillPending'
const inventory = shallowRef<VaultInventory | null>(null)
const items = computed(() => inventory.value?.items ?? [])
const totalBytes = computed(() => items.value.reduce((n, a) => n + a.size, 0))
const selected = shallowRef<File | null>(null)
const uploadBusy = ref(false)
const activeID = ref<string | null>(null)
const browserProgress = ref(0)
const actionBusy = ref<string | null>(null)
const confirmID = ref<string | null>(null)
const selectedFormats = ref<Record<string, VaultFormat>>({})
const loadError = ref<VaultErrorCode | null>(null)
const error = ref<Notice | null>(null)
const diagnostic = ref<VaultDiagnostic | null>(null)
const status = ref<Status | null>(null)
const loading = ref(false)
const drag = ref(false)
const pending = computed(() => items.value.some((a) => isPending(a.state)))
const full = computed(
  () =>
    !!inventory.value &&
    (items.value.length >= inventory.value.max_assets ||
      totalBytes.value + (selected.value?.size ?? 0) > inventory.value.owner_quota),
)
const canUpload = computed(
  () =>
    !!selected.value &&
    !!inventory.value &&
    !loadError.value &&
    !uploadBusy.value &&
    !pending.value &&
    !full.value,
)
const estimate = computed(() => (selected.value ? 4 * Math.ceil(selected.value.size / 3) : 0))
let disposed = false
let pollTimer: number | undefined
let pollController: AbortController | null = null
let xhr: UploadHandle | null = null
function sizeLabel(n: number): string {
  if (n >= 1048576)
    return (n / 1048576).toLocaleString(locale.value, { maximumFractionDigits: 2 }) + ' MiB'
  if (n >= 1024)
    return (n / 1024).toLocaleString(locale.value, { maximumFractionDigits: 1 }) + ' KiB'
  return n.toLocaleString(locale.value) + ' B'
}
function clearMessages() {
  diagnostic.value = null
  error.value = null
  status.value = null
}
function upsert(a: VaultAsset) {
  if (!inventory.value) return
  const known = inventory.value.items.filter((x) => x.id !== a.id)
  inventory.value = {
    ...inventory.value,
    items: [a, ...known].sort((x, y) => y.created_unix - x.created_unix),
  }
}
function schedule() {
  if (pollTimer !== undefined) window.clearTimeout(pollTimer)
  if (!disposed && (uploadBusy.value || pending.value))
    pollTimer = window.setTimeout(
      () => {
        void refresh(true)
      },
      loadError.value ? 3500 : 1500,
    )
}
async function refresh(silent = false) {
  if (disposed || loading.value) return
  loading.value = true
  const c = new AbortController()
  pollController = c
  try {
    const data = await vaultApi.list(c.signal)
    if (!disposed) {
      inventory.value = data
      loadError.value = null
    }
  } catch (exception) {
    if (!disposed && !c.signal.aborted) {
      loadError.value = vaultErrorCode(exception)
      if (!silent || loadError.value === 'unauthorized') inventory.value = null
    }
  } finally {
    if (!disposed) {
      loading.value = false
      pollController = null
      schedule()
    }
  }
}
function choose(files: File[]) {
  if (uploadBusy.value) return
  clearMessages()
  if (files.length !== 1 || files[0]!.size > (inventory.value?.max_bytes ?? MAX_VAULT_BYTES)) {
    selected.value = null
    error.value = 'invalidFile'
    return
  }
  selected.value = files[0]!
}
function pick(event: Event) {
  const input = event.target as HTMLInputElement
  if (input.files?.length) choose(Array.from(input.files))
  input.value = ''
}
function drop(event: DragEvent) {
  drag.value = false
  if (event.dataTransfer?.files.length) choose(Array.from(event.dataTransfer.files))
}
async function store() {
  if (!canUpload.value || !selected.value) return
  const file = selected.value
  clearMessages()
  uploadBusy.value = true
  emit('transfer', true)
  browserProgress.value = 0
  schedule()
  try {
    // Reservation is explicit, one file only; raw request never retries itself.
    const a = await vaultApi.reserve(file)
    if (disposed) return
    activeID.value = a.id
    upsert(a)
    xhr = vaultApi.upload(a.id, file, (n) => {
      if (!disposed && activeID.value === a.id) browserProgress.value = n
    })
    const result = await xhr.promise
    if (!disposed) {
      upsert(result)
      if (result.state === 'ready') {
        status.value = 'complete'
        selected.value = null
      } else {
        status.value = 'cancelRequested'
      }
    }
  } catch (exception) {
    if (!disposed) {
      const code = vaultErrorCode(exception)
      if (code === 'vault_cancelled') status.value = 'cancelRequested'
      else error.value = code
    }
  } finally {
    xhr = null
    if (!disposed) {
      activeID.value = null
      uploadBusy.value = false
      emit('transfer', false)
      await refresh(true)
    }
  }
}
async function cancel(a: VaultAsset) {
  if (actionBusy.value || !isPending(a.state)) return
  clearMessages()
  actionBusy.value = a.id
  try {
    await vaultApi.cancel(a.id)
    if (!disposed) {
      if (activeID.value === a.id) xhr?.abort()
      status.value = 'cancelRequested'
    }
  } catch (exception) {
    if (!disposed) error.value = vaultErrorCode(exception)
  } finally {
    if (!disposed) {
      actionBusy.value = null
      await refresh(true)
    }
  }
}
async function remove(a: VaultAsset) {
  if (actionBusy.value || confirmID.value !== a.id || !isDeletable(a.state, a.deletion_blocked)) return
  clearMessages()
  actionBusy.value = a.id
  try {
    await vaultApi.delete(a.id)
    if (!disposed) {
      if (inventory.value)
        inventory.value = {
          ...inventory.value,
          items: inventory.value.items.filter((i) => i.id !== a.id),
        }
      confirmID.value = null
      status.value = 'deleted'
    }
  } catch (exception) {
    if (!disposed) {
      error.value = vaultErrorCode(exception)
      confirmID.value = null
    }
  } finally {
    if (!disposed) {
      actionBusy.value = null
      await refresh(true)
    }
  }
}
async function reconcile(a: VaultAsset) {
  if (actionBusy.value || !needsReconciliation(a.state)) return
  clearMessages()
  actionBusy.value = a.id
  try {
    const result = await vaultApi.reconcile(a.id)
    if (!disposed) {
      upsert(result)
      status.value = result.state === 'delete_pending' ? 'stillPending' : 'reconciled'
    }
  } catch (exception) {
    if (!disposed) {
      error.value = vaultErrorCode(exception)
      diagnostic.value = vaultDiagnosticCode(exception)
    }
  } finally {
    if (!disposed) {
      actionBusy.value = null
      await refresh(true)
    }
  }
}
function format(a: VaultAsset): VaultFormat {
  return selectedFormats.value[a.id] ?? 'packet'
}
function setFormat(a: VaultAsset, event: Event) {
  const f = (event.target as HTMLSelectElement).value
  if (f === 'packet' || f === 'raw' || f === 'dataurl')
    selectedFormats.value = { ...selectedFormats.value, [a.id]: f }
}
function downloaded() {
  clearMessages()
  status.value = 'requested'
}
async function copyReference(a: VaultAsset) {
  clearMessages()
  try {
    if (!navigator.clipboard?.writeText) throw new Error('clipboard unavailable')
    await navigator.clipboard.writeText(a.id)
    if (!disposed) status.value = 'copied'
  } catch {
    if (!disposed) error.value = 'copyFailed'
  }
}
function stateClass(s: VaultState) {
  if (s === 'ready')
    return 'bg-emerald-50 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-200'
  if (s === 'uncertain' || s === 'delete_pending' || s === 'failed')
    return 'bg-amber-50 text-amber-900 dark:bg-amber-900/30 dark:text-amber-200'
  if (isPending(s))
    return 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-200'
  return 'bg-slate-100 text-slate-600 dark:bg-white/10 dark:text-slate-300'
}
function beforeUnload(event: BeforeUnloadEvent) {
  if (uploadBusy.value) {
    event.preventDefault()
    event.returnValue = ''
  }
}
function onFocus() {
  if (!uploadBusy.value) inventory.value = null
  void refresh(true)
}
onMounted(() => {
  window.addEventListener('beforeunload', beforeUnload)
  window.addEventListener('focus', onFocus)
  void refresh()
})
onBeforeUnmount(() => {
  disposed = true
  if (pollTimer !== undefined) window.clearTimeout(pollTimer)
  pollController?.abort()
  xhr?.abort()
  window.removeEventListener('beforeunload', beforeUnload)
  window.removeEventListener('focus', onFocus)
})
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto px-3 py-4 md:p-6">
    <div class="w-full min-w-0 space-y-5 pb-6">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div class="flex min-w-0 items-start gap-3">
          <div
            class="flex h-12 w-12 shrink-0 items-center justify-center rounded-2xl bg-primary-100 text-primary-700 dark:bg-primary-900/40 dark:text-primary-200"
          >
            <Cloud :size="24" />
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
          ><ShieldCheck :size="16" class="shrink-0" />{{ text.retention }}</span
        >
      </header>
      <aside
        class="rounded-2xl border border-slate-200 bg-white p-4 text-sm leading-6 text-slate-600 dark:border-white/10 dark:bg-slate-900/50 dark:text-slate-300"
      >
        <p class="font-medium">{{ text.notice }}</p>
        <p class="mt-1 text-xs">{{ text.limits }}</p>
      </aside>
      <div
        v-if="loadError"
        role="alert"
        class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-200"
      >
        <div class="min-w-0">
          <p class="font-semibold">{{ text.unavailable }}</p>
          <p>{{ text[loadError] }}</p>
        </div>
        <button type="button" class="vault-secondary" :disabled="loading" @click="refresh()">
          <RefreshCw :size="16" />{{ text.refresh }}
        </button>
      </div>
      <p
        v-if="error"
        role="alert"
        class="rounded-xl border border-red-200 bg-red-50 p-3 text-sm font-medium text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200"
      >
        {{ text[error] }}
        <span v-if="diagnostic" class="mt-1 block break-words text-xs">{{ text.diagnosticLabel }} {{ diagnostic }}</span>
      </p>
      <p
        v-if="status"
        role="status"
        class="rounded-xl border border-emerald-200 bg-emerald-50 p-3 text-sm font-medium text-emerald-900 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-200"
      >
        {{ text[status] }}
      </p>
      <div
        class="grid min-w-0 grid-cols-1 gap-4 xl:grid-cols-[minmax(300px,0.8fr)_minmax(0,1.4fr)] xl:items-start"
      >
        <section
          class="min-w-0 space-y-4 rounded-2xl border border-slate-200 bg-white p-4 dark:border-white/10 dark:bg-slate-900/60 md:p-5"
        >
          <div v-if="inventory" class="space-y-2 rounded-xl bg-slate-50 p-3 dark:bg-white/5">
            <div
              class="flex flex-wrap justify-between gap-2 text-xs font-medium text-slate-600 dark:text-slate-300"
            >
              <span
                >{{ text.storage }}: {{ sizeLabel(totalBytes) }} /
                {{ sizeLabel(inventory.owner_quota) }}</span
              ><span>{{ text.assets }}: {{ items.length }} / {{ inventory.max_assets }}</span>
            </div>
            <div
              class="h-2 overflow-hidden rounded-full bg-slate-200 dark:bg-white/10"
              role="progressbar"
              :aria-label="text.storage"
              :aria-valuenow="percent(totalBytes, inventory.owner_quota)"
            >
              <div
                class="h-full bg-primary-600"
                :style="{ width: percent(totalBytes, inventory.owner_quota) + '%' }"
              />
            </div>
          </div>
          <h2 class="text-lg font-semibold text-slate-900 dark:text-white">{{ text.choose }}</h2>
          <div
            class="rounded-2xl border-2 border-dashed p-5 text-center"
            :class="
              drag
                ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20'
                : 'border-slate-200 bg-slate-50/60 dark:border-white/15 dark:bg-white/5'
            "
            @dragover.prevent="drag = true"
            @dragleave.prevent="drag = false"
            @drop.prevent="drop"
          >
            <FileUp :size="32" class="mx-auto text-primary-600 dark:text-primary-300" />
            <p class="my-3 text-sm font-medium text-slate-700 dark:text-slate-200">
              {{ text.drop }}
            </p>
            <label
              class="vault-secondary w-full cursor-pointer"
              :class="{ 'pointer-events-none opacity-50': uploadBusy }"
              ><FileUp :size="17" />{{ text.file
              }}<input type="file" class="sr-only" :disabled="uploadBusy" @change="pick"
            /></label>
          </div>
          <div v-if="selected" class="rounded-xl bg-slate-50 p-3 text-sm dark:bg-white/5">
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0">
                <p class="text-xs text-slate-500 dark:text-slate-400">{{ text.selected }}</p>
                <p class="mt-1 break-all font-semibold text-slate-800 dark:text-slate-100">
                  {{ selected.name }}
                </p>
              </div>
              <button
                type="button"
                class="vault-secondary shrink-0 px-2"
                :disabled="uploadBusy"
                :aria-label="text.selectedNone"
                @click="selected = null"
              >
                <X :size="17" />
              </button>
            </div>
            <p class="mt-1 text-xs text-slate-600 dark:text-slate-300">
              {{ sizeLabel(selected.size) }} · {{ text.estimate }}: {{ sizeLabel(estimate) }}
            </p>
          </div>
          <p v-else class="text-xs text-slate-500 dark:text-slate-400">{{ text.selectedNone }}</p>
          <p class="text-xs leading-5 text-slate-600 dark:text-slate-300">
            {{ text.uploadExplanation }}
          </p>
          <p
            v-if="pending && !uploadBusy"
            class="rounded-lg bg-amber-50 p-2 text-xs text-amber-900 dark:bg-amber-950/40 dark:text-amber-200"
          >
            {{ text.pending }}
          </p>
          <p
            v-if="full"
            class="rounded-lg bg-amber-50 p-2 text-xs text-amber-900 dark:bg-amber-950/40 dark:text-amber-200"
          >
            {{ text.vault_limit }}
          </p>
          <button type="button" class="vault-primary w-full" :disabled="!canUpload" @click="store">
            <FileUp :size="18" />{{ uploadBusy ? text.sending : text.upload }}
          </button>
          <div v-if="uploadBusy && selected" class="space-y-2">
            <p class="text-xs text-slate-600 dark:text-slate-300">
              {{ text.browserBytes }}: {{ sizeLabel(browserProgress) }} /
              {{ sizeLabel(selected.size) }}
            </p>
            <progress
              class="vault-progress w-full"
              :aria-label="text.browserBytes"
              :value="browserProgress"
              :max="Math.max(1, selected.size)"
            />
            <p class="text-xs text-slate-500 dark:text-slate-400">{{ text.noPause }}</p>
          </div>
        </section>
        <section
          class="min-w-0 space-y-4 rounded-2xl border border-slate-200 bg-white p-4 dark:border-white/10 dark:bg-slate-900/60 md:p-5"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 class="text-lg font-semibold text-slate-900 dark:text-white">
              {{ text.inventory }}
            </h2>
            <button class="vault-secondary" type="button" :disabled="loading" @click="refresh()">
              <RefreshCw :size="17" :class="{ 'animate-spin': loading }" />{{ text.refresh }}
            </button>
          </div>
          <p
            v-if="loading && !inventory"
            role="status"
            class="text-sm text-slate-500 dark:text-slate-400"
          >
            {{ text.loading }}
          </p>
          <p
            v-else-if="inventory && !items.length"
            class="rounded-xl border border-dashed border-slate-200 p-6 text-center text-sm leading-6 text-slate-500 dark:border-white/10 dark:text-slate-400"
          >
            {{ text.empty }}
          </p>
          <article
            v-for="a in items"
            :key="a.id"
            class="min-w-0 space-y-3 rounded-xl border border-slate-200 p-3 dark:border-white/10 md:p-4"
          >
            <div class="flex min-w-0 flex-wrap items-start justify-between gap-2">
              <div class="min-w-0 flex-1">
                <p class="break-all font-semibold text-slate-900 dark:text-white">{{ a.name }}</p>
                <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">
                  {{ sizeLabel(a.size) }} ·
                  {{ new Date(a.created_unix * 1000).toLocaleString(locale) }}
                </p>
              </div>
              <span
                class="max-w-full rounded-full px-3 py-1.5 text-xs font-semibold"
                :class="stateClass(a.state)"
                >{{ text[a.state] }}</span
              >
            </div>
            <div
              v-if="isPending(a.state)"
              class="space-y-2 text-xs text-slate-600 dark:text-slate-300"
            >
              <div>
                <div class="flex flex-wrap justify-between gap-2">
                  <span>{{ text.receivingBytes }}</span
                  ><span>{{ sizeLabel(a.received) }} / {{ sizeLabel(a.size) }}</span>
                </div>
                <progress
                  class="vault-progress w-full"
                  :value="a.received"
                  :max="Math.max(1, a.size)"
                  :aria-label="text.receivingBytes"
                />
              </div>
              <div>
                <div class="flex flex-wrap justify-between gap-2">
                  <span>{{ text.telegramBytes }}</span
                  ><span>{{ sizeLabel(a.stored) }} / {{ sizeLabel(a.size) }}</span>
                </div>
                <progress
                  class="vault-progress w-full"
                  :value="a.stored"
                  :max="Math.max(1, a.size)"
                  :aria-label="text.telegramBytes"
                />
              </div>
              <button
                class="vault-secondary w-full sm:w-auto"
                type="button"
                :disabled="!!actionBusy"
                @click="cancel(a)"
              >
                {{ text.cancel }}
              </button>
            </div>
            <template v-if="isDownloadable(a.state)">
              <div class="text-xs text-slate-500 dark:text-slate-400">
                <p>{{ text.hash }}</p>
                <p class="break-all font-mono text-slate-700 dark:text-slate-300">{{ a.sha256 }}</p>
              </div>
              <div class="grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_auto]">
                <select
                  :value="format(a)"
                  :aria-label="text.download"
                  class="vault-select"
                  @change="setFormat(a, $event)"
                >
                  <option value="packet">{{ text.packet }}</option>
                  <option value="raw">{{ text.raw }}</option>
                  <option value="dataurl">{{ text.dataurl }}</option>
                </select>
                <a
                  class="vault-primary"
                  :href="downloadPath(a.id, format(a))"
                  download
                  @click="downloaded"
                  ><ArrowDownToLine :size="17" />{{ text.download }}</a
                >
              </div>
            </template>
            <div
              v-if="needsReconciliation(a.state)"
              class="space-y-2 rounded-xl bg-amber-50 p-3 text-xs leading-5 text-amber-900 dark:bg-amber-950/40 dark:text-amber-200"
            >
              <p>{{ a.state === 'uncertain' ? text.reconcile : text.pendingDelete }}</p>
              <p class="break-all font-mono select-all">{{ a.id }}</p>
              <div class="flex flex-wrap gap-2">
                <button
                  type="button"
                  class="vault-primary w-full sm:w-auto"
                  :disabled="!!actionBusy"
                  @click="reconcile(a)"
                >
                  {{ text.reconcileAction }}</button
                ><button
                  type="button"
                  class="vault-secondary w-full sm:w-auto"
                  @click="copyReference(a)"
                >
                  {{ text.reference }}
                </button>
              </div>
            </div>
            <div v-if="a.deletion_blocked" class="space-y-2 rounded-xl bg-amber-50 p-3 text-xs leading-5 text-amber-900 dark:bg-amber-950/40 dark:text-amber-200">
              <p>{{ text.recoveredNotice }}</p>
              <p class="break-all font-mono select-all">{{ a.id }}</p>
              <button type="button" class="vault-secondary" @click="copyReference(a)">{{ text.reference }}</button>
            </div>
            <div v-if="isDeletable(a.state, a.deletion_blocked)">
              <div
                v-if="confirmID === a.id"
                class="space-y-2 rounded-lg border border-red-200 bg-red-50 p-3 text-xs leading-5 text-red-900 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200"
              >
                <p class="font-semibold">{{ text.confirmTitle }}</p>
                <p class="break-all font-medium">{{ a.name }}</p>
                <p>{{ text.confirmText }}</p>
                <div class="flex flex-wrap gap-2">
                  <button
                    class="vault-danger"
                    type="button"
                    :disabled="!!actionBusy"
                    @click="remove(a)"
                  >
                    {{ text.confirm }}</button
                  ><button
                    class="vault-secondary"
                    type="button"
                    :disabled="!!actionBusy"
                    @click="confirmID = null"
                  >
                    {{ text.keep }}
                  </button>
                </div>
              </div>
              <button
                v-else
                class="vault-secondary w-full sm:w-auto"
                type="button"
                :disabled="!!actionBusy"
                @click="confirmID = a.id"
              >
                <Trash2 :size="16" />{{
                  needsReconciliation(a.state) ? text.retryDelete : text.remove
                }}
              </button>
            </div>
          </article>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.vault-primary,
.vault-secondary,
.vault-danger,
.vault-select {
  min-height: 44px;
  min-width: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  border-radius: 0.75rem;
  padding: 0.625rem 0.875rem;
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.35;
  text-align: center;
}
.vault-primary {
  background: var(--color-primary-600, #2563eb);
  color: #fff;
}
.vault-primary:hover {
  background: var(--color-primary-700, #1d4ed8);
}
.vault-secondary,
.vault-select {
  border: 1px solid #cbd5e1;
  color: #475569;
  background: transparent;
}
.vault-secondary:hover {
  background: #f1f5f9;
}
.vault-select {
  width: 100%;
  text-align: left;
  background: #fff;
}
.vault-danger {
  background: #b91c1c;
  color: white;
}
.vault-primary:disabled,
.vault-secondary:disabled,
.vault-danger:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.vault-primary:focus-visible,
.vault-secondary:focus-visible,
.vault-danger:focus-visible,
.vault-select:focus-visible,
.vault-secondary:focus-within {
  outline: 2px solid var(--color-primary-500, #3b82f6);
  outline-offset: 2px;
}
.vault-progress {
  height: 0.5rem;
  accent-color: var(--color-primary-600, #2563eb);
}
:global(.dark) .vault-secondary,
:global(.dark) .vault-select {
  color: #e2e8f0;
  border-color: #475569;
  background: #0f172a;
}
:global(.dark) .vault-secondary:hover {
  background: #334155;
}
</style>
