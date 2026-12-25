<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowRight, FileCode, FileArchive, FileSpreadsheet, FileText, Image, Wrench } from '@lucide/vue'
import PageHero from '@/shared/components/PageHero.vue'

const { t } = useI18n()
const router = useRouter()
const tools = [
  { name: 'base64', label: 'base64', icon: FileCode, color: 'bg-violet-50 text-violet-700 dark:bg-violet-500/15 dark:text-violet-300' },
  { name: 'image-studio', label: 'image', icon: Image, color: 'bg-sky-50 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300' },
  { name: 'pdf-tools', label: 'pdf', icon: FileText, color: 'bg-rose-50 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300' },
  { name: 'excel-print', label: 'excel', icon: FileSpreadsheet, color: 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300' },
  { name: 'zip-tools', label: 'zip', icon: FileArchive, color: 'bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300' },
]
// Only show implemented, mounted routes. Direct links stay bookmarkable.
const available = computed(() => tools.filter(tool => router.hasRoute(tool.name)))
</script>

<template>
  <div class="h-full min-w-0 overflow-y-auto">
    <div class="workspace-fluid flex min-w-0 flex-col gap-5 px-3 py-4 md:p-6">
      <PageHero :title="t('tools_hub.title')" :subtitle="t('tools_hub.subtitle')" :icon="Wrench" tone="indigo" />
      <ul class="tools-grid list-none p-0">
        <li v-for="tool in available" :key="tool.name" class="min-w-0">
          <RouterLink
            :to="{ name: tool.name }"
            class="group flex h-full min-h-44 min-w-0 flex-col items-start gap-3 rounded-2xl border border-slate-200 bg-white p-4 text-start shadow-sm transition hover:border-primary-300 hover:shadow-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500 dark:border-white/10 dark:bg-slate-800/70 dark:hover:border-primary-500/70 md:p-5"
          >
            <span class="grid size-12 shrink-0 place-items-center rounded-xl" :class="tool.color">
              <component :is="tool.icon" :size="24" aria-hidden="true"/>
            </span>
            <h2 class="text-lg font-semibold leading-6 text-slate-900 dark:text-white">{{ t('tools_hub.' + tool.label + '_title') }}</h2>
            <p class="break-words text-sm leading-6 text-slate-600 dark:text-slate-300">{{ t('tools_hub.' + tool.label + '_description') }}</p>
            <span class="mt-auto inline-flex min-h-11 items-center gap-2 text-sm font-semibold text-primary-700 group-hover:text-primary-800 dark:text-primary-300 dark:group-hover:text-primary-200">
              {{ t('tools_hub.open') }} <ArrowRight :size="16" aria-hidden="true"/>
            </span>
          </RouterLink>
        </li>
      </ul>
    </div>
  </div>
</template>

<style scoped>
.tools-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 18rem), 1fr));
  gap: 1rem;
}
</style>
