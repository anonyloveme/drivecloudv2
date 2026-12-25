<script setup lang="ts">
import FileActionModal from './FileActionModal.vue'
/**
 * RenameDialog — modal đổi tên file/folder.
 */
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { X, Pencil } from '@lucide/vue'

const props = defineProps<{
  open: boolean
  currentName: string
}>()

const emit = defineEmits<{
  close: []
  rename: [newName: string]
}>()

const { t } = useI18n()
const name = ref('')
const inputRef = ref<HTMLInputElement | null>(null)

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      name.value = props.currentName
      void nextTick(() => {
        if (props.open && inputRef.value) {
          inputRef.value.focus()
          // Chọn tên trước phần extension
          const dotIndex = props.currentName.lastIndexOf('.')
          if (dotIndex > 0) {
            inputRef.value.setSelectionRange(0, dotIndex)
          } else {
            inputRef.value.select()
          }
        }
      })
    }
  },
)

function submit() {
  const trimmed = name.value.trim()
  if (trimmed && trimmed !== props.currentName) {
    emit('rename', trimmed)
  }
}
</script>

<template>
  <FileActionModal :open="open" :title="t('rename_title')" @close="emit('close')">
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <Pencil :size="20" class="text-primary-500" />
            <h2 class="text-lg font-semibold">{{ t('rename_title') }}</h2>
          </div>
          <button
            :aria-label="t('close')" type="button" class="grid size-11 place-items-center rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            <X :size="18" />
          </button>
        </div>

        <input
          ref="inputRef" autofocus :aria-label="t('rename_title')"
          v-model="name"
          class="mb-4 w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none focus:ring-2 focus:ring-primary-500/20 dark:border-slate-600 dark:bg-slate-700 dark:text-white"
          @keydown.enter="submit"
        />

        <div class="flex justify-end gap-2">
          <button
            class="min-h-11 rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            {{ t('cancel') }}
          </button>
          <button
            :disabled="!name.trim() || name.trim() === currentName"
            class="min-h-11 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
            @click="submit"
          >
            {{ t('save') }}
          </button>
        </div>
  </FileActionModal>
</template>
