/**
 * usersApi — API module cho users admin operations.
 */
import { api } from '@/shared/api/apiClient'
import type { UsersResponse } from '@/shared/types'

/** GET /api/users */
export function fetchUsers(): Promise<UsersResponse> {
  return api.get<UsersResponse>('/api/users')
}

/** POST /api/users — tạo user mới */
export function createUser(
  username: string,
  password?: string,
): Promise<{ status: string; temp_password: string }> {
  const data: Record<string, string> = { username }
  if (password) data.password = password
  return api.postForm('/api/users', data)
}

/** DELETE /api/users/:username */
export function deleteUser(username: string): Promise<{ status: string }> {
  return api.del(`/api/users/${username}`)
}

/** POST /api/users/:username/reset-pass */
export function resetUserPassword(
  username: string,
): Promise<{ status: string; temp_password: string }> {
  return api.post(`/api/users/${username}/reset-pass`)
}
