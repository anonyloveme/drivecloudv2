/**
 * useUploadQueue — composable quản lý upload queue.
 *
 * Module-level state (singleton shared across components).
 * Chịu trách nhiệm: chunk loop, conflict check, cancel, retry,
 * WS merge, rehydrate từ GET /api/tasks.
 */
import { reactive, computed, readonly } from 'vue'
import { v4 as uuidv4 } from 'uuid'
import { uploadChunk, checkExists, cancelUpload, fetchTasks } from '../api/uploadApi'
import { createFolder, fetchFiles } from '@/features/files/api/filesApi'
import { dirsToCreate, type RelativeFile } from '../utils/relativePath'
import { UPLOAD_CHUNK_SIZE, UPLOAD_MAX_RETRIES } from '@/shared/config'
import type { TaskUpdate } from '@/shared/types'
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
}

// ──────────────────────────────────────────────
// Module-level singleton state
// ──────────────────────────────────────────────

const tasks = reactive<Map<string, UploadTask>>(new Map())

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
  opts: { createDirs?: boolean } = {},
): Promise<void> {
  // Nhận cả 2 dạng để chỗ gọi cũ (truyền File[]) không phải sửa.
  const entries: RelativeFile[] = (files as unknown[]).map((f) => {
    if (f && typeof f === 'object' && 'file' in (f as object) && 'relDir' in (f as object)) {
      return f as RelativeFile
    }
    return { file: f as File, relDir: '' }
  }).filter((e) => !!e.file)

  if (entries.length === 0) return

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

  const filesOnly = entries.map((e) => e.file)

  // Bước 1: Check trùng
  const filenames = filesOnly.map((f) => f.name)
  let existingSet = new Set<string>()
  try {
    const resp = await checkExists(path, filenames)
    existingSet = new Set(resp.existing ?? [])
  } catch {
    // Nếu check fails, cứ tiếp tục upload (không block)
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
      phase: existingSet.has(file.name) ? 'checking' : 'queued',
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
    }
  })

  // Thêm vào queue
  for (const t of newTasks) {
    tasks.set(t.taskId, t)
  }

  // Bước 3: Xử lý conflict — nếu có file trùng, emit event để UI hiện ConflictDialog
  // Ở đây chúng ta set phase='checking' và để UI tự resolve
  const conflicting = newTasks.filter((t) => t.phase === 'checking')
  if (conflicting.length > 0) {
    // Đợi UI resolve conflict qua resolveConflicts()
    // Không bắt đầu upload cho đến khi conflict được resolve
    return
  }

  // Bước 4: Bắt đầu upload tuần tự
  await processQueue()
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
    }
  }
  await processQueue()
}

/** Xử lý queue: upload tuần tự các task queued */
async function processQueue(): Promise<void> {
  const nextTask = taskList.value.find((t) => t.phase === 'queued')
  if (!nextTask) return

  await uploadSingleFile(nextTask)

  // Tiếp tục task tiếp theo
  await processQueue()
}

/** Upload 1 file: chunk loop tuần tự */
async function uploadSingleFile(task: UploadTask): Promise<void> {
  task.phase = 'uploading'
  task.phaseAProgress = 0
  task.errorMessage = ''

  const startTime = Date.now()

  for (let i = 0; i < task.totalChunks; i++) {
    // Kiểm tra task có bị cancel không
    if (!tasks.has(task.taskId)) return

    const start = i * UPLOAD_CHUNK_SIZE
    const end = Math.min(start + UPLOAD_CHUNK_SIZE, task.totalSize)
    const chunk = task.file.slice(start, end)

    task.currentChunk = i

    let success = false
    for (let attempt = 0; attempt < UPLOAD_MAX_RETRIES; attempt++) {
      try {
        const isLast = i === task.totalChunks - 1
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
        })

        // Cập nhật Phase A progress
        task.phaseAProgress = Math.round(((i + 1) / task.totalChunks) * 100)

        // Tính speed và ETA
        const elapsed = (Date.now() - startTime) / 1000
        const bytesUploaded = end
        task.speed = elapsed > 0 ? bytesUploaded / elapsed : 0
        task.eta = task.speed > 0 ? Math.round((task.totalSize - bytesUploaded) / task.speed) : 0

        // Nếu là chunk cuối và backend trả processing_telegram → chuyển sang Phase B
        if (isLast && resp.status === 'processing_telegram') {
          task.phase = 'processing'
          task.phaseAProgress = 100
          task.phaseBProgress = 0
        }

        success = true
        break
      } catch (err: unknown) {
        const apiErr = err as { status?: number }
        // Không retry khi bị cancel
        if (!tasks.has(task.taskId)) return

        if (attempt < UPLOAD_MAX_RETRIES - 1) {
          // Chờ 1s trước khi retry
          await new Promise((r) => setTimeout(r, 1000))
        } else {
          task.phase = 'error'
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
}

/** Hủy 1 task */
async function cancelTask(taskId: string): Promise<void> {
  const task = tasks.get(taskId)
  if (!task) return

  // Gọi API cancel (best-effort, không block)
  try {
    await cancelUpload(taskId)
  } catch {
    // Bỏ qua lỗi — task có thể đã xong ở backend
  }

  task.phase = 'cancelled'
  // Xóa khỏi queue sau 5s
  setTimeout(() => tasks.delete(taskId), 5000)
}

/** Retry 1 task bị lỗi */
async function retryTask(taskId: string): Promise<void> {
  const task = tasks.get(taskId)
  if (!task || task.phase !== 'error') return

  task.phase = 'queued'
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

/** Merge WebSocket TaskUpdate vào queue */
function handleTaskUpdate(update: TaskUpdate): void {
  const task = tasks.get(update.task_id)
  if (!task) return

  // Phase B: Telegram processing progress
  if (task.phase === 'processing' || task.phase === 'uploading') {
    if (update.status === 'done') {
      task.phase = 'done'
      task.phaseBProgress = 100
      task.fileId = update.size ?? null // backend dùng size field cho file_id trong 1 số trường hợp
      task.doneAt = Date.now()
      // The list must refetch once the server has finished pushing to Telegram,
      // otherwise a freshly uploaded file stays invisible until a manual reload.
      queryClient.invalidateQueries({ queryKey: ['files'] })
      // Xóa sau 30s
      setTimeout(() => tasks.delete(task.taskId), 30000)
    } else if (update.status === 'error') {
      task.phase = 'error'
      task.errorMessage = update.message ?? 'Upload failed'
    } else if (update.status === 'cancelled') {
      task.phase = 'cancelled'
      setTimeout(() => tasks.delete(task.taskId), 5000)
    } else if (update.percent > 0) {
      // Cập nhật Phase B progress từ WS
      if (task.phase === 'processing') {
        task.phaseBProgress = update.percent
      }
      // Cập nhật speed/eta từ WS
      if (update.speed) task.speed = update.speed
      if (update.eta) task.eta = update.eta
    }
  }
}

/** Rehydrate: lấy tasks đang chạy từ backend và merge vào queue */
async function rehydrate(): Promise<void> {
  try {
    const resp = await fetchTasks()
    const serverTasks = resp.tasks ?? {}

    for (const [taskId, status] of Object.entries(serverTasks)) {
      // Chỉ rehydrate tasks không có trong queue hiện tại
      if (tasks.has(taskId)) continue

      // Chỉ rehydrate tasks đang active (không done/error/cancelled)
      if (['done', 'error', 'cancelled'].includes(status.status)) continue

      // A task can finish between the API snapshot and this loop; the phase the
      // server reports is authoritative, so trust it before falling back to
      // the raw status.
      const serverPhase = status.phase ?? ''
      if (['done', 'error', 'cancelled'].includes(serverPhase)) continue

      const isProcessing =
        status.status === 'telegram' ||
        status.status === 'processing' ||
        serverPhase === 'telegram_upload' ||
        serverPhase === 'processing'

      tasks.set(taskId, {
        taskId,
        file: new File([], status.filename ?? 'unknown'), // placeholder — không có file object gốc
        filename: status.filename ?? 'unknown',
        path: '/', // không biết path chính xác
        overwrite: false,
        phase: isProcessing ? 'processing' : 'uploading',
        phaseAProgress: status.percent ?? 0,
        phaseBProgress: isProcessing ? (status.percent ?? 0) : 0,
        speed: status.speed ?? 0,
        eta: status.eta ?? 0,
        currentChunk: 0,
        totalChunks: 0,
        totalSize: status.total ?? 0,
        errorMessage: '',
        fileId: null,
        doneAt: null,
        relDir: '', // task khôi phục từ server không biết cấu trúc thư mục gốc
      })
    }
  } catch {
    // Bỏ qua lỗi rehydrate — không critical
  }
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
    handleTaskUpdate,
    rehydrate,
    getConflicts,
  }
}
