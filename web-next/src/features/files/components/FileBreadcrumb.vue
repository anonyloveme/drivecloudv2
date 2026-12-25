<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight, Home } from '@lucide/vue'

const props = defineProps<{ currentPath: string }>()
const emit = defineEmits<{ navigate: [path: string] }>()
const { t } = useI18n()

interface Segment {
  name: string
  path: string
  isLast: boolean
}

const segments = computed<Segment[]>(() => {
  const p = props.currentPath
  if (p === '/' || p === '') return []

  const parts = p.split('/').filter(Boolean)
  return parts.map((name, i) => ({
    name,
    path: '/' + parts.slice(0, i + 1).join('/'),
    isLast: i === parts.length - 1,
  }))
})

const atRoot = computed(() => props.currentPath === '/' || props.currentPath === '')
</script>

<template>
  <nav class="flex min-w-0 max-w-full items-center gap-0.5 overflow-x-auto overscroll-x-contain text-sm" :aria-label="t('files.my_files')">
    <button
      class="flex shrink-0 max-sm:min-h-11 max-sm:min-w-11 items-center justify-center gap-1.5 rounded-lg px-2 py-1.5 font-bold transition-colors hover:bg-slate-100 dark:hover:bg-white/10"
      :aria-label="t('files.my_files')" :aria-current="atRoot ? 'page' : undefined"
      :class="atRoot ? 'text-slate-900 dark:text-white' : 'text-slate-500 dark:text-slate-400'"
      @click="emit('navigate', '/')"
    >
      <Home :size="15" />
      <span class="hidden sm:inline">{{ t('files.my_files') }}</span>
    </button>

    <template v-for="seg in segments" :key="seg.path">
      <ChevronRight :size="14" class="shrink-0 text-slate-300 dark:text-slate-600" />
      <button
        class="shrink-0 max-sm:min-h-11 max-w-[160px] truncate rounded-lg px-2 py-1.5 font-bold transition-colors hover:bg-slate-100 dark:hover:bg-white/10"
        :aria-current="seg.isLast ? 'page' : undefined"
        :class="seg.isLast ? 'text-slate-900 dark:text-white' : 'text-slate-500 dark:text-slate-400'"
        @click="emit('navigate', seg.path)"
      >
        {{ seg.name }}
      </button>
    </template>
  </nav>
</template>
