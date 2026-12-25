import { api } from '@/shared/api/apiClient'
import {
  assetPath,
  MAX_VAULT_BYTES,
  parseVaultAsset,
  parseVaultInventory,
  startRawUpload,
  VAULT_ROOT,
  VaultClientError,
  type VaultAsset,
  type VaultInventory,
  type UploadHandle,
} from './vaultContracts'
export const vaultApi = {
  async list(signal?: AbortSignal): Promise<VaultInventory> {
    return parseVaultInventory(await api.get(VAULT_ROOT, undefined, { cache: 'no-store', signal }))
  },
  async reserve(file: File): Promise<VaultAsset> {
    if (file.size > MAX_VAULT_BYTES) throw new VaultClientError('invalid_input')
    const a = parseVaultAsset(
      await api.post(VAULT_ROOT, { name: file.name, mime: file.type, size: file.size }),
    )
    if (a.state !== 'reserved' || a.size !== file.size)
      throw new VaultClientError('invalid_response')
    return a
  },
  upload(id: string, file: File, onProgress: (bytes: number) => void): UploadHandle {
    // Reserve uses the normal authenticated apiClient/CSRF bootstrap. The raw
    // request sends only the chosen File to a fixed, same-origin vault path.
    return startRawUpload({
      origin: window.location.origin,
      cookie: document.cookie,
      file,
      id,
      onProgress,
      makeXHR: () => new XMLHttpRequest(),
    })
  },
  cancel(id: string): Promise<unknown> {
    return api.post(assetPath(id) + '/cancel')
  },
  async reconcile(id: string): Promise<VaultAsset> {
    const a = parseVaultAsset(await api.post(assetPath(id) + '/reconcile'))
    if (a.id !== id) throw new VaultClientError('invalid_response')
    return a
  },
  delete(id: string): Promise<unknown> {
    return api.del(assetPath(id))
  },
}
