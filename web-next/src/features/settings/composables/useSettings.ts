/**
 * useSettings — composable quản lý settings state.
 * Detect admin status, provide query hooks cho các settings sections.
 */
import { ref, readonly, computed } from 'vue'
import { useQuery, useMutation, useQueryClient } from '@tanstack/vue-query'
import {
  getUserSettings,
  getAdminSettings,
  getBotUserSettings,
  getBackupStatus,
  listPasskeys,
  changePassword,
  setTheme,
  setWebDAV,
  setS3,
  setS3Credentials,
  setUploadAPI,
  regenerateAPIKey,
  deleteAPIKey,
  setBotUserSettings,
  setBotPool,
  startBackup,
  toggleBackup,
  restoreBackup,
  deletePasskey,
  renamePasskey,
  restartApp,
} from '../api/settingsApi'

// ──────────────────────────────────────────────
// Admin detection (module-level singleton)
// ──────────────────────────────────────────────
const isAdmin = ref<boolean | null>(null) // null = chưa biết

export function useAdmin() {
  return { isAdmin: readonly(isAdmin), setAdmin: (v: boolean) => (isAdmin.value = v) }
}

// ──────────────────────────────────────────────
// Query hooks
// ──────────────────────────────────────────────
export const SETTINGS_USER_KEY = ['settings', 'user'] as const
export const SETTINGS_ADMIN_KEY = ['settings', 'admin'] as const
export const SETTINGS_BOT_USER_KEY = ['settings', 'bot-user'] as const
export const SETTINGS_BACKUP_KEY = ['settings', 'backup'] as const
export const PASSKEYS_KEY = ['passkeys'] as const

export function useUserSettingsQuery() {
  return useQuery({ queryKey: SETTINGS_USER_KEY, queryFn: getUserSettings })
}

/** Global admin settings — only fetched once the admin role is known. */
export function useAdminSettingsQuery() {
  return useQuery({
    queryKey: SETTINGS_ADMIN_KEY,
    queryFn: getAdminSettings,
    enabled: computed(() => isAdmin.value === true),
  })
}

export function useBotUserSettingsQuery() {
  return useQuery({ queryKey: SETTINGS_BOT_USER_KEY, queryFn: getBotUserSettings })
}

export function useBackupStatusQuery() {
  return useQuery({
    queryKey: SETTINGS_BACKUP_KEY,
    queryFn: getBackupStatus,
    enabled: computed(() => isAdmin.value === true),
  })
}

export function usePasskeysQuery() {
  return useQuery({ queryKey: PASSKEYS_KEY, queryFn: listPasskeys })
}

// ──────────────────────────────────────────────
// Mutation hooks
// ──────────────────────────────────────────────
export function useChangePassword() {
  return useMutation({
    mutationFn: ({ oldPassword, newPassword }: { oldPassword: string; newPassword: string }) =>
      changePassword(oldPassword, newPassword),
  })
}

export function useSetTheme() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (theme: string) => setTheme(theme),
    onSuccess: () => qc.invalidateQueries({ queryKey: SETTINGS_USER_KEY }),
  })
}

export function useSetWebDAV() {
  return useMutation({ mutationFn: (enabled: boolean) => setWebDAV(enabled) })
}

export function useSetS3() {
  return useMutation({ mutationFn: (enabled: boolean) => setS3(enabled) })
}

export function useSetS3Credentials() {
  return useMutation({
    mutationFn: ({ accessKey, secretKey }: { accessKey: string; secretKey: string }) =>
      setS3Credentials(accessKey, secretKey),
  })
}

export function useSetUploadAPI() {
  return useMutation({ mutationFn: (enabled: boolean) => setUploadAPI(enabled) })
}

export function useRegenerateAPIKey() {
  return useMutation({ mutationFn: regenerateAPIKey })
}

export function useDeleteAPIKey() {
  return useMutation({ mutationFn: deleteAPIKey })
}

export function useSetBotUserSettings() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: setBotUserSettings,
    onSuccess: () => qc.invalidateQueries({ queryKey: SETTINGS_BOT_USER_KEY }),
  })
}

export function useSetBotPool() {
  return useMutation({ mutationFn: setBotPool })
}

export function useStartBackup() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: startBackup,
    onSuccess: () => qc.invalidateQueries({ queryKey: SETTINGS_BACKUP_KEY }),
  })
}

export function useToggleBackup() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (enabled: boolean) => toggleBackup(enabled),
    onSuccess: () => qc.invalidateQueries({ queryKey: SETTINGS_BACKUP_KEY }),
  })
}

export function useRestoreBackup() {
  return useMutation({ mutationFn: (file: File) => restoreBackup(file) })
}

export function useDeletePasskey() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => deletePasskey(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: PASSKEYS_KEY }),
  })
}

export function useRenamePasskey() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, name }: { id: number; name: string }) => renamePasskey(id, name),
    onSuccess: () => qc.invalidateQueries({ queryKey: PASSKEYS_KEY }),
  })
}

export function useRestartApp() {
  return useMutation({ mutationFn: restartApp })
}
