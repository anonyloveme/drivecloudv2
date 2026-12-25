import { api } from '@/shared/api/apiClient'

export type StorageCategory = 'images' | 'videos' | 'audio' | 'documents' | 'other'
export type HistoryDays = 7 | 30 | 90
export const ACTIVITY_ACTIONS = ['upload', 'file_received', 'folder_created', 'rename', 'trash', 'restore'] as const
export type ActivityFilter = 'all' | (typeof ACTIVITY_ACTIONS)[number]

export interface OwnerStorage {
  active_bytes: number
  trashed_bytes: number
  file_count: number
  folder_count: number
  trash_file_count: number
}

export interface RecentFile {
  id: number
  filename: string
  path: string
  size: number
  mime_type?: string
  created_at: string
  has_thumb: boolean
}

export interface HomeData {
  storage: OwnerStorage
  categories: { kind: StorageCategory; bytes: number; count: number }[]
  recent: RecentFile[]
  active_requests: number
  active_shares: number
}

export interface ActivityEvent {
  id: number
  occurred_at: string
  action: string
  filename?: string
  path?: string
  file_id?: number
  size?: number
}

export interface ActivityPage {
  events: ActivityEvent[]
  next_cursor?: string | null
  history_days: number
}

export interface StoragePoint {
  date: string
  observed_at: string
  active_bytes: number
  trashed_bytes: number
  file_count: number
}

export interface StorageHistory {
  points: StoragePoint[]
  scope: 'logical_data'
}

export function fetchHome() {
  return api.get<HomeData>('/api/home')
}

export function fetchActivity(days: HistoryDays, action: ActivityFilter, limit = 20, cursor?: string) {
  const params = { days, action, limit, ...(cursor ? { cursor } : {}) }
  return api.get<ActivityPage>('/api/activity', params)
}

export function fetchStorageHistory(days: HistoryDays) {
  return api.get<StorageHistory>('/api/storage-history', { days })
}
