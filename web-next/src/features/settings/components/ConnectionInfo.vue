<script setup lang="ts">
/**
 * ConnectionInfo — hiển thị một cặp nhãn/giá trị có nút copy.
 * Dùng cho panel WebDAV / S3 / Upload API để người dùng biết phải nhập gì
 * vào client bên ngoài.
 */
import { ref } from 'vue'
import { Copy, Check } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    label: string
    value: string
    /** true nếu giá trị là bí mật -> hiện dạng che, có nút hiện. */
    secret?: boolean
    mono?: boolean
  }>(),
  { secret: false, mono: true },
)

const revealed = ref(!props.secret)
const copied = ref(false)

async function copy() {
  try {
    await navigator.clipboard.writeText(props.value)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    /* clipboard bị chặn -> người dùng tự bôi đen */
  }
}
</script>

<template>
  <div class="flex items-center justify-between gap-3 py-1.5">
    <span class="shrink-0 text-xs font-medium text-slate-500 dark:text-slate-400">
      {{ label }}
    </span>
    <div class="flex min-w-0 flex-1 items-center justify-end gap-1.5">
      <code
        class="min-w-0 truncate rounded bg-white px-2 py-1 text-xs dark:bg-slate-800"
        :class="mono ? 'font-mono' : ''"
      >
        {{ revealed ? value || '—' : '••••••••••••' }}
      </code>
      <button
        v-if="secret"
        class="shrink-0 rounded px-1.5 py-1 text-[11px] text-slate-500 hover:bg-white dark:hover:bg-slate-800"
        @click="revealed = !revealed"
      >
        {{ revealed ? 'Ẩn' : 'Hiện' }}
      </button>
      <button
        class="shrink-0 rounded p-1.5 text-slate-400 hover:bg-white hover:text-primary-600 dark:hover:bg-slate-800"
        :title="'Copy'"
        @click="copy"
      >
        <Check v-if="copied" :size="13" class="text-emerald-500" />
        <Copy v-else :size="13" />
      </button>
    </div>
  </div>
</template>
