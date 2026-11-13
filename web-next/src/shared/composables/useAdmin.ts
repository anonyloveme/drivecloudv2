/**
 * useAdmin — shared composable cho admin detection.
 * Probe GET /api/users một lần, cache kết quả.
 * Dùng bởi SettingsView và UsersView.
 */
import { ref, readonly } from 'vue'
import { api } from '@/shared/api/apiClient'

const isAdmin = ref<boolean | null>(null) // null = chưa biết
let probePromise: Promise<boolean> | null = null

async function probeAdmin(): Promise<boolean> {
  if (isAdmin.value !== null) return isAdmin.value
  if (probePromise) return probePromise

  probePromise = (async () => {
    try {
      await api.get('/api/users')
      isAdmin.value = true
    } catch {
      isAdmin.value = false
    }
    probePromise = null
    return isAdmin.value!
  })()

  return probePromise
}

export function useAdmin() {
  return {
    isAdmin: readonly(isAdmin),
    probeAdmin,
    setAdmin: (v: boolean) => (isAdmin.value = v),
  }
}
