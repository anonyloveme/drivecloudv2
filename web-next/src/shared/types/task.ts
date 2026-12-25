export interface GoogleImportProgress {
  revision: number
  plan_ready: boolean
  finished: boolean
  source_name?: string
  source_kind?: "file" | "folder"
  planned_items: number
  planned_files: number
  planned_folders: number
  completed_items: number
  imported_files: number
  created_folders: number
  skipped_items: number
  failed_items: number
  known_bytes: number
  unknown_sizes: number
  destination_ready: boolean
  destination_path?: string
}

/** Task status object — khớp với struct tgclient.UploadStatus */
export interface TaskStatus {
  google_import?: GoogleImportProgress
  status: string
  percent: number
  phase?: string
  progress: number
  uploaded: number
  total: number
  speed?: number
  eta?: number
  filename?: string
  owner?: string
  file_id?: number
  message?: string

  // Legacy fields từ backend (deprecated nhưng vẫn có thể trả về)
  size?: number
  uploaded_bytes?: number
}

/** Response của GET /api/tasks */
export interface TasksResponse {
  tasks: Record<string, TaskStatus>
}

/** WebSocket message — cùng format với TaskUpdate */
export interface TaskUpdate {
  google_import?: GoogleImportProgress
  task_id: string
  status: string
  phase?: string
  progress: number
  percent: number
  message?: string
  filename?: string
  size?: number
  uploaded_bytes?: number
  speed?: number
  eta?: number
}
