<script setup lang="ts">
/**
 * PasskeysSection — quản lý passkeys.
 */
import { useI18n } from 'vue-i18n'
import { Key, Trash2, Pencil, Plus, Loader2 } from '@lucide/vue'
import { ref } from 'vue'
import { useQueryClient } from '@tanstack/vue-query'
import { usePasskeysQuery, useDeletePasskey, useRenamePasskey, PASSKEYS_KEY } from '../composables/useSettings'
import ConfirmActionDialog from '@/shared/components/ConfirmActionDialog.vue'

const { t, locale } = useI18n()
const { data: passkeys, isLoading } = usePasskeysQuery()
const deleteMut = useDeletePasskey()
const renameMut = useRenamePasskey()
const queryClient = useQueryClient()

// ── Đăng ký passkey mới ──
const registering = ref(false)
const registerError = ref('')
const passkeySupported =
  typeof window !== 'undefined' && typeof window.PublicKeyCredential !== 'undefined'

const b64url = (buffer: ArrayBuffer): string =>
  btoa(String.fromCharCode(...new Uint8Array(buffer)))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=/g, '')

const b64urlToBuffer = (s: string): ArrayBuffer => {
  const bin = atob(s.replace(/-/g, '+').replace(/_/g, '/'))
  const arr = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i)
  return arr.buffer
}

async function registerPasskey() {
  registerError.value = ''
  registering.value = true
  try {
    const beginResp = await fetch('/api/passkey/register/begin')
    const options = await beginResp.json()
    if (options.error) throw new Error(options.error)

    const pk = options.publicKey
    pk.challenge = b64urlToBuffer(pk.challenge)
    pk.user.id = b64urlToBuffer(pk.user.id)
    if (Array.isArray(pk.excludeCredentials)) {
      pk.excludeCredentials = pk.excludeCredentials.map((c: Record<string, unknown>) => ({
        ...c,
        id: b64urlToBuffer(c.id as string),
      }))
    }

    const credential = (await navigator.credentials.create({
      publicKey: pk as PublicKeyCredentialCreationOptions,
    })) as PublicKeyCredential | null
    if (!credential) throw new Error(t('passkey_error'))

    const resp = credential.response as AuthenticatorAttestationResponse
    const csrf = document.cookie
      .split('; ')
      .find((c) => c.startsWith('csrf_token='))
      ?.split('=')[1]
    const name = t('passkey_default_name', { id: (passkeys.value?.length ?? 0) + 1 })

    const finishResp = await fetch(
      '/api/passkey/register/finish?name=' + encodeURIComponent(name),
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf ?? '' },
        body: JSON.stringify({
          id: credential.id,
          rawId: b64url(credential.rawId),
          type: credential.type,
          response: {
            attestationObject: b64url(resp.attestationObject),
            clientDataJSON: b64url(resp.clientDataJSON),
            transports: resp.getTransports ? resp.getTransports() : [],
          },
        }),
      },
    )
    const result = await finishResp.json()
    if (result.status !== 'success') throw new Error(result.error || 'register_failed')
    await queryClient.invalidateQueries({ queryKey: PASSKEYS_KEY })
  } catch (e: unknown) {
    const err = e as { name?: string; message?: string }
    if (err.name !== 'NotAllowedError' && err.name !== 'AbortError') {
      registerError.value = err.message ?? 'register_failed'
    }
  } finally {
    registering.value = false
  }
}

const showDeleteConfirm = ref(false)
const deleteTarget = ref<number | null>(null)
const editingId = ref<number | null>(null)
const editName = ref('')

function handleDelete(id: number) {
  deleteTarget.value = id
  showDeleteConfirm.value = true
}

function confirmDelete() {
  if (deleteTarget.value === null) return
  deleteMut.mutate(deleteTarget.value, {
    onSuccess: () => {
      showDeleteConfirm.value = false
      deleteTarget.value = null
    },
  })
}

function startRename(id: number, currentName: string | null) {
  editingId.value = id
  editName.value = currentName ?? ''
}

function submitRename() {
  if (editingId.value === null || !editName.value.trim()) return
  renameMut.mutate(
    { id: editingId.value, name: editName.value.trim() },
    { onSuccess: () => (editingId.value = null) },
  )
}
</script>

<template>
  <div>
    <h3 class="mb-4 text-lg font-semibold">{{ t('passkeys') }}</h3>
    <p class="mb-3 text-sm text-slate-500">{{ t('passkey_desc') }}</p>

    <!-- Đăng ký passkey mới -->
    <div class="mb-5 flex flex-wrap items-center gap-3">
      <button
        v-if="passkeySupported"
        class="flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="registering"
        @click="registerPasskey"
      >
        <Loader2 v-if="registering" :size="15" class="animate-spin" />
        <Plus v-else :size="15" />
        {{ registering ? t('loading') : t('passkey_add') }}
      </button>
      <p v-else class="text-sm text-amber-600">{{ t('passkey_unsupported') }}</p>
      <p v-if="registerError" class="text-sm text-red-600">{{ registerError }}</p>
    </div>

    <div v-if="isLoading" class="space-y-2">
      <div
        v-for="n in 2"
        :key="n"
        class="h-14 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800"
      />
    </div>

    <div
      v-else-if="!passkeys || passkeys.length === 0"
      class="rounded-lg border border-dashed border-slate-300 p-6 text-center dark:border-slate-700"
    >
      <Key :size="32" class="mx-auto text-slate-300 dark:text-slate-600" />
      <p class="mt-2 text-sm text-slate-400">{{ t('no_passkeys') }}</p>
    </div>

    <div v-else class="w-full min-w-0 space-y-2">
      <div
        v-for="pk in passkeys"
        :key="pk.id"
        class="flex items-center justify-between rounded-lg border border-slate-200 px-4 py-3 dark:border-slate-700"
      >
        <div class="flex items-center gap-3">
          <Key :size="16" class="text-slate-400" />
          <div v-if="editingId === pk.id" class="flex items-center gap-2">
            <input
              v-model="editName"
              class="rounded border border-slate-300 px-2 py-1 text-sm dark:border-slate-600 dark:bg-slate-700"
              @keydown.enter="submitRename"
              @keydown.escape="editingId = null"
            />
            <button class="text-xs text-primary-600" @click="submitRename">{{ t('save') }}</button>
          </div>
          <div v-else>
            <p class="text-sm font-medium">
              {{ pk.name ?? t('passkey_default_name', { id: pk.id }) }}
            </p>
            <p class="text-xs text-slate-400">{{ new Date(pk.created_at).toLocaleDateString(locale) }}</p>
          </div>
        </div>
        <div v-if="editingId !== pk.id" class="flex items-center gap-1">
          <button
            class="rounded-md p-1.5 text-slate-400 hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-700"
            @click="startRename(pk.id, pk.name)"
          >
            <Pencil :size="14" />
          </button>
          <button
            class="rounded-md p-1.5 text-slate-400 hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-900/20"
            @click="handleDelete(pk.id)"
          >
            <Trash2 :size="14" />
          </button>
        </div>
      </div>
    </div>

    <ConfirmActionDialog
      :open="showDeleteConfirm"
      :title="t('passkey_deleted')"
      :message="t('delete_confirm_msg')"
      :confirm-label="t('delete')"
      variant="danger"
      @close="showDeleteConfirm = false"
      @confirm="confirmDelete"
    />
  </div>
</template>
