<script setup lang="ts">
import { computed } from 'vue'
import {
  Folder,
  Image,
  Film,
  Music,
  FileText,
  FileArchive,
  FileCode2,
  FileSpreadsheet,
  BookOpen,
  BookImage,
  FileQuestion,
  File,
  type LucideIcon,
} from '@lucide/vue'
import { kindOf, type FileKind } from '@/shared/utils/fileKind'

const props = withDefaults(
  defineProps<{
    mime?: string | null
    filename?: string
    folder?: boolean
    size?: 'xs' | 'sm' | 'md' | 'lg' | 'xl'
    flat?: boolean
  }>(),
  { mime: null, filename: '', folder: false, size: 'sm', flat: false },
)

const iconMap: Record<FileKind, LucideIcon> = {
  folder: Folder,
  image: Image,
  video: Film,
  audio: Music,
  pdf: FileText,
  epub: BookOpen,
  comic: BookImage,
  archive: FileArchive,
  code: FileCode2,
  sheet: FileSpreadsheet,
  doc: FileText,
  text: File,
  other: FileQuestion,
}

const toneMap: Record<FileKind, string> = {
  folder: 'bg-amber-100 text-amber-600 dark:bg-amber-400/15 dark:text-amber-300',
  image: 'bg-emerald-100 text-emerald-600 dark:bg-emerald-400/15 dark:text-emerald-300',
  video: 'bg-rose-100 text-rose-600 dark:bg-rose-400/15 dark:text-rose-300',
  audio: 'bg-violet-100 text-violet-600 dark:bg-violet-400/15 dark:text-violet-300',
  pdf: 'bg-red-100 text-red-600 dark:bg-red-400/15 dark:text-red-300',
  epub: 'bg-teal-100 text-teal-600 dark:bg-teal-400/15 dark:text-teal-300',
  comic: 'bg-fuchsia-100 text-fuchsia-600 dark:bg-fuchsia-400/15 dark:text-fuchsia-300',
  archive: 'bg-orange-100 text-orange-600 dark:bg-orange-400/15 dark:text-orange-300',
  code: 'bg-sky-100 text-sky-600 dark:bg-sky-400/15 dark:text-sky-300',
  sheet: 'bg-lime-100 text-lime-700 dark:bg-lime-400/15 dark:text-lime-300',
  doc: 'bg-blue-100 text-blue-600 dark:bg-blue-400/15 dark:text-blue-300',
  text: 'bg-slate-100 text-slate-500 dark:bg-white/10 dark:text-slate-300',
  other: 'bg-slate-100 text-slate-500 dark:bg-white/10 dark:text-slate-300',
}

const boxMap = {
  xs: 'h-8 w-8 rounded-lg',
  sm: 'h-9 w-9 rounded-xl',
  md: 'h-11 w-11 rounded-xl',
  lg: 'h-14 w-14 rounded-2xl',
  xl: 'h-16 w-16 rounded-2xl',
}

const iconSize = { xs: 15, sm: 17, md: 20, lg: 26, xl: 30 }

const kind = computed(() => kindOf(props.mime, props.filename, props.folder))
const icon = computed(() => iconMap[kind.value])
const tone = computed(() => toneMap[kind.value])
const box = computed(() => boxMap[props.size])
</script>

<template>
  <span
    class="inline-flex shrink-0 items-center justify-center ring-1 ring-inset ring-black/5 dark:ring-white/10"
    :class="[box, flat ? 'bg-transparent' : tone]"
  >
    <component :is="icon" :size="iconSize[size]" :stroke-width="1.9" />
  </span>
</template>
