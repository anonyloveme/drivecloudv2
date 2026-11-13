<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { Cloud, Monitor, Moon, Sun } from '@lucide/vue'
import { useTheme } from '@/shared/composables/useTheme'

defineProps<{
  title: string
  subtitle?: string
  wide?: boolean
}>()

const { mode, isDark, cycle } = useTheme()

const ThemeIcon = computed(() => (mode.value === 'system' ? Monitor : isDark.value ? Moon : Sun))
</script>

<template>
  <div
    class="app-bg relative flex min-h-screen flex-col overflow-hidden bg-[#f3f4fb] dark:bg-[#070b17]"
  >
    <div
      class="pointer-events-none absolute -left-24 -top-24 h-72 w-72 rounded-full bg-indigo-400/20 blur-3xl"
    />
    <div
      class="pointer-events-none absolute -right-24 top-1/3 h-80 w-80 rounded-full bg-violet-400/15 blur-3xl"
    />

    <div class="relative flex flex-1 items-center justify-center px-4 py-10">
      <div class="w-full" :class="wide ? 'max-w-2xl' : 'max-w-md'">
        <div class="mb-6 flex items-center justify-between">
          <RouterLink to="/" class="flex items-center gap-3">
            <div
              class="flex h-11 w-11 items-center justify-center rounded-2xl bg-linear-to-br from-indigo-400 via-indigo-500 to-violet-600 shadow-lg shadow-indigo-900/30"
            >
              <Cloud :size="21" class="text-white" :stroke-width="2.2" />
            </div>
            <div>
              <p class="flex items-center gap-2 text-base font-extrabold tracking-tight">
                Drive OS
                <span class="rounded-md bg-indigo-100 px-1.5 py-0.5 text-[10px] font-extrabold text-indigo-700 dark:bg-indigo-500/20 dark:text-indigo-300">
                  V2
                </span>
              </p>
              <p class="text-[11px] font-bold text-slate-400">Telegram Cloud Storage</p>
            </div>
          </RouterLink>

          <button
            type="button"
            class="icon-btn border border-slate-200/70 bg-white/70 backdrop-blur dark:border-white/10 dark:bg-white/5"
            aria-label="Toggle theme"
            @click="cycle"
          >
            <component :is="ThemeIcon" :size="17" />
          </button>
        </div>

        <div class="app-card animate-fade-up overflow-hidden">
          <div class="border-b border-slate-100 px-6 py-5 dark:border-white/10">
            <h1 class="text-xl font-extrabold tracking-tight text-slate-900 dark:text-white">
              {{ title }}
            </h1>
            <p v-if="subtitle" class="mt-1 text-sm font-medium text-slate-500 dark:text-slate-400">
              {{ subtitle }}
            </p>
          </div>
          <div class="p-6">
            <slot />
          </div>
        </div>

        <div v-if="$slots.footer" class="mt-5 text-center text-xs font-medium text-slate-500 dark:text-slate-400">
          <slot name="footer" />
        </div>
      </div>
    </div>
  </div>
</template>
