<script setup lang="ts">
/**
 * ConfirmDeleteDialog — modal xác nhận xóa file(s).
 */
import { useI18n } from 'vue-i18n'
import { X, AlertTriangle } from '@lucide/vue'

defineProps<{
  open: boolean
  itemName: string
  itemCount: number
}>()

const emit = defineEmits<{
  close: []
  confirm: []
}>()

const { t } = useI18n()
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/40"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-sm rounded-2xl bg-white p-6 shadow-xl dark:bg-slate-800">
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <AlertTriangle :size="20" class="text-red-500" />
            <h2 class="text-lg font-semibold">{{ t('delete_confirm_title') }}</h2>
          </div>
          <button
            class="rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            <X :size="18" />
          </button>
        </div>

        <p class="mb-6 text-sm text-slate-600 dark:text-slate-300">
          <template v-if="itemCount === 1">
            {{ t('delete_confirm_msg') }}
          </template>
          <template v-else>
            {{ t('delete_batch_msg', { n: itemCount }) }}
          </template>
        </p>

        <div class="flex justify-end gap-2">
          <button
            class="rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            {{ t('cancel') }}
          </button>
          <button
            class="rounded-lg bg-red-600 px-4 py-2 text-sm font-semibold text-white hover:bg-red-700"
            @click="emit('confirm')"
          >
            {{ t('delete') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
