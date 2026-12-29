<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ShieldAlert, ShieldCheck, KeyRound, Download, History } from '@lucide/vue'
import DatabaseDiagnostics from './DatabaseDiagnostics.vue'
import { API_BASE } from '@/shared/config'

type Status = { configured: boolean; verified: boolean; automatic: boolean; daily_ready: boolean; available: boolean; busy: boolean; action: string; job_id: string; outcome: string }
type Summary = { ID: string; SnapshotTime: number; DatabaseBytes: number; MetadataFiles: number; ReferencedFileBytes: number; PartCount: number }
type Entry = { id: string; created_at: number; phase: string; summary?: Summary; restore_verified_at?: number }
const { t, locale } = useI18n()
const vi = computed(() => locale.value.startsWith('vi'))
const tr = (v: string, e: string) => vi.value ? v : e
const info = ref<Status | null>(null)
const rows = ref<Entry[]>([])
const loading = ref(true)
const pending = ref(false)
const key = ref('')
const saved = ref(false)
const notice = ref('')
const error = ref('')
const more = ref(false)
let timer: ReturnType<typeof setInterval> | undefined
let mounted = true

function csrf(): string {
  const m = document.cookie.match(/(?:^|; )csrf_token=([^;]*)/)
  if (!m) throw new Error('csrf')
  return decodeURIComponent(m[1]!)
}
async function request<T>(path: string, method = 'GET', body?: object): Promise<T> {
  const headers = new Headers({ Accept: 'application/json' })
  if (method !== 'GET') headers.set('X-CSRF-Token', csrf())
  if (body) headers.set('Content-Type', 'application/json')
  const res = await fetch(`${API_BASE}/api/settings/backup-v2${path}`, {
    method, headers, credentials: 'same-origin', cache: 'no-store',
    redirect: 'error', ...(body ? { body: JSON.stringify(body) } : {}),
  })
  if (!res.ok) { // Never propagate server/raw response text or a recovery key.
    const code = await res.json().then((v: { error?: string }) => v.error).catch(() => undefined)
    throw new Error(code && /^[a-z_]{1,50}$/.test(code) ? code : 'operation_failed')
  }
  return await res.json() as T
}
function label(code: string): string {
  const labels: Record<string, string> = {
    busy: tr('Hệ thống đang bận hoặc chức năng chưa được bật.', 'The system is busy or this feature is not enabled.'),
    key_invalid: tr('Khóa không hợp lệ hoặc không khớp.', 'Invalid or mismatched recovery key.'),
    configured: tr('Đã lưu cấu hình. Hãy nhập lại khóa để xác nhận.', 'Configuration saved. Re-enter your recovery key to confirm.'),
    key_unverified: tr('Hãy xác nhận lại khóa đã lưu.', 'Confirm your saved recovery key first.'),
    scope_unavailable: tr('Kho lưu trữ hiện chưa sẵn sàng hoặc đã thay đổi.', 'Storage is unavailable or its identity changed.'),
    staging_unavailable: tr('Không đủ vùng lưu tạm an toàn.', 'Secure staging is unavailable.'),
    integrity_failed: tr('Kiểm tra toàn vẹn không đạt.', 'Integrity validation failed.'),
    needs_reconciliation: tr('Cần đối soát, chưa được xác nhận thành công.', 'Needs reconciliation; success is not confirmed.'),
    incomplete_no_manifest: tr('Bản sao chưa hoàn chỉnh, không có bản ghi chốt.', 'Incomplete backup: no committed manifest.'),
    verified: tr('Đã xác minh.', 'Verified.'),
    accepted: tr('Đã tiếp nhận tác vụ. Xem kết quả trong lịch sử.', 'Task accepted. See the catalog for its result.'),
    running: tr('Đang xử lý…', 'Processing…'),
    reserved: tr('Chờ thực hiện', 'Reserved'),
    uploading: tr('Đang sao lưu', 'Backing up'),
    committed: tr('Đã xác minh khi tạo', 'Verified at creation'),
    failed: tr('Thất bại', 'Failed'),
    incomplete: tr('Chưa hoàn chỉnh', 'Incomplete'),
    verifying: tr('Đang xác minh', 'Verifying'),
    operation_failed: tr('Không thực hiện được. Kiểm tra trạng thái và thử lại nếu an toàn.', 'Operation unsuccessful. Check status before retrying.'),
    forbidden: tr('Không có quyền truy cập.', 'Access denied.'),
    secure_origin_required: tr('Yêu cầu kết nối HTTPS hoặc localhost an toàn.', 'A secure HTTPS or localhost connection is required.'),
    csrf: tr('Phiên bảo mật đã hết hạn. Hãy tải lại trang.', 'Security session expired. Reload the page.'),
  }
  return labels[code] ?? labels.operation_failed!
}
function readable(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let v = n, i = 0
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return `${v.toLocaleString(vi.value ? 'vi-VN' : 'en-US', { maximumFractionDigits: i ? 1 : 0 })} ${units[i]}`
}
const timeText = (seconds: number) => new Date(seconds * 1000).toLocaleString(vi.value ? 'vi-VN' : 'en-US')
async function loadCatalog(append = false): Promise<void> {
  const last = append ? rows.value[rows.value.length - 1] : undefined
  const q = last ? `?limit=50&before=${last.created_at}&before_id=${encodeURIComponent(last.id)}` : '?limit=50'
  const result = await request<{ items: Entry[] }>(`/catalog${q}`)
  if (!mounted) return
  rows.value = append ? [...rows.value, ...result.items] : result.items
  more.value = result.items.length === 50
}
async function refresh(): Promise<void> {
  if (!mounted || pending.value) return
  try {
    const status = await request<Status>('/status')
    if (!mounted) return
    const changed = info.value?.busy !== status.busy || info.value?.outcome !== status.outcome || info.value?.job_id !== status.job_id
    info.value = status
    if (changed || rows.value.length === 0) await loadCatalog()
  } catch { if (mounted) info.value = null }
  finally { if (mounted) loading.value = false }
}
onMounted(() => { void refresh(); timer = setInterval(() => { void refresh() }, 5000) })
onBeforeUnmount(() => { mounted = false; key.value = ''; saved.value = false; if (timer) clearInterval(timer) })
function generateKey() {
  if (!window.isSecureContext || !window.crypto?.getRandomValues) { error.value = label('secure_origin_required'); return }
  key.value = Array.from(window.crypto.getRandomValues(new Uint8Array(32))).map(b => b.toString(16).padStart(2, '0')).join('')
  saved.value = false
}
function downloadText(text: string, filename: string, type: string) {
  const url = URL.createObjectURL(new Blob([text], { type }))
  const a = document.createElement('a'); a.href = url; a.download = filename; a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
function saveKey() {
  if (!/^[0-9a-f]{64}$/.test(key.value)) return
  downloadText(key.value + '\n', 'drivecloud-private-recovery-key.txt', 'text/plain')
}
async function act(path: string, body?: object, success = 'accepted') {
  if (pending.value) return
  pending.value = true; error.value = ''; notice.value = ''
  try { await request(path, 'POST', body); notice.value = label(success) }
  catch (e) { error.value = label(e instanceof Error ? e.message : 'operation_failed') }
  finally { pending.value = false; key.value = ''; saved.value = false; await refresh() }
}
async function exportLocator(id: string) {
  if (pending.value) return
  pending.value = true; error.value = ''; notice.value = ''
  try {
    const locator = await request<object>(`/${encodeURIComponent(id)}/locator`, 'POST')
    downloadText(JSON.stringify(locator, null, 2), 'drivecloud-backup-locator.json', 'application/json')
  } catch (e) { error.value = label(e instanceof Error ? e.message : 'operation_failed') }
  finally { pending.value = false }
}
const canRun = computed(() => !!info.value?.available && !!info.value?.verified && !info.value?.busy && !pending.value)
</script>

<template>
  <section class="space-y-4">
    <p class="text-sm text-slate-500 dark:text-slate-400">{{ tr('Bản sao gồm cơ sở dữ liệu, cấu hình và khóa ứng dụng được mã hóa. Nội dung tệp vẫn ở Telegram, không được sao chép lần hai. Kiểm chứng khôi phục chỉ dùng thư mục riêng, không ghi đè dữ liệu đang chạy.', 'This backs up the database, settings and encrypted application key. Files stored in Telegram are not copied again. Restore verification uses an isolated directory and never overwrites live data.') }}</p>
<DatabaseDiagnostics />
    <h3 class="mb-4 text-lg font-semibold">{{ t('backup_and_security') }}</h3>
    <p class="text-sm text-slate-500 dark:text-slate-400">{{ tr('Thiết lập sao lưu tự động của phiên bản cũ không tự kích hoạt lại. Sau khi chức năng mã hóa được kiểm chứng và khóa khôi phục được xác nhận, quản trị viên cần bật lịch sao lưu mới.', 'Previous automatic backup preferences do not reactivate automatically. Once encrypted backup is validated and the recovery key confirmed, an administrator must explicitly enable the new schedule.') }}</p>
    <div v-if="loading" class="h-20 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800" />
    <div v-else-if="!info" class="flex items-start gap-3 rounded-xl border border-amber-200 bg-amber-50 p-4 dark:border-amber-900/50 dark:bg-amber-950/30" role="status">
      <ShieldAlert :size="22" class="shrink-0 text-amber-700 dark:text-amber-300" aria-hidden="true" />
      <div class="min-w-0 space-y-2">
        <p class="font-semibold">{{ tr('Tạm ngừng sao lưu và khôi phục cũ', 'Legacy backup and restore paused') }}</p>
        <p class="text-sm">{{ tr('Bản sao lưu cũ chưa bảo đảm an toàn dữ liệu và khóa mã hóa. Chức năng tự động, sao lưu thủ công và khôi phục trực tiếp đã được tắt. Các bản sao cũ không bị xóa.', 'The legacy backup did not safely protect database contents and encryption keys. Automatic backup, manual backup and direct restore are disabled. Existing backups are not deleted.') }}</p>
      </div>
    </div>
    <template v-else>
      <div class="rounded-xl border border-slate-200 p-4 dark:border-slate-700">
        <div class="flex items-start gap-3">
          <ShieldCheck :size="22" class="shrink-0 text-primary-600" aria-hidden="true"/>
          <div class="min-w-0 flex-1">
            <p class="font-semibold">{{ tr('Sao lưu database mã hóa, chia phần', 'Encrypted multipart database backup') }}</p>
            <p class="mt-1 text-sm text-slate-500">{{ tr('Sao lưu metadata, tài khoản và cấu hình. Không phải bản sao toàn bộ file trên Telegram; khôi phục chỉ kiểm chứng trong vùng riêng, không ghi đè hệ thống.', 'Backs up metadata, accounts and configuration, not all Telegram file contents. Restore validates an isolated copy only; it does not overwrite the system.') }}</p>
            <p v-if="!info.available" class="mt-2 text-sm font-medium text-amber-700 dark:text-amber-300">{{ tr('Chưa bật truyền dữ liệu: đang chờ kiểm chứng kết nối và điều kiện an toàn.', 'Transfer unavailable pending storage and safety verification.') }}</p>
          </div>
        </div>
      </div>
      <div v-if="!info.verified" class="rounded-xl border border-slate-200 p-4 dark:border-slate-700 space-y-3">
        <p class="flex items-center gap-2 font-semibold"><KeyRound :size="18" />{{ info.configured ? tr('Xác nhận khóa đã lưu', 'Confirm saved recovery key') : tr('Thiết lập khóa khôi phục độc lập', 'Set up independent recovery key') }}</p>
        <p class="text-sm text-slate-500">{{ tr('Lưu khóa riêng ở nơi an toàn, không gửi vào nhóm Telegram hoặc chat. Không còn khóa sẽ không thể khôi phục. Sau khi lưu, nhập lại khóa từ bản lưu của bạn.', 'Keep the key somewhere private, never in Telegram or chat. Losing all key copies makes restoration impossible. After setup, re-enter the key from your saved copy.') }}</p>
        <label class="block text-sm font-medium" for="backup-recovery-key">{{ tr('Khóa 64 ký tự hex', '64-character hex recovery key') }}</label>
        <input id="backup-recovery-key" v-model="key" type="password" maxlength="64" autocomplete="off" spellcheck="false" class="min-h-11 w-full rounded-lg border border-slate-300 bg-transparent px-3 dark:border-slate-600" />
        <div v-if="!info.configured" class="flex flex-wrap gap-2">
          <button type="button" class="min-h-11 rounded-lg border border-slate-300 px-3 text-sm dark:border-slate-600" :disabled="pending" @click="generateKey">{{ tr('Tạo khóa ngẫu nhiên', 'Generate random key') }}</button>
          <button type="button" class="min-h-11 rounded-lg border border-slate-300 px-3 text-sm disabled:opacity-50 dark:border-slate-600" :disabled="!/^[0-9a-f]{64}$/.test(key)" @click="saveKey">{{ tr('Lưu khóa riêng', 'Save private key') }}</button>
        </div>
        <label v-if="!info.configured" class="flex min-h-11 items-center gap-2 text-sm">
          <input v-model="saved" type="checkbox"/>{{ tr('Tôi đã lưu một bản khóa độc lập, riêng tư.', 'I have saved an independent private copy of this key.') }}
        </label>
        <button v-if="!info.configured" type="button" class="min-h-11 rounded-lg bg-primary-600 px-4 text-sm font-semibold text-white disabled:opacity-50" :disabled="pending || !saved || !/^[0-9a-f]{64}$/.test(key)" @click="act('/key/configure', {key, saved}, 'configured')">{{ tr('Lưu cấu hình khóa', 'Configure recovery key') }}</button>
        <button v-else type="button" class="min-h-11 rounded-lg bg-primary-600 px-4 text-sm font-semibold text-white disabled:opacity-50" :disabled="pending || !/^[0-9a-f]{64}$/.test(key)" @click="act('/key/confirm', {key}, 'verified')">{{ tr('Xác nhận khóa', 'Confirm recovery key') }}</button>
      </div>
      <div v-else class="rounded-xl border border-slate-200 p-4 dark:border-slate-700">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="min-w-0">
            <p class="font-semibold">{{ tr('Sao lưu hàng ngày', 'Daily backup') }}</p>
            <p class="text-sm text-slate-500">{{ tr('Để bật lịch, hãy sao lưu thủ công rồi kiểm chứng khôi phục cho đúng bản triển khai và nhóm nhận. Các bản cũ được giữ nguyên.', 'Enable after one manual backup and a verified test restore for this deployment and destination. Previous backups are retained.') }}</p>
          </div>
          <div class="flex flex-wrap gap-2">
            <button type="button" class="min-h-11 rounded-lg border border-slate-300 px-4 text-sm disabled:opacity-50 dark:border-slate-600" :disabled="pending || (!info.automatic && (!canRun || !info.daily_ready))" @click="act('/automatic', {enabled: !info.automatic})">{{ info.automatic ? tr('Tắt tự động', 'Disable automatic') : tr('Bật tự động', 'Enable automatic') }}</button>
            <button type="button" class="min-h-11 rounded-lg bg-primary-600 px-4 text-sm font-semibold text-white disabled:opacity-50" :disabled="!canRun" @click="act('/start')">{{ tr('Sao lưu ngay', 'Back up now') }}</button>
          </div>
        </div>
        <p v-if="info.action" class="mt-3 text-sm" role="status">{{ info.action === 'preview' ? tr('Kiểm chứng khôi phục', 'Restore validation') : info.action === 'reconcile' ? tr('Đối soát', 'Reconciliation') : tr('Sao lưu', 'Backup') }}: {{ label(info.outcome) }}</p>
      </div>
      <p v-if="notice" class="text-sm text-emerald-700 dark:text-emerald-300" role="status">{{ notice }}</p>
      <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
      <div class="rounded-xl border border-slate-200 p-4 dark:border-slate-700 space-y-3">
        <p class="flex items-center gap-2 font-semibold"><History :size="18"/>{{ tr('Lịch sử sao lưu', 'Backup history') }}</p>
        <p v-if="!rows.length" class="text-sm text-slate-500">{{ tr('Chưa có phiên bản được ghi nhận.', 'No recorded versions yet.') }}</p>
        <div v-for="item in rows" :key="item.id" class="rounded-lg border border-slate-200 p-3 dark:border-slate-700">
          <div class="flex flex-wrap justify-between items-start gap-3">
            <div class="min-w-0">
              <p class="font-medium">{{ timeText(item.summary?.SnapshotTime ?? item.created_at) }}</p>
              <p class="text-sm text-slate-500">{{ label(item.phase) }}</p>
 <p v-if="item.restore_verified_at" class="mt-1 text-xs text-emerald-700 dark:text-emerald-300">{{ tr('Kiểm chứng khôi phục gần nhất', 'Last verified restore') }}: {{ timeText(item.restore_verified_at) }}</p>
              <div v-if="item.summary" class="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-sm text-slate-600 dark:text-slate-300">
                <span>{{ tr('Database', 'Database') }}: {{ readable(item.summary.DatabaseBytes) }}</span>
                <span>{{ tr('Tệp tham chiếu', 'Referenced files') }}: {{ item.summary.MetadataFiles.toLocaleString() }}</span>
                <span>{{ tr('Dung lượng tham chiếu', 'Referenced size') }}: {{ readable(item.summary.ReferencedFileBytes) }}</span>
                <span>{{ tr('Số phần', 'Parts') }}: {{ item.summary.PartCount }}</span>
              </div>
            </div>
            <div class="flex flex-wrap gap-2">
              <template v-if="item.phase === 'committed'">
                <button type="button" class="min-h-11 rounded-lg border border-slate-300 px-3 text-sm disabled:opacity-50 dark:border-slate-600" :disabled="!canRun" @click="act('/' + item.id + '/preview')">{{ tr('Kiểm chứng khôi phục', 'Validate restore') }}</button>
                <button type="button" class="min-h-11 flex items-center gap-1 rounded-lg border border-slate-300 px-3 text-sm disabled:opacity-50 dark:border-slate-600" :disabled="pending" @click="exportLocator(item.id)"><Download :size="16"/>{{ tr('Lưu định vị', 'Save locator') }}</button>
              </template>
              <button v-else-if="item.phase === 'needs_reconciliation'" type="button" class="min-h-11 rounded-lg border border-amber-300 px-3 text-sm disabled:opacity-50 dark:border-amber-900" :disabled="!canRun" @click="act('/' + item.id + '/reconcile')">{{ tr('Đối soát', 'Reconcile') }}</button>
            </div>
          </div>
        </div>
        <button v-if="more" type="button" class="min-h-11 rounded-lg border border-slate-300 px-3 text-sm dark:border-slate-600" @click="loadCatalog(true).catch(() => { error = label('operation_failed') })">{{ tr('Xem thêm', 'Load more') }}</button>
      </div>
    </template>
  </section>
</template>
