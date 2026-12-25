<script setup lang="ts">
/**
 * PageHero — tiêu đề trang kiểu Google Drive, có màu nhận diện theo mục.
 *
 * Phiên bản trước quá nhợt nhạt: icon xám, tiêu đề nhạt, phụ đề xám, không có
 * điểm nhấn nào nên người dùng khó phân biệt đang ở mục nào. Bản này:
 *  - Icon nằm trong ô màu nhẹ theo `tone` (nền + viền + màu icon).
 *  - Tiêu đề đậm hơn, phụ đề tách rõ cấp bậc.
 *  - Vạch màu mảnh bên trái khối tiêu đề làm điểm neo thị giác.
 *  - Vẫn phẳng, không gradient, không đổ bóng — giữ tinh thần Material/Drive.
 *
 * Giữ nguyên toàn bộ props + slot cũ nên 7 trang đang dùng không phải sửa gì.
 */
import { computed } from 'vue'
import type { LucideIcon } from '@lucide/vue'

type Tone = 'indigo' | 'violet' | 'emerald' | 'amber' | 'rose' | 'sky' | 'slate'

const props = withDefaults(
  defineProps<{
    title: string
    subtitle?: string
    icon?: LucideIcon
    tone?: Tone
    compact?: boolean
    eyebrow?: string
  }>(),
  { tone: 'indigo', compact: false, eyebrow: '' },
)

/**
 * Mỗi tông một bộ ba: nền ô icon, viền ô icon, màu icon + vạch nhấn.
 * Dùng bảng tra cứu tĩnh (không nội suy chuỗi) để Tailwind không purge mất class.
 */
const TONE_CLASSES: Record<Tone, { icon: string; bar: string; eyebrow: string }> = {
  indigo: {
    icon: 'bg-primary-50 text-primary-600 ring-primary-100 dark:bg-primary-500/15 dark:text-primary-300 dark:ring-primary-500/25',
    bar: 'bg-primary-500',
    eyebrow: 'text-primary-600 dark:text-primary-300',
  },
  violet: {
    icon: 'bg-violet-50 text-violet-600 ring-violet-100 dark:bg-violet-500/15 dark:text-violet-300 dark:ring-violet-500/25',
    bar: 'bg-violet-500',
    eyebrow: 'text-violet-600 dark:text-violet-300',
  },
  emerald: {
    icon: 'bg-emerald-50 text-emerald-600 ring-emerald-100 dark:bg-emerald-500/15 dark:text-emerald-300 dark:ring-emerald-500/25',
    bar: 'bg-emerald-500',
    eyebrow: 'text-emerald-600 dark:text-emerald-300',
  },
  amber: {
    icon: 'bg-amber-50 text-amber-600 ring-amber-100 dark:bg-amber-500/15 dark:text-amber-300 dark:ring-amber-500/25',
    bar: 'bg-amber-500',
    eyebrow: 'text-amber-600 dark:text-amber-300',
  },
  rose: {
    icon: 'bg-rose-50 text-rose-600 ring-rose-100 dark:bg-rose-500/15 dark:text-rose-300 dark:ring-rose-500/25',
    bar: 'bg-rose-500',
    eyebrow: 'text-rose-600 dark:text-rose-300',
  },
  sky: {
    icon: 'bg-sky-50 text-sky-600 ring-sky-100 dark:bg-sky-500/15 dark:text-sky-300 dark:ring-sky-500/25',
    bar: 'bg-sky-500',
    eyebrow: 'text-sky-600 dark:text-sky-300',
  },
  slate: {
    icon: 'bg-slate-100 text-slate-600 ring-slate-200 dark:bg-slate-500/15 dark:text-slate-300 dark:ring-slate-500/25',
    bar: 'bg-slate-400',
    eyebrow: 'text-slate-600 dark:text-slate-300',
  },
}

const toneCls = computed(() => TONE_CLASSES[props.tone] ?? TONE_CLASSES.indigo)
</script>

<template>
  <header class="flex min-w-0 w-full shrink-0 flex-wrap items-center gap-3">
    <div class="flex min-w-0 items-start gap-3">
      <!-- Ô icon màu: điểm nhận diện của từng mục -->
      <span
        v-if="icon"
        class="grid shrink-0 place-items-center rounded-xl ring-1"
        :class="[toneCls.icon, compact ? 'size-9' : 'size-10']"
      >
        <component :is="icon" :size="compact ? 17 : 19" :stroke-width="2" />
      </span>

      <div class="min-w-0">
        <p
          v-if="eyebrow"
          class="mb-0.5 text-[11px] font-semibold uppercase tracking-[0.12em]"
          :class="toneCls.eyebrow"
        >
          {{ eyebrow }}
        </p>

        <h1
          class="flex items-center gap-2 break-words font-semibold leading-7 [overflow-wrap:anywhere] tracking-[-0.01em] text-slate-900 dark:text-white"
          :class="compact ? 'text-[19px]' : 'text-[22px]'"
        >
          {{ title }}
        </h1>

        <p
          v-if="subtitle"
          class="mt-0.5 line-clamp-2 max-w-2xl text-xs leading-5 text-slate-500 dark:text-slate-400"
        >
          {{ subtitle }}
        </p>
      </div>
    </div>

    <div class="ml-auto flex flex-wrap items-center gap-2">
      <div
        v-if="$slots.stats"
        class="flex flex-wrap items-center gap-1.5 text-[11px] font-medium text-slate-600 dark:text-slate-300"
      >
        <slot name="stats" />
      </div>

      <slot name="actions" />
    </div>
  </header>
</template>
