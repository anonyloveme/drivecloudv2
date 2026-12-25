<script setup lang="ts">
/**
 * UsersView — admin user management.
 * Guarded: nếu không phải admin, hiển thị "not authorized".
 */
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Users, Plus, Trash2, RotateCcw, ShieldAlert, RefreshCw, Copy, Check } from '@lucide/vue'
import {
  useUsersQuery,
  useCreateUser,
  useDeleteUser,
  useResetUserPassword,
} from '../composables/useUsersQuery'
import { useAdmin } from '@/features/settings/composables/useSettings'
import { api } from '@/shared/api/apiClient'
import ConfirmActionDialog from '@/shared/components/ConfirmActionDialog.vue'
import PageHero from '@/shared/components/PageHero.vue'
import type { User } from '@/shared/types'

const { t, locale } = useI18n()
const { isAdmin, setAdmin } = useAdmin()
const { users, isLoading, error, refetch } = useUsersQuery()
const createMut = useCreateUser()
const deleteMut = useDeleteUser()
const resetPassMut = useResetUserPassword()

// ── Admin check ──
onMounted(async () => {
  if (isAdmin.value === null) {
    try {
      await api.get('/api/users')
      setAdmin(true)
    } catch {
      setAdmin(false)
    }
  }
})

// ── Create user dialog ──
const showCreateDialog = ref(false)
const newUsername = ref('')
const newPassword = ref('')
const createResult = ref<{ username: string; tempPassword: string } | null>(null)

function handleCreate() {
  createMut.mutate(
    { username: newUsername.value.trim(), password: newPassword.value || undefined },
    {
      onSuccess: (data) => {
        createResult.value = { username: newUsername.value, tempPassword: data.temp_password }
        newUsername.value = ''
        newPassword.value = ''
      },
    },
  )
}

function openCreateDialog() {
  showCreateDialog.value = true
  createResult.value = null
}

// ── Delete user ──
const showDeleteConfirm = ref(false)
const deleteTarget = ref<User | null>(null)

function handleDelete(user: User) {
  deleteTarget.value = user
  showDeleteConfirm.value = true
}

function confirmDelete() {
  if (!deleteTarget.value) return
  deleteMut.mutate(deleteTarget.value.username, {
    onSuccess: () => {
      showDeleteConfirm.value = false
      deleteTarget.value = null
    },
  })
}

// ── Reset password ──
const showResetConfirm = ref(false)
const resetTarget = ref<User | null>(null)
const resetResult = ref<{ username: string; tempPassword: string } | null>(null)

function handleResetPassword(user: User) {
  resetTarget.value = user
  showResetConfirm.value = true
}

function confirmResetPassword() {
  if (!resetTarget.value) return
  resetPassMut.mutate(resetTarget.value.username, {
    onSuccess: (data) => {
      resetResult.value = {
        username: resetTarget.value!.username,
        tempPassword: data.temp_password,
      }
      showResetConfirm.value = false
      resetTarget.value = null
    },
  })
}

// ── Copy to clipboard ──
const copied = ref(false)
async function copyText(text: string) {
  await navigator.clipboard.writeText(text)
  copied.value = true
  setTimeout(() => (copied.value = false), 2000)
}

// ── Helpers ──
function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}

function formatDate(dateStr: string): string {
  return new Date(dateStr).toLocaleDateString(locale.value, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  })
}
</script>

<template>
  <div class="flex h-full min-w-0 w-full flex-col overflow-hidden">
    <!-- Not authorized -->
    <div
      v-if="isAdmin === false"
      class="flex flex-1 flex-col items-center justify-center gap-3 p-6"
    >
      <ShieldAlert :size="48" class="text-red-400" />
      <p class="text-lg font-medium text-red-500">{{ t('not_authorized') }}</p>
    </div>

    <template v-else>
      <!-- Header -->
      <div class="shrink-0 px-4 pt-4 md:px-6 md:pt-6">
        <PageHero
          :title="t('users')"
          :subtitle="t('users_desc')"
          :icon="Users"
          tone="emerald"
          compact
        >
          <template #stats>
            <span class="chip-glass">
              <Users :size="12" />
              {{ users.length }} {{ t('items_suffix') }}
            </span>
          </template>
          <template #actions>
            <button class="btn-glass !py-2 max-sm:min-h-11 max-sm:min-w-11" :aria-label="t('create_account')" @click="openCreateDialog">
              <Plus :size="16" />
              {{ t('create_account') }}
            </button>
            <button class="btn-glass !py-2 max-sm:min-h-11 max-sm:min-w-11" :aria-label="t('refresh')" :title="t('refresh')" @click="refetch()">
              <RefreshCw :size="16" :class="isLoading ? 'animate-spin' : ''" />
              <span class="hidden sm:inline">{{ t('refresh') }}</span>
            </button>
          </template>
        </PageHero>
      </div>

      <!-- Error -->
      <div v-if="error" class="flex flex-1 flex-col items-center justify-center gap-3 p-6">
        <p class="text-sm text-red-500">{{ t('error.load_failed') }}</p>
        <button
          class="flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
          @click="refetch()"
        >
          <RefreshCw :size="16" />
          {{ t('error.retry') }}
        </button>
      </div>

      <!-- Empty -->
      <div
        v-else-if="!isLoading && users.length === 0"
        class="flex flex-1 flex-col items-center justify-center gap-3 p-6"
      >
        <Users :size="48" class="text-slate-300 dark:text-slate-600" />
        <p class="text-lg font-medium text-slate-400">{{ t('users_desc') }}</p>
      </div>

      <!-- Table -->
      <div
        v-else
        class="no-scrollbar m-4 min-h-0 flex-1 overflow-auto rounded-2xl border border-slate-200/80 bg-white p-4 dark:border-white/10 dark:bg-slate-900/60 md:m-6 md:mt-4"
      >
        <div
          class="mb-1 hidden items-center gap-2 border-b border-slate-200 px-3 py-2 text-xs font-semibold uppercase tracking-wider text-slate-400 dark:border-slate-700 xl:grid"
          style="grid-template-columns: minmax(0, 1fr) 140px 100px 100px 100px"
        >
          <span>{{ t('username') }}</span>
          <span>{{ t('date') }}</span>
          <span class="text-center">{{ t('files.name') }}</span>
          <span class="text-center">{{ t('size') }}</span>
          <span></span>
        </div>

        <div v-if="isLoading" class="space-y-1">
          <div
            v-for="n in 4"
            :key="n"
            class="h-12 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800"
          />
        </div>

        <!-- Rows: stacked cards on mobile (fixed columns would overflow a phone), grid on sm+ -->
        <div
          v-for="user in users"
          :key="user.id"
          class="group flex flex-col gap-1.5 rounded-lg px-3 py-3 transition-colors hover:bg-slate-50 dark:hover:bg-slate-800/50 xl:grid xl:items-center xl:gap-2 xl:py-2.5"
          style="grid-template-columns: minmax(0, 1fr) 140px 100px 100px 100px"
        >
          <div class="flex min-w-0 items-center gap-2">
            <span class="min-w-0 flex-1 truncate text-sm font-medium">{{ user.username }}</span>
            <!-- Actions stay reachable on touch: hover-only reveal never fires there -->
            <div class="flex shrink-0 items-center gap-1 xl:hidden">
              <button
                class="grid size-11 place-items-center rounded-md text-slate-400 hover:bg-slate-100 hover:text-primary-500 dark:hover:bg-slate-700"
                :title="t('reset_password')" :aria-label="t('reset_password')"
                @click="handleResetPassword(user)"
              >
                <RotateCcw :size="16" />
              </button>
              <button
                class="grid size-11 place-items-center rounded-md text-slate-400 hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-900/20"
                :title="t('delete')" :aria-label="t('delete')"
                @click="handleDelete(user)"
              >
                <Trash2 :size="16" />
              </button>
            </div>
          </div>
          <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-slate-500 xl:contents">
            <span class="xl:text-sm">{{ formatDate(user.created_at) }}</span>
            <span class="xl:text-center xl:text-sm">{{ user.file_count }} {{ t('items_suffix') }}</span>
            <span class="xl:text-center xl:text-sm">{{ formatBytes(user.total_size) }}</span>
          </div>
          <div
            class="hidden items-center gap-1 xl:flex"
          >
            <button
              class="grid size-11 place-items-center rounded-md text-slate-400 hover:bg-slate-100 hover:text-primary-500 dark:hover:bg-slate-700"
              :title="t('reset_password')" :aria-label="t('reset_password')"
              @click="handleResetPassword(user)"
            >
              <RotateCcw :size="14" />
            </button>
            <button
              class="grid size-11 place-items-center rounded-md text-slate-400 hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-900/20"
              :title="t('delete')" :aria-label="t('delete')"
              @click="handleDelete(user)"
            >
              <Trash2 :size="14" />
            </button>
          </div>
        </div>
      </div>

      <!-- Create user dialog -->
      <Teleport to="body">
        <div
          v-if="showCreateDialog"
          class="fixed inset-0 z-50 flex items-center justify-center bg-black/40"
          @click.self="showCreateDialog = false"
        >
          <div class="w-full max-w-sm rounded-2xl bg-white p-6 shadow-xl dark:bg-slate-800">
            <h2 class="mb-4 text-lg font-semibold">{{ t('create_account') }}</h2>

            <template v-if="!createResult">
              <div class="space-y-3">
                <input
                  v-model="newUsername"
                  :placeholder="t('username')"
                  class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
                />
                <input
                  v-model="newPassword"
                  type="password"
                  :placeholder="t('password') + ' (' + t('optional') + ')'"
                  class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
                  @keydown.enter="handleCreate"
                />
                <p v-if="createMut.isError.value" class="text-sm text-red-500">
                  {{ t('error.load_failed') }}
                </p>
              </div>
              <div class="mt-4 flex justify-end gap-2">
                <button
                  class="rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
                  @click="showCreateDialog = false"
                >
                  {{ t('cancel') }}
                </button>
                <button
                  class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
                  :disabled="!newUsername.trim() || createMut.isPending.value"
                  @click="handleCreate"
                >
                  {{ t('create_account') }}
                </button>
              </div>
            </template>

            <!-- Result: show temp password -->
            <template v-else>
              <div class="rounded-lg bg-green-50 p-4 dark:bg-green-900/20">
                <p class="text-sm font-medium text-green-700 dark:text-green-300">
                  {{ t('toast_account_created') }}
                </p>
                <p class="mt-2 text-xs text-slate-500">
                  {{ t('username') }}: {{ createResult.username }}
                </p>
                <div class="mt-1 flex items-center gap-2">
                  <code class="text-xs">{{ createResult.tempPassword }}</code>
                  <button
                    class="text-slate-400 hover:text-primary-500"
                    @click="copyText(createResult.tempPassword)"
                  >
                    <Check v-if="copied" :size="14" class="text-green-500" />
                    <Copy v-else :size="14" />
                  </button>
                </div>
                <p class="mt-2 text-xs text-amber-600">{{ t('toast_temp_password') }}</p>
              </div>
              <div class="mt-4 flex justify-end">
                <button
                  class="rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
                  @click="showCreateDialog = false"
                >
                  {{ t('close') }}
                </button>
              </div>
            </template>
          </div>
        </div>
      </Teleport>

      <!-- Reset password result dialog -->
      <Teleport to="body">
        <div
          v-if="resetResult"
          class="fixed inset-0 z-50 flex items-center justify-center bg-black/40"
          @click.self="resetResult = null"
        >
          <div class="w-full max-w-sm rounded-2xl bg-white p-6 shadow-xl dark:bg-slate-800">
            <h2 class="mb-4 text-lg font-semibold">{{ t('reset_password') }}</h2>
            <div class="rounded-lg bg-green-50 p-4 dark:bg-green-900/20">
              <p class="text-sm font-medium text-green-700 dark:text-green-300">
                {{ t('toast_pass_changed') }}
              </p>
              <p class="mt-2 text-xs text-slate-500">
                {{ t('username') }}: {{ resetResult.username }}
              </p>
              <div class="mt-1 flex items-center gap-2">
                <code class="text-xs">{{ resetResult.tempPassword }}</code>
                <button
                  class="text-slate-400 hover:text-primary-500"
                  @click="copyText(resetResult.tempPassword)"
                >
                  <Check v-if="copied" :size="14" class="text-green-500" />
                  <Copy v-else :size="14" />
                </button>
              </div>
              <p class="mt-2 text-xs text-amber-600">{{ t('toast_temp_password') }}</p>
            </div>
            <div class="mt-4 flex justify-end">
              <button
                class="rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
                @click="resetResult = null"
              >
                {{ t('close') }}
              </button>
            </div>
          </div>
        </div>
      </Teleport>

      <!-- Confirm dialogs -->
      <ConfirmActionDialog
        :open="showDeleteConfirm"
        :title="t('delete_confirm_title')"
        :message="t('delete_user_confirm_msg', { username: deleteTarget?.username ?? '' })"
        :confirm-label="t('delete')"
        variant="danger"
        @close="showDeleteConfirm = false"
        @confirm="confirmDelete"
      />
      <ConfirmActionDialog
        :open="showResetConfirm"
        :title="t('reset_password')" :aria-label="t('reset_password')"
        :message="t('reset_password_confirm_msg', { username: resetTarget?.username ?? '' })"
        :confirm-label="t('reset_password')"
        variant="warning"
        @close="showResetConfirm = false"
        @confirm="confirmResetPassword"
      />
    </template>
  </div>
</template>
