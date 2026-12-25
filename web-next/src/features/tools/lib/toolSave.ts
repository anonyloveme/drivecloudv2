import type { FileItem } from '@/shared/types'

export interface ToolFolder {
  id: number
  filename: string
}

interface DestinationReader {
  session: () => Promise<string>
  list: (path: string) => Promise<FileItem[]>
}

export type SaveFailure = 'name' | 'destination' | 'session' | 'admission'

export class ToolSaveError extends Error {
  readonly code: SaveFailure
  constructor(code: SaveFailure) { super(code); this.code = code }
}

// The backend uses '<uuid>_<filename>' as a temporary basename. Leave space
// for that prefix, and reject traversal, invisible/control characters and the
// duplicate-check API's pipe separator rather than silently renaming a result.
export function safeToolSaveName(name: string): boolean {
  return name.length > 0 && name === name.trim() && name !== '.' && name !== '..' &&
    !/[<>:"/\\|?*\p{Cc}\p{Cf}\p{Cs}]/u.test(name) && !/[. ]$/u.test(name) &&
    !/^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/iu.test(name) &&
    new TextEncoder().encode(name).length <= 200
}

export function toolFolderPath(chain: readonly ToolFolder[]): string {
  if (chain.length > 32 || chain.some(f => !Number.isSafeInteger(f.id) || f.id <= 0 || !safeToolSaveName(f.filename))) {
    throw new ToolSaveError('destination')
  }
  const path = '/' + chain.map(f => f.filename).join('/')
  if (new TextEncoder().encode(path).length > 2048) throw new ToolSaveError('destination')
  return path
}

export function ownToolFolders(rows: FileItem[], owner: string, parent: string): ToolFolder[] {
  return rows
    .filter(f => f.is_folder === true && !f.deleted_at && f.owner === owner && f.path === parent &&
      Number.isSafeInteger(f.id) && f.id > 0 && safeToolSaveName(f.filename))
    .map(f => ({ id: f.id, filename: f.filename }))
}

// Listing a non-existent path may return an empty list rather than 404. Check
// every selected folder's stable ID + exact name/owner in its parent's fresh
// listing, then check the current authenticated account again before admission.
// Root has no folder row; / is implicit for this authenticated account.
export async function verifyToolDestination(reader: DestinationReader, owner: string, chain: readonly ToolFolder[]) {
  const path = toolFolderPath(chain)
  if (!owner || await reader.session() !== owner) throw new ToolSaveError('session')
  let parent = '/'
  let rows = await reader.list(parent)
  for (const selected of chain) {
    if (!ownToolFolders(rows, owner, parent).some(f => f.id === selected.id && f.filename === selected.filename)) {
      throw new ToolSaveError('destination')
    }
    parent = parent === '/' ? '/' + selected.filename : parent + '/' + selected.filename
    rows = await reader.list(parent)
  }
  if (await reader.session() !== owner) throw new ToolSaveError('session')
  return { path, folders: ownToolFolders(rows, owner, path) }
}

interface AdmissionBackend extends DestinationReader {
  enqueue: (file: File, destination: string, owner: string) => Promise<string[]>
}

// One gate per open dialog. Concurrent calls cannot perform duplicate checks
// or enqueue a second task; no-ID failure can retry only via another explicit
// call. A successful admission remains latched even before the dialog closes.
export function createToolSaveAdmission() {
  let pending = false
  let accepted = false
  return async (backend: AdmissionBackend, owner: string, chain: readonly ToolFolder[], file: File, signal: AbortSignal) => {
    if (pending || accepted) return null
    pending = true
    try {
      if (!safeToolSaveName(file.name)) throw new ToolSaveError('name')
      const destination = await verifyToolDestination(backend, owner, chain)
      signal.throwIfAborted()
      const ids = await backend.enqueue(file, destination.path, owner)
      if (!ids.length) throw new ToolSaveError('admission')
      accepted = true
      return ids
    } finally {
      pending = false
    }
  }
}
