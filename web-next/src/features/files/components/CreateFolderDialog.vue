<script setup lang="ts">
import FileActionModal from './FileActionModal.vue'
/**
 * CreateFolderDialog — modal tạo folder mới.
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { X, FolderPlus } from '@lucide/vue'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{
  close: []
  create: [name: string]
}>()

const { t } = useI18n()
const name = ref('')


watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      name.value = ''
    }
  },
)

function submit() {
  const trimmed = name.value.trim()
  if (trimmed) {
    emit('create', trimmed)
  }
}
</script>

<template>
  <FileActionModal :open="open" :title="t('files.create_folder')" @close="emit('close')">
        <!-- Header -->
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <FolderPlus :size="20" class="text-primary-500" />
            <h2 class="text-lg font-semibold">{{ t('files.create_folder') }}</h2>
          </div>
          <button
            :aria-label="t('close')" type="button" class="grid size-11 place-items-center rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            <X :size="18" />
          </button>
        </div>

        <!-- Input -->
        <input
          autofocus :aria-label="t('files.folder_name_placeholder')"
          v-model="name"
          :placeholder="t('files.folder_name_placeholder')"
          class="mb-4 w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none focus:ring-2 focus:ring-primary-500/20 dark:border-slate-600 dark:bg-slate-700 dark:text-white"
          @keydown.enter="submit"
        />

        <!-- Actions -->
        <div class="flex justify-end gap-2">
          <button
            class="min-h-11 rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            {{ t('cancel') }}
          </button>
          <button
            :disabled="!name.trim()"
            class="min-h-11 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
            @click="submit"
          >
            {{ t('files.create') }}
          </button>
        </div>
  </FileActionModal>
</template>
