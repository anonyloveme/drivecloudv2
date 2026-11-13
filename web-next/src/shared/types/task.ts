/** Task status object — khớp với struct tgclient.UploadStatus */
export interface TaskStatus {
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
