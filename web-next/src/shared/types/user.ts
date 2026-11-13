/** User object — khớp với struct database.User */
export interface User {
  id: number
  username: string
  created_at: string
  file_count: number
  total_size: number
}

/** Response của GET /api/users */
export interface UsersResponse {
  users: User[]
}
