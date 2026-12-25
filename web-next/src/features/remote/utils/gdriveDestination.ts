/** The destination API returns owned folder metadata only; [] is a valid empty folder. */
export interface DriveDestinationFolder { id: number; filename: string }
export interface DriveDestinationResponse { path: string; folders: DriveDestinationFolder[] }

export function validDriveDestinationPath(path: string): boolean {
  if (path === '/') return true
  if (!path.startsWith('/') || path.length > 4096 || /[\\\x00-\x1f\x7f]/.test(path)) return false
  const parts = path.slice(1).split('/')
  return parts.length <= 128 && parts.every(p => p.length > 0 && p !== '.' && p !== '..')
}
export function joinDriveDestination(parent: string, name: string): string | null {
  if (!validDriveDestinationPath(parent) || !name || name === '.' || name === '..' || /[/\\\x00-\x1f\x7f]/.test(name)) return null
  const result = (parent === '/' ? '' : parent) + '/' + name
  return validDriveDestinationPath(result) ? result : null
}
export function decodeDriveDestination(input: unknown, requested: string): DriveDestinationResponse {
  if (!validDriveDestinationPath(requested) || input === null || typeof input !== 'object') throw Error('invalid_destination_response')
  const raw = input as { path?: unknown; folders?: unknown }
  if (raw.path !== requested || !Array.isArray(raw.folders)) throw Error('invalid_destination_response')
  const ids = new Set<number>()
  const folders: DriveDestinationFolder[] = raw.folders.map(value => {
    if (value === null || typeof value !== 'object') throw Error('invalid_destination_response')
    const folder = value as { id?: unknown; filename?: unknown }
    if (typeof folder.id !== 'number' || !Number.isSafeInteger(folder.id) || folder.id <= 0 ||
      ids.has(folder.id) || typeof folder.filename !== 'string' || joinDriveDestination(requested, folder.filename) === null) {
      throw Error('invalid_destination_response')
    }
    ids.add(folder.id)
    return { id: folder.id, filename: folder.filename }
  })
  return { path: requested, folders }
}
export function driveDestinationReady(verified: string | null, requested: string, loading: boolean, failed: boolean): boolean {
  return !loading && !failed && verified === requested && validDriveDestinationPath(requested)
}
export function validGoogleImportTaskID(value: unknown): value is string {
  return typeof value === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value)
}
