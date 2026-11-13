<script setup lang="ts">
import { computed } from 'vue'
import { Sparkles, type LucideIcon } from '@lucide/vue'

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

const tones: Record<Tone, string> = {
  indigo: 'from-indigo-600 via-violet-600 to-fuchsia-600 shadow-indigo-500/25',
  violet: 'from-violet-600 via-purple-600 to-indigo-600 shadow-violet-500/25',
  emerald: 'from-emerald-500 via-teal-600 to-cyan-600 shadow-emerald-500/25',
  amber: 'from-amber-500 via-orange-500 to-rose-500 shadow-amber-500/25',
  rose: 'from-rose-500 via-pink-600 to-fuchsia-600 shadow-rose-500/25',
  sky: 'from-sky-500 via-blue-600 to-indigo-600 shadow-sky-500/25',
  slate: 'from-slate-800 via-indigo-900 to-slate-900 shadow-slate-900/30',
}

const gradient = computed(() => tones[props.tone])
</script>

<template>
  <section
    class="relative overflow-hidden rounded-3xl bg-linear-to-br text-white"
    :class="[gradient, compact ? 'p-5 md:p-6' : 'p-6 md:p-8', 'shadow-2xl']"
  >
    <!-- decorative layers -->
    <div class="pointer-events-none absolute inset-0 hero-dots opacity-40" />
    <div
      class="pointer-events-none absolute -right-16 -top-24 h-64 w-64 rounded-full border border-white/15 bg-white/10 blur-2xl"
    />
    <div
      class="pointer-events-none absolute -bottom-28 right-24 h-56 w-56 rounded-full border border-white/10 bg-white/5"
    />
    <div class="pointer-events-none absolute -left-10 bottom-0 h-32 w-32 rounded-full bg-white/10 blur-3xl" />

    <div
      class="relative flex flex-col gap-5 md:flex-row md:items-center md:justify-between"
    >
      <div class="flex min-w-0 items-start gap-4">
        <div
          v-if="icon"
          class="flex h-12 w-12 shrink-0 items-center justify-center rounded-2xl border border-white/25 bg-white/15 shadow-inner backdrop-blur-md md:h-14 md:w-14"
        >
          <component :is="icon" :size="26" :stroke-width="2" />
        </div>
        <div class="min-w-0">
          <p
            v-if="eyebrow"
            class="mb-1 flex items-center gap-1.5 text-[11px] font-extrabold uppercase tracking-[0.2em] text-white/60"
          >
            <Sparkles :size="12" />
            {{ eyebrow }}
          </p>
          <h1
            class="truncate text-2xl font-extrabold tracking-tight md:text-[28px]"
            :class="compact ? 'md:text-2xl' : ''"
          >
            {{ title }}
          </h1>
          <p v-if="subtitle" class="mt-1 max-w-2xl text-sm font-medium text-white/75">
            {{ subtitle }}
          </p>
          <div v-if="$slots.stats" class="mt-3 flex flex-wrap items-center gap-2">
            <slot name="stats" />
          </div>
        </div>
      </div>

      <div v-if="$slots.actions" class="flex flex-wrap items-center gap-2">
        <slot name="actions" />
      </div>
    </div>
  </section>
</template>
