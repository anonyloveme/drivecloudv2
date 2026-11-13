<script setup lang="ts">
/**
 * BackupSection — Backup & Restore (admin only).
 */
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { HardDrive, Upload, RotateCcw } from '@lucide/vue'
import {
  useBackupStatusQuery,
  useStartBackup,
  useToggleBackup,
  useRestoreBackup,
} from '../composables/useSettings'
import ConfirmActionDialog from '@/shared/components/ConfirmActionDialog.vue'
import ToggleSwitch from './ToggleSwitch.vue'

const { t } = useI18n()
const { data: backupInfo, isLoading } = useBackupStatusQuery()
const startBackupMut = useStartBackup()
const toggleBackupMut = useToggleBackup()
const restoreMut = useRestoreBackup()

const showRestoreConfirm = ref(false)
const restoreFile = ref<File | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)

const lastBackup = computed(() => {
  const info = backupInfo?.value as Record<string, unknown> | undefined
  return (info?.last_backup as string) ?? t('never')
})

const backupEnabled = computed(() => {
  const info = backupInfo?.value as Record<string, unknown> | undefined
  return (info?.enabled as boolean) ?? false
})

function handleStartBackup() {
  startBackupMut.mutate()
}

function handleToggleBackup() {
  toggleBackupMut.mutate(!backupEnabled.value)
}

function openRestorePicker() {
  fileInputRef.value?.click()
}

function onRestoreFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  if (!input.files?.length) return
  restoreFile.value = input.files[0]!
  showRestoreConfirm.value = true
  input.value = ''
}

function confirmRestore() {
  if (!restoreFile.value) return
  restoreMut.mutate(restoreFile.value, {
    onSuccess: () => {
      showRestoreConfirm.value = false
      restoreFile.value = null
    },
  })
}
</script>

<template>
  <div>
    <h3 class="mb-4 text-lg font-semibold">{{ t('backup_and_security') }}</h3>

    <div v-if="isLoading" class="h-20 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800" />

    <div v-else class="space-y-6">
      <!-- Backup status -->
      <div class="rounded-lg border border-slate-200 p-4 dark:border-slate-700">
        <div class="flex items-center justify-between">
          <div class="flex items-center gap-3">
            <HardDrive :size="20" class="text-slate-400" />
            <div>
              <p class="text-sm font-medium">{{ t('backup_status') }}</p>
              <p class="text-xs text-slate-400">{{ t('last_backup') }}: {{ lastBackup }}</p>
            </div>
          </div>
          <button
            class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
            :disabled="startBackupMut.isPending.value"
            @click="handleStartBackup"
          >
            {{ t('start_backup_now') }}
          </button>
        </div>
      </div>

      <!-- Auto backup toggle -->
      <div
        class="flex items-center justify-between rounded-lg border border-slate-200 p-4 dark:border-slate-700"
      >
        <div>
          <p class="text-sm font-medium">{{ t('backup_and_security') }}</p>
          <p class="text-xs text-slate-400">{{ t('backup_desc_tg') }}</p>
        </div>
        <ToggleSwitch
          :model-value="backupEnabled"
          :label="t('settings.toggle_label', { name: t('backup_and_security') })"
          @update:model-value="handleToggleBackup"
        />
      </div>

      <!-- Restore -->
      <div class="rounded-lg border border-red-200 p-4 dark:border-red-900/30">
        <div class="flex items-center justify-between">
          <div class="flex items-center gap-3">
            <RotateCcw :size="20" class="text-red-500" />
            <div>
              <p class="text-sm font-medium text-red-600 dark:text-red-400">
                {{ t('restore_backup') }}
              </p>
              <p class="text-xs text-slate-400">{{ t('restore_desc') }}</p>
            </div>
          </div>
          <button
            class="rounded-lg border border-red-300 px-4 py-2 text-sm font-medium text-red-600 hover:bg-red-50 dark:border-red-700 dark:text-red-400 dark:hover:bg-red-900/20"
            @click="openRestorePicker"
          >
            <Upload :size="14" class="mr-1 inline" />
            {{ t('restore_backup') }}
          </button>
        </div>
      </div>
    </div>

    <input
      ref="fileInputRef"
      type="file"
      accept=".zip,.db,.sqlite"
      class="hidden"
      @change="onRestoreFileChange"
    />

    <ConfirmActionDialog
      :open="showRestoreConfirm"
      :title="t('restore_confirm_title')"
      :message="t('restore_confirm_msg')"
      :confirm-label="t('restore_backup')"
      variant="danger"
      @close="showRestoreConfirm = false"
      @confirm="confirmRestore"
    />
  </div>
</template>
