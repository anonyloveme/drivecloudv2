<script setup lang="ts">
/**
 * RenameDialog — modal đổi tên file/folder.
 */
import { ref, watch } from 'vue'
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
      setTimeout(() => {
        if (inputRef.value) {
          inputRef.value.focus()
          // Chọn tên trước phần extension
          const dotIndex = props.currentName.lastIndexOf('.')
          if (dotIndex > 0) {
            inputRef.value.setSelectionRange(0, dotIndex)
          } else {
            inputRef.value.select()
          }
        }
      }, 100)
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
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/40"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-sm rounded-2xl bg-white p-6 shadow-xl dark:bg-slate-800">
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <Pencil :size="20" class="text-primary-500" />
            <h2 class="text-lg font-semibold">{{ t('rename_title') }}</h2>
          </div>
          <button
            class="rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            <X :size="18" />
          </button>
        </div>

        <input
          ref="inputRef"
          v-model="name"
          class="mb-4 w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none focus:ring-2 focus:ring-primary-500/20 dark:border-slate-600 dark:bg-slate-700 dark:text-white"
          @keydown.enter="submit"
        />

        <div class="flex justify-end gap-2">
          <button
            class="rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            {{ t('cancel') }}
          </button>
          <button
            :disabled="!name.trim() || name.trim() === currentName"
            class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
            @click="submit"
          >
            {{ t('save') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
