<script setup lang="ts">
import FileActionModal from './FileActionModal.vue'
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
  <FileActionModal :open="open" :title="t('delete_confirm_title')" @close="emit('close')">
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <AlertTriangle :size="20" class="text-red-500" />
            <h2 class="text-lg font-semibold">{{ t('delete_confirm_title') }}</h2>
          </div>
          <button
            :aria-label="t('close')" type="button" class="grid size-11 place-items-center rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-700"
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
            autofocus class="min-h-11 rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            {{ t('cancel') }}
          </button>
          <button
            class="min-h-11 rounded-lg bg-red-600 px-4 py-2 text-sm font-semibold text-white hover:bg-red-700"
            @click="emit('confirm')"
          >
            {{ t('delete') }}
          </button>
        </div>
  </FileActionModal>
</template>
