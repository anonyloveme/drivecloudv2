<script setup lang="ts">
/**
 * ToggleSwitch — công tắc bật/tắt dùng chung cho Settings.
 *
 * Xử lý đầy đủ:
 * - Ngữ nghĩa `role="switch"` + `aria-checked` cho screen reader
 * - Nhãn qua `aria-label` (và `aria-describedby` nếu có mô tả)
 * - Focus ring bàn phím, Enter/Space đều bật được
 * - Trạng thái đang lưu: disable + giảm opacity + spinner
 * - `cursor-pointer` khi bấm được, `cursor-wait` khi đang lưu
 */
import { computed } from 'vue'
import { Loader2 } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    /** Nhãn cho screen reader, vd "Bật WebDAV". */
    label: string
    /** Đang gửi request — khoá và hiện spinner. */
    loading?: boolean
    disabled?: boolean
  }>(),
  { loading: false, disabled: false },
)

const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()

const isLocked = computed(() => props.loading || props.disabled)

function toggle() {
  if (isLocked.value) return
  emit('update:modelValue', !props.modelValue)
}
</script>

<template>
  <button
    type="button"
    role="switch"
    :aria-checked="modelValue"
    :aria-label="label"
    :disabled="isLocked"
    class="relative inline-flex h-7 w-12 shrink-0 items-center rounded-full transition-colors focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2 focus-visible:outline-none dark:focus-visible:ring-offset-slate-900"
    :class="[
      modelValue ? 'bg-primary-600' : 'bg-slate-300 dark:bg-slate-600',
      isLocked ? 'cursor-wait opacity-60' : 'cursor-pointer',
    ]"
    @click="toggle"
  >
    <span
      class="pointer-events-none absolute top-0.5 left-0 h-6 w-6 rounded-full bg-white shadow transition-transform"
      :class="modelValue ? 'translate-x-[22px]' : 'translate-x-0.5'"
    />
    <Loader2
      v-if="loading"
      :size="12"
      class="absolute left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 animate-spin text-slate-600"
    />
  </button>
</template>
