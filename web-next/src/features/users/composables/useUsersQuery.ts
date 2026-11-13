/**
 * useUsersQuery — composable quản lý users data.
 */
import { useQuery, useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed } from 'vue'
import { fetchUsers, createUser, deleteUser, resetUserPassword } from '../api/usersApi'

export const USERS_QUERY_KEY = ['users'] as const

export function useUsersQuery() {
  const query = useQuery({
    queryKey: USERS_QUERY_KEY,
    queryFn: fetchUsers,
    refetchOnWindowFocus: true,
  })
  const users = computed(() => query.data.value?.users ?? [])
  return { ...query, users }
}

export function useCreateUser() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ username, password }: { username: string; password?: string }) =>
      createUser(username, password),
    onSuccess: () => qc.invalidateQueries({ queryKey: USERS_QUERY_KEY }),
  })
}

export function useDeleteUser() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (username: string) => deleteUser(username),
    onSuccess: () => qc.invalidateQueries({ queryKey: USERS_QUERY_KEY }),
  })
}

export function useResetUserPassword() {
  return useMutation({
    mutationFn: (username: string) => resetUserPassword(username),
  })
}
