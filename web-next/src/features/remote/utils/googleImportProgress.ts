import type { GoogleImportProgress } from '@/shared/types/task'
import { validDriveDestinationPath } from './gdriveDestination'

// Ignore malformed state rather than rendering or navigating to unvalidated data.
export function decodeGoogleImportProgress(value: unknown): GoogleImportProgress | null {
  if (!value || typeof value !== 'object') return null
  const v = value as Record<string, unknown>
  const integer = (n: unknown, max = 50000): n is number => typeof n === 'number' && Number.isSafeInteger(n) && n >= 0 && n <= max
  if (!integer(v.revision, Number.MAX_SAFE_INTEGER) || v.revision < 1 ||
      typeof v.plan_ready !== 'boolean' || typeof v.finished !== 'boolean' || typeof v.destination_ready !== 'boolean') return null
  if (!integer(v.planned_items) || !integer(v.planned_files) || !integer(v.planned_folders) || !integer(v.completed_items) ||
      !integer(v.imported_files) || !integer(v.created_folders) || !integer(v.skipped_items) || !integer(v.failed_items) ||
      !integer(v.known_bytes, 256 * 1024 ** 3) || !integer(v.unknown_sizes)) return null
  if (v.completed_items !== v.imported_files + v.created_folders + v.skipped_items + v.failed_items ||
      v.completed_items > v.planned_items || v.planned_files + v.planned_folders > v.planned_items ||
      v.imported_files > v.planned_files || v.created_folders > v.planned_folders || v.unknown_sizes > v.planned_files) return null
  const name = typeof v.source_name === 'string' && v.source_name.length <= 400 && !/[\x00-\x1f\x7f]/.test(v.source_name) ? v.source_name : ''
  const kind = v.source_kind === 'file' || v.source_kind === 'folder' ? v.source_kind : undefined
  if (v.plan_ready ? (!name || !kind || v.planned_items < 1) : (v.planned_items !== 0 || v.destination_ready)) return null
  const path = v.destination_ready && typeof v.destination_path === 'string' && validDriveDestinationPath(v.destination_path) ? v.destination_path : undefined
  if (v.destination_ready && !path) return null
  return {
    revision: v.revision, plan_ready: v.plan_ready, finished: v.finished, source_name: name || undefined, source_kind: kind,
    planned_items: v.planned_items, planned_files: v.planned_files, planned_folders: v.planned_folders,
    completed_items: v.completed_items, imported_files: v.imported_files, created_folders: v.created_folders,
    skipped_items: v.skipped_items, failed_items: v.failed_items, known_bytes: v.known_bytes, unknown_sizes: v.unknown_sizes,
    destination_ready: v.destination_ready, destination_path: path,
  }
}
export function googleImportPercent(meta: GoogleImportProgress): number {
  if (!meta.plan_ready || meta.planned_items <= 0) return 0
  return Math.max(0, Math.min(100, Math.floor(meta.completed_items * 100 / meta.planned_items)))
}
export function googleImportTitle(meta: GoogleImportProgress): string {
  return meta.source_name || 'Google Drive'
}
