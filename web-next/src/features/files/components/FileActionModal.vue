<script setup lang="ts">
import { ref, watch } from 'vue'
const props = defineProps<{ open: boolean; title: string }>()
const emit = defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement | null>(null)
watch([() => props.open, dialog], ([open, el]) => {
  if (!el) return
  if (open && !el.open) el.showModal()
  if (!open && el.open) el.close()
}, { flush: 'post', immediate: true })
function backdrop(event: MouseEvent) {
  const el = dialog.value
  if (!el || event.target !== el) return
  const r = el.getBoundingClientRect()
  if (event.clientX < r.left || event.clientX > r.right || event.clientY < r.top || event.clientY > r.bottom) emit('close')
}
</script>
<template>
  <Teleport to="body">
    <dialog ref="dialog" :aria-label="title" class="m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%_-_2rem)] max-w-sm overflow-y-auto rounded-2xl border-0 bg-white p-6 text-slate-900 shadow-xl backdrop:bg-black/40 dark:bg-slate-800 dark:text-white" @cancel.prevent="emit('close')" @click="backdrop">
      <slot />
    </dialog>
  </Teleport>
</template>
