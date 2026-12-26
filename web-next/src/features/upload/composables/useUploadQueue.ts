/**
 * useUploadQueue — composable quản lý upload queue.
 *
 * Module-level state (singleton shared across components).
 * Chịu trách nhiệm: chunk loop, conflict check, cancel, retry,
 * WS merge, rehydrate từ GET /api/tasks.
 */
import { reactive, computed, readonly } from 'vue'
import { v4 as uuidv4 } from 'uuid'
import { uploadChunk, checkExists, cancelUpload, fetchTasks, fetchReceivedChunks } from '../api/uploadApi'
import { createFolder, fetchFiles } from '@/features/files/api/filesApi'
import { dirsToCreate, type RelativeFile } from '../utils/relativePath'
import { UPLOAD_CHUNK_SIZE, UPLOAD_MAX_RETRIES } from '@/shared/config'
import type { TaskStatus, TaskUpdate } from '@/shared/types'
import type { GoogleImportProgress } from '@/shared/types/task'
import { decodeGoogleImportProgress, googleImportPercent, googleImportTitle } from '@/features/remote/utils/googleImportProgress'
import { queryClient } from '@/shared/lib/queryClient'

// ──────────────────────────────────────────────
// Types
// ──────────────────────────────────────────────

export type UploadPhase =
  | 'queued'
  | 'checking'
  | 'uploading' // Phase A: chunk → server
  | 'processing' // Phase B: server → Telegram (WS-driven)
  | 'done'
  | 'error'
  | 'cancelled'
  | 'unknown' // no authoritative terminal status; do not assume success

export interface UploadTask {
  taskId: string
  file: File
  filename: string
  path: string
  overwrite: boolean
  phase: UploadPhase
  /** Phase A: 0-100 (client chunk progress) */
  phaseAProgress: number
  /** Phase B: 0-100 (WS-driven Telegram progress) */
  phaseBProgress: number
  speed: number // bytes/s
  eta: number // seconds
  /** Chunk đang gửi (0-based) */
  currentChunk: number
  totalChunks: number
  totalSize: number
  errorMessage: string
  /** File ID khi upload xong (từ WS) */
  fileId: number | null
  /** Timestamp hoàn thành */
  doneAt: number | null
  /**
   * Đường dẫn tương đối bên trong `path` khi kéo cả thư mục.
   * "" = nằm ngay trong `path`. Ví dụ "Photos/2024".
   */
  relDir: string
  started: boolean // a remote task may exist; distinct from an unsent local file
  revision: number // invalidates a snapshot taken before a local/WS update
  missingSnapshots: number
  cancelPending: boolean
  syncIssue: '' | 'cancel_failed' | 'owner_changed'
  expectedOwner?: string
  retrying: boolean
  terminalConfirmed: boolean
  googleImport?: GoogleImportProgress
  remoteCancelRequested?: boolean
}

// ──────────────────────────────────────────────
// Module-level singleton state
// ──────────────────────────────────────────────

const tasks = reactive<Map<string, UploadTask>>(new Map())
const activeRequests = new Map<string, AbortController>()
let queueRun: Promise<void> | null = null
let reconcileRun: Promise<void> | null = null
const cancelOperations = new Map<string, Promise<void>>()

// ──────────────────────────────────────────────
// Computed summaries
// ──────────────────────────────────────────────

const taskList = computed(() => Array.from(tasks.values()))

const uploadingCount = computed(
  () =>
    taskList.value.filter(
      (t) =>
        t.phase === 'uploading' ||
        t.phase === 'processing' ||
        t.phase === 'queued' ||
        t.phase === 'checking',
    ).length,
)

const doneCount = computed(() => taskList.value.filter((t) => t.phase === 'done').length)

const errorCount = computed(() => taskList.value.filter((t) => t.phase === 'error').length)

const hasActiveUploads = computed(() => uploadingCount.value > 0)

// ──────────────────────────────────────────────
// Helpers
// ──────────────────────────────────────────────

function computeTotalChunks(size: number): number {
  return Math.max(1, Math.ceil(size / UPLOAD_CHUNK_SIZE))
}

// ──────────────────────────────────────────────
// Public API
// ──────────────────────────────────────────────

/**
 * Thêm files vào queue và bắt đầu upload.
 *
 * `entries` giữ được cấu trúc thư mục khi người dùng kéo cả cây thư mục: mỗi tệp
 * có `relDir` riêng, và mọi thư mục cha được tạo TRƯỚC khi upload.
 * Nếu chỉ truyền danh sách File phẳng, mọi tệp vào thẳng `path`.
 */
async function enqueueFiles(
  files: File[] | RelativeFile[],
  path: string,
  opts: { createDirs?: boolean; awaitProcessing?: boolean; expectedOwner?: string } = {},
): Promise<string[]> {
  if (opts.expectedOwner !== undefined && (!opts.expectedOwner || encodeURIComponent(opts.expectedOwner).length > 1024)) throw new Error('Invalid upload owner binding')
  // Nhận cả 2 dạng để chỗ gọi cũ (truyền File[]) không phải sửa.
  const entries: RelativeFile[] = (files as unknown[]).map((f) => {
    if (f && typeof f === 'object' && 'file' in (f as object) && 'relDir' in (f as object)) {
      return f as RelativeFile
    }
    return { file: f as File, relDir: '' }
  }).filter((e) => !!e.file)

  if (entries.length === 0) return []

  // Tạo cây thư mục trước (cha trước con) — nếu không, upload vào thư mục con
  // sẽ báo folder not found.
  //
  // Phải KIỂM TRA TỒN TẠI trước khi tạo: POST /api/folders luôn đổi tên khi trùng
  // (GetUniqueFilename), nên kéo lại cùng một cây sẽ sinh ra "thumbs (1)",
  // "thumbs (2)"... mỗi lần. Đọc danh sách thư mục hiện có rồi chỉ tạo cái còn thiếu.
  if (opts.createDirs) {
    const existing = new Set<string>()
    try {
      const resp = await fetchFiles(path)
      for (const f of resp.files) {
        if (f.is_folder) existing.add(f.filename)
      }
    } catch {
      // Không đọc được danh sách thì cứ tạo — thà có thư mục trùng còn hơn mất cây.
    }
    const dirs = dirsToCreate(entries)
    for (const rel of dirs) {
      const parent = rel.includes('/') ? rel.slice(0, rel.lastIndexOf('/')) : ''
      const ownName = rel.includes('/') ? rel.slice(rel.lastIndexOf('/') + 1) : rel
      // Chỉ cấp đầu tiên tra được danh sách đã nạp; cấp sâu hơn tra riêng.
      if (!parent) {
        if (existing.has(ownName)) continue
      } else {
        try {
          const parentResp = await fetchFiles(`${path}/${parent}`.replace(/\/+/g, '/'))
          if (parentResp.files.some((f) => f.is_folder && f.filename === ownName)) continue
        } catch {
          // bỏ qua, sẽ thử tạo
        }
      }
      try {
        await createFolder(ownName, parent ? `${path}/${parent}`.replace(/\/+/g, '/') : path)
      } catch {
        // Thư mục đã tồn tại là bình thường khi kéo lại cùng một cây.
      }
    }
  }

  // Duplicate names are scoped to their destination, not the current root.
  const byPath = new Map<string, string[]>()
  for (const { file, relDir } of entries) {
    const target = relDir ? `${path}/${relDir}`.replace(/\/+/g, '/') : path
    const names = byPath.get(target) ?? []
    names.push(file.name)
    byPath.set(target, names)
  }
  const existingByPath = new Map<string, Set<string>>()
  for (const [target, names] of byPath) {
    let timeout: ReturnType<typeof setTimeout> | undefined
    try {
      const checking = checkExists(target, names)
      // Generated-result admission must not leave a closed/locked modal waiting
      // indefinitely for a duplicate check. This endpoint is read-only; a late
      // response is deliberately ignored. Preserve the default uploader path.
      const resp = opts.awaitProcessing === false
        ? await Promise.race([
            checking,
            new Promise<never>((_, reject) => {
              timeout = setTimeout(() => reject(new Error('Duplicate check timed out')), 5000)
            }),
          ])
        : await checking
      existingByPath.set(target, new Set(resp.existing ?? []))
    } catch {
      // Backend's unique filename policy remains the fallback on a failed check.
    } finally {
      if (timeout !== undefined) clearTimeout(timeout)
    }
  }

  // Bước 2: Tạo tasks
  const newTasks: UploadTask[] = entries.map((entry) => {
    const file = entry.file
    const relDir = entry.relDir
    const totalChunks = computeTotalChunks(file.size)
    // Tệp trong thư mục con phải upload vào đúng thư mục đó, không phải gốc.
    const targetPath = relDir ? `${path}/${relDir}`.replace(/\/+/g, '/') : path
    return {
      taskId: uuidv4(),
      file,
      filename: file.name,
      path: targetPath,
      overwrite: false,
      phase: existingByPath.get(targetPath)?.has(file.name) ? 'checking' : 'queued',
      phaseAProgress: 0,
      phaseBProgress: 0,
      speed: 0,
      eta: 0,
      currentChunk: 0,
      totalChunks,
      totalSize: file.size,
      errorMessage: '',
      fileId: null,
      doneAt: null,
      relDir,
      started: false,
      revision: 0,
      missingSnapshots: 0,
      cancelPending: false,
      syncIssue: '',
      expectedOwner: opts.expectedOwner,
      retrying: false,
      terminalConfirmed: false,
    }
  })

  // Thêm vào queue
  for (const t of newTasks) {
    tasks.set(t.taskId, t)
  }

  // Bước 3: Xử lý conflict — nếu có file trùng, emit event để UI hiện ConflictDialog
  // Ở đây chúng ta set phase='checking' và để UI tự resolve
  const admittedIds = newTasks.map(task => task.taskId)
  const conflicting = newTasks.filter((t) => t.phase === 'checking')
  if (conflicting.length > 0) {
    // Đợi UI resolve conflict qua resolveConflicts()
    // Không bắt đầu upload cho đến khi conflict được resolve
    return admittedIds
  }

  // Bước 4: Bắt đầu upload tuần tự
  const processing = processQueue()
  if (opts.awaitProcessing !== false) await processing
  return admittedIds
}

/** Resolve conflict: áp dụng overwrite/skip cho các file đang checking */
async function resolveConflicts(
  resolutions: Array<{ taskId: string; action: 'overwrite' | 'skip' }>,
): Promise<void> {
  for (const r of resolutions) {
    const task = tasks.get(r.taskId)
    if (!task) continue

    if (r.action === 'skip') {
      tasks.delete(r.taskId)
    } else {
      task.overwrite = true
      task.phase = 'queued'
      task.revision++
    }
  }
  await processQueue()
}

/** Xử lý queue: upload tuần tự các task queued */
function processQueue(): Promise<void> {
  // Separate enqueue/retry actions must share the same worker so they do not
  // start parallel client uploads (50 MiB per chunk) by accident.
  if (queueRun) return queueRun
  queueRun = (async () => {
    for (;;) {
      const nextTask = taskList.value.find((t) => t.phase === 'queued')
      if (!nextTask) return
      try {
        await uploadSingleFile(nextTask)
      } catch {
        // Admission is already recorded. Unexpected local failures remain
        // visible as task errors rather than falsely falling out of the queue.
        if (!terminal(nextTask.phase)) {
          nextTask.phase = 'error'
          nextTask.errorMessage = 'Upload could not continue'
          nextTask.revision++
        }
      }
    }
  })().finally(() => {
    queueRun = null
  })
  return queueRun
}

/** Upload 1 file: chunk loop tuần tự */
async function uploadSingleFile(task: UploadTask): Promise<void> {
  const pending = cancelOperations.get(task.taskId)
  if (pending) await pending
  if (task.phase !== 'queued' || !tasks.has(task.taskId)) return
  task.started = true
  task.revision++
  task.phase = 'uploading'
  task.phaseAProgress = 0
  task.errorMessage = ''

  const startTime = Date.now()
  const signalController = new AbortController()
  activeRequests.set(task.taskId, signalController)
  const stopped = () => !tasks.has(task.taskId) || signalController.signal.aborted ||
    task.phase !== 'uploading'

  // On an in-session retry, the server knows which chunks were durably stored.
  // Compare bounded indexes; an unavailable check falls back to normal upload.
  let received = new Set<number>()
  try {
    try {
      const result = await fetchReceivedChunks(task.taskId)
      received = new Set(result.chunks.filter((i) =>
        Number.isSafeInteger(i) && i >= 0 && i < task.totalChunks))
    } catch {
      // no receipt list available
    }

  for (let i = 0; i < task.totalChunks; i++) {
    const cancelling = cancelOperations.get(task.taskId)
    if (cancelling) await cancelling
    // Kiểm tra task có bị cancel không
    if (stopped()) return

    const start = i * UPLOAD_CHUNK_SIZE
    const end = Math.min(start + UPLOAD_CHUNK_SIZE, task.totalSize)
    const chunk = task.file.slice(start, end)

    task.currentChunk = i

    // Always submit the last chunk if ALL receipts exist: only the finalization
    // response can confirm that Phase B was started. Otherwise skip stored bytes.
    if (received.has(i) && (i !== task.totalChunks - 1 || received.size < task.totalChunks)) {
      task.phaseAProgress = Math.round(((i + 1) / task.totalChunks) * 100)
      continue
    }

    let success = false
    for (let attempt = 0; attempt < UPLOAD_MAX_RETRIES; attempt++) {
      const cancelling = cancelOperations.get(task.taskId)
      if (cancelling) await cancelling
      if (stopped()) return
      try {
        const resp = await uploadChunk({
          file: chunk,
          filename: task.filename,
          path: task.path,
          taskId: task.taskId,
          chunkIndex: i,
          totalChunks: task.totalChunks,
          chunkSize: UPLOAD_CHUNK_SIZE,
          totalSize: task.totalSize,
          overwrite: task.overwrite,
          signal: signalController.signal,
          expectedOwner: task.expectedOwner,
        })

        if (stopped()) return
        task.revision++

        // Cập nhật Phase A progress
        task.phaseAProgress = Math.round(((i + 1) / task.totalChunks) * 100)

        // Tính speed và ETA
        const elapsed = (Date.now() - startTime) / 1000
        const bytesUploaded = end
        task.speed = elapsed > 0 ? bytesUploaded / elapsed : 0
        task.eta = task.speed > 0 ? Math.round((task.totalSize - bytesUploaded) / task.speed) : 0

        // A final request may have succeeded before its response was lost.
        if (resp.status === 'done') {
          finishTask(task, 'done', resp.file_id)
          return
        }

        // Khi backend trả processing_telegram → chuyển sang Phase B
        if (resp.status === 'processing_telegram') {
          task.phase = 'processing'
          task.phaseAProgress = 100
          task.phaseBProgress = 0
          task.retrying = false
          return
        }

        success = true
        break
      } catch (err: unknown) {
        const apiErr = err as { status?: number; body?: { error?: string } }
        // Không retry khi bị cancel
        if (stopped()) return

        // The approved account no longer matches the session. Do not retry the
        // generated bytes against a different account; ask for fresh selection.
        if (apiErr.status === 403 && apiErr.body?.error === 'upload_owner_changed') {
          task.phase = 'error'
          task.terminalConfirmed = true
          task.retrying = false
          task.syncIssue = 'owner_changed'
          task.revision++
          return
        }
        if (attempt < UPLOAD_MAX_RETRIES - 1) {
          // Chờ 1s trước khi retry
          await new Promise((r) => setTimeout(r, 1000))
          if (stopped()) return
        } else {
          task.phase = 'error'
          task.revision++
          task.retrying = false
          task.errorMessage =
            apiErr.status === 403
              ? 'CSRF error — please refresh'
              : `Chunk ${i + 1} failed after ${UPLOAD_MAX_RETRIES} attempts`
          return
        }
      }
    }

    if (!success) return
  }
  if (!stopped()) {
    task.phase = 'error'
    task.revision++
    task.retrying = false
    task.errorMessage = 'Server did not confirm upload finalization'
  }
  } finally {
    activeRequests.delete(task.taskId)
  }
}

/** Hủy 1 task */
async function cancelTask(taskId: string): Promise<void> {
  const task = tasks.get(taskId)
  if (!task || task.cancelPending || task.remoteCancelRequested || terminal(task.phase) || task.phase === 'unknown') return

  // A queued file that has never been sent is genuinely a local cancellation.
  if (!task.started) {
    finishTask(task, 'cancelled')
    return
  }

  // Do not abort a chunk or mark cancellation before the server acknowledges.
  // The chunk loop waits for this operation before sending more.
  task.cancelPending = true
  task.syncIssue = ''
  task.revision++
  const operation = (async () => {
    try {
      const response = await cancelUpload(taskId)
      if (response.status === 'cancel_requested' && taskId.startsWith('rw_')) { task.remoteCancelRequested=true; return }
      if (response.status !== 'cancelled') throw new Error('Unconfirmed cancellation')
      if (task.phase !== 'done') {
        finishTask(task, 'cancelled')
        activeRequests.get(taskId)?.abort()
      }
    } catch {
      if (!terminal(task.phase) || (task.phase === 'error' && !task.terminalConfirmed)) {
        task.syncIssue = 'cancel_failed'
        task.revision++
      }
    } finally {
      task.cancelPending = false
      task.revision++
      cancelOperations.delete(taskId)
      void rehydrate()
    }
  })()
  cancelOperations.set(taskId, operation)
  await operation
}

/** Retry 1 task bị lỗi */
async function retryTask(taskId: string): Promise<void> {
  const task = tasks.get(taskId)
  if (!task || task.phase !== 'error' || task.cancelPending || task.syncIssue === 'owner_changed') return
  if (task.googleImport || task.taskId.startsWith('rw_')) return // Remote jobs require a new explicit review/confirmation.
  if (task.totalChunks === 0) {
    task.errorMessage = 'Please select the original file again to resume'
    return
  }

  task.phase = 'queued'
  task.revision++
  task.retrying = true
  task.terminalConfirmed = false
  task.syncIssue = ''
  task.missingSnapshots = 0
  task.phaseAProgress = 0
  task.phaseBProgress = 0
  task.errorMessage = ''
  task.currentChunk = 0

  await processQueue()
}

/** Xóa task đã hoàn thành khỏi queue */
function clearDone(): void {
  for (const [id, task] of tasks) {
    if (task.phase === 'done' || task.phase === 'cancelled') {
      tasks.delete(id)
    }
  }
}

type TerminalStatus = 'done' | 'error' | 'cancelled'

function terminal(phase: string): TerminalStatus | undefined {
  return phase === 'done' || phase === 'error' || phase === 'cancelled' ? phase : undefined
}

function serverTerminal(status: Pick<TaskStatus, 'status' | 'phase'>): TerminalStatus | undefined {
  // UpdateTaskWithFileID may leave an old phase; actual terminal status wins.
  return terminal(status.status) ?? terminal(status.phase ?? '')
}

function serverProcessing(status: Pick<TaskStatus, 'status' | 'phase'>): boolean {
  return status.status === 'telegram' || status.status === 'processing' ||
    status.phase === 'telegram_upload' || status.phase === 'processing'
}

function percent(value: number | undefined): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : 0
}

function finishTask(task: UploadTask, state: TerminalStatus, fileId?: number, message?: string) {
  if (task.phase === 'done' && state !== 'done') return
  // Do not schedule a fresh removal or invalidate repeatedly on terminal polls.
  if (task.phase === state) {
    task.remoteCancelRequested = false
    task.terminalConfirmed = true
    if (state === 'done' && fileId && fileId > 0) task.fileId = fileId
    return
  }
  if (task.phase === 'cancelled' && state === 'error') return

  task.phase = state
  task.remoteCancelRequested = false
  task.terminalConfirmed = true
  task.revision++
  task.retrying = false
  task.missingSnapshots = 0
  task.syncIssue = ''
  if (state === 'done') {
    task.phaseAProgress = 100
    task.phaseBProgress = 100
    if (fileId && fileId > 0) task.fileId = fileId
    if (task.taskId.startsWith('rw_')) task.errorMessage = message === 'worker_done_cleanup_pending' ? message : ''
    task.doneAt = Date.now()
    queryClient.invalidateQueries({ queryKey: ['files'] })
  } else if (state === 'error') {
    task.errorMessage = message ?? 'Upload failed'
  }
  if (state !== 'error') {
    // A cancelled row remains long enough for a racing commit's done to win.
    setTimeout(() => {
      const current = tasks.get(task.taskId)
      if (current === task && current.phase === state && !current.cancelPending) tasks.delete(task.taskId)
    }, task.googleImport ? 600000 : 30000)
  }
}

function mergeServerTask(task: UploadTask, status: Partial<TaskStatus> & { status: string }, source: 'ws' | 'snapshot') {
  const incoming = task.totalChunks === 0 ? decodeGoogleImportProgress(status.google_import) : null
  if (incoming) {
    const old = task.googleImport
    if (old && (incoming.revision < old.revision || (old.finished && !incoming.finished))) return
    task.googleImport = incoming
    task.filename = googleImportTitle(incoming)
    task.speed = 0; task.eta = 0; task.totalSize = 0
  }
  const result = serverTerminal(status)
  if (result) {
    // A snapshot may still represent the previous failed attempt while an
    // explicit local retry is resending it. A WS terminal or done still wins.
    if (source === 'snapshot' && result === 'error' && task.retrying && activeRequests.has(task.taskId)) return
    finishTask(task, result, status.file_id, status.message)
    return
  }
  // Local HTTP failure is not a confirmed remote failure. In particular, the
  // final chunk response can be lost while Telegram processing has started.
  if (terminal(task.phase) && !(task.phase === 'error' && !task.terminalConfirmed && serverProcessing(status))) return
  task.started = true
  if(task.taskId.startsWith('rw_') && status.message === 'worker_cancel_requested') task.remoteCancelRequested=true
  task.missingSnapshots = 0
  task.revision++
  if (status.filename && task.totalChunks === 0 && !task.googleImport) task.filename = status.filename
  if (typeof status.total === 'number' && status.total >= 0 && task.totalChunks === 0 && !task.googleImport) task.totalSize = status.total
  if (serverProcessing(status)) {
    task.phase = 'processing'
    task.terminalConfirmed = false
    task.errorMessage = ''
    task.phaseAProgress = 100
    task.phaseBProgress = task.googleImport ? googleImportPercent(task.googleImport) : Math.max(task.phaseBProgress, percent(status.percent))
    task.retrying = false
  } else if (task.phase !== 'processing') {
    task.phase = 'uploading'
    task.phaseAProgress = Math.max(task.phaseAProgress, percent(status.percent))
  }
  if (!task.googleImport) {
    if (typeof status.speed === 'number') task.speed = Math.max(0, status.speed)
    if (typeof status.eta === 'number') task.eta = Math.max(0, status.eta)
  }
}

function rehydrateActive(taskId: string, status: TaskStatus, acceptFreshExternalTerminal = false) {
  const google = decodeGoogleImportProgress(status.google_import)
  if (serverTerminal(status) && !(acceptFreshExternalTerminal && (google || /^rw_[a-f0-9-]{36}$/.test(taskId)))) return
  const processing = !!google || serverProcessing(status)
  tasks.set(taskId, {
    taskId,
    file: new File([], google ? googleImportTitle(google) : status.filename ?? 'unknown'),
    filename: google ? googleImportTitle(google) : status.filename ?? 'unknown',
    googleImport: google || undefined,
    remoteCancelRequested: taskId.startsWith('rw_') && status.message === 'worker_cancel_requested',
    path: '/',
    overwrite: false,
    phase: processing ? 'processing' : 'uploading',
    phaseAProgress: processing ? 100 : percent(status.percent),
    phaseBProgress: google ? googleImportPercent(google) : processing ? percent(status.percent) : 0,
    speed: google ? 0 : status.speed ?? 0,
    eta: google ? 0 : status.eta ?? 0,
    currentChunk: 0,
    totalChunks: 0,
    totalSize: google ? 0 : status.total ?? 0,
    errorMessage: '',
    fileId: null,
    doneAt: null,
    relDir: '',
    started: true,
    revision: 0,
    missingSnapshots: 0,
    cancelPending: false,
    syncIssue: '',
    retrying: false,
    terminalConfirmed: false,
  })
}

// Only an acknowledged server-generated ID can create this external row.
function registerWorkerTask(taskId: string, label: 'Torrent' | 'Media download'): void {
  if (!/^rw_[a-f0-9-]{36}$/.test(taskId) || tasks.has(taskId)) return
  rehydrateActive(taskId, { status: 'downloading', percent: 0, progress: 0, total: 0, uploaded: 0, filename: label })
  // Reconcile by the known ID even if its terminal WS event preceded admission response.
  void rehydrate().then(() => rehydrate())
}

function handleTaskUpdate(update: TaskUpdate): void {
  let task = tasks.get(update.task_id)
  if (!task && (decodeGoogleImportProgress(update.google_import) || /^rw_[a-f0-9-]{36}$/.test(update.task_id))) {
    // This is a fresh owner-scoped WS event, unlike an historical snapshot.
    rehydrateActive(update.task_id, { ...update, total: 0, uploaded: 0 }, true)
    task = tasks.get(update.task_id)
  }
  if (!task) return
  // WS size is total bytes, not the committed file ID.
  mergeServerTask(task, { ...update, total: update.size }, 'ws')
}

function dismissUnknown(taskId: string): void {
  const task = tasks.get(taskId)
  if (task && !task.cancelPending && (task.phase === 'unknown' || (task.phase === 'error' && (task.syncIssue === 'owner_changed' || ((!!task.googleImport || task.taskId.startsWith('rw_')) && task.terminalConfirmed))))) tasks.delete(taskId)
}

/** Merge authoritative owner snapshots into existing tasks, not just new ones. */
function rehydrate(): Promise<void> {
  if (reconcileRun) return reconcileRun
  reconcileRun = (async () => {
    const ids = taskList.value.filter(t => t.started && /^[a-zA-Z0-9_-]{1,128}$/.test(t.taskId)).map(t => t.taskId)
    const batches: string[][] = []
    for (let i = 0; i < ids.length; i += 32) batches.push(ids.slice(i, i + 32))
    if (!batches.length) batches.push([])

    for (const known of batches) {
      const revisions = new Map(taskList.value.map(t => [t.taskId, t.revision]))
      try {
        const { tasks: serverTasks } = await fetchTasks(known)
        if (!serverTasks || typeof serverTasks !== 'object') continue
        for (const [taskId, status] of Object.entries(serverTasks)) {
          if (!status || typeof status.status !== 'string') continue
          const task = tasks.get(taskId)
          // Skip snapshots started before a local transition or newer WS event.
          if (task) {
            if (revisions.get(taskId) !== task.revision) continue
            mergeServerTask(task, status, 'snapshot')
          } else if (!revisions.has(taskId)) {
            rehydrateActive(taskId, status)
          }
        }
        for (const taskId of known) {
          if (Object.prototype.hasOwnProperty.call(serverTasks, taskId)) continue
          const task = tasks.get(taskId)
          if (!task || revisions.get(taskId) !== task.revision || terminal(task.phase) ||
              task.cancelPending || activeRequests.has(taskId) || task.phase === 'queued' || task.phase === 'checking') continue
          task.missingSnapshots++
          // Absence can mean restart/expired retention. Never infer success.
          if (task.missingSnapshots >= 2) {
            task.phase = 'unknown'
            task.revision++
          }
        }
      } catch {
        // Offline/failed requests are not evidence a task ended.
      }
    }
  })().finally(() => { reconcileRun = null })
  return reconcileRun
}

/** Kiểm tra có conflict không (để UI biết hiện dialog) */
function getConflicts(): UploadTask[] {
  return taskList.value.filter((t) => t.phase === 'checking')
}

// ──────────────────────────────────────────────
// Export composable
// ──────────────────────────────────────────────

export function useUploadQueue() {
  return {
    tasks: readonly(tasks) as unknown as Map<string, UploadTask>,
    taskList,
    uploadingCount,
    doneCount,
    errorCount,
    hasActiveUploads,
    enqueueFiles,
    resolveConflicts,
    cancelTask,
    retryTask,
    clearDone,
    dismissUnknown,
    handleTaskUpdate,
    registerWorkerTask,
    rehydrate,
    getConflicts,
  }
}
