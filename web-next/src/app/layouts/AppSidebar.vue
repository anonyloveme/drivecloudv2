<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ChevronLeft,
  ChevronRight,
  Cloud,
  FolderOpen,
  Globe2,
  HardDrive,
  Play,
  Settings,
  Share2,
  Trash2,
  Users,
  X,
  type LucideIcon,
} from '@lucide/vue'
import { useFilesQuery } from '@/features/files/composables/useFilesQuery'
import { STORAGE_TOTAL_BYTES } from '@/shared/config'

defineProps<{
  collapsed: boolean
  mobileOpen: boolean
  wsConnected: boolean
}>()

const emit = defineEmits<{
  toggle: []
  close: []
}>()

const route = useRoute()
const router = useRouter()
const { t } = useI18n()

interface NavItem {
  key: string
  label: string
  icon: LucideIcon
  to: string
  section: 'main' | 'tools' | 'admin'
}

const navItems: NavItem[] = [
  { key: 'files', label: 'nav.my_files', icon: FolderOpen, to: '/', section: 'main' },
  { key: 'shared', label: 'nav.shared_files', icon: Share2, to: '/shared', section: 'main' },
  { key: 'trash', label: 'nav.trash', icon: Trash2, to: '/trash', section: 'main' },
  { key: 'media', label: 'nav.media_player', icon: Play, to: '/media', section: 'tools' },
  { key: 'remote', label: 'nav.remote_upload', icon: Globe2, to: '/remote', section: 'tools' },
  { key: 'users', label: 'nav.users', icon: Users, to: '/users', section: 'admin' },
  { key: 'settings', label: 'nav.settings', icon: Settings, to: '/settings', section: 'admin' },
]

const sections = ['main', 'tools', 'admin'] as const

function isActive(item: NavItem): boolean {
  if (item.to === '/') return route.path === '/'
  return route.path.startsWith(item.to)
}

function go(item: NavItem) {
  router.push(item.to)
  emit('close')
}

// ── Storage widget ─────────────────────────────────
const rootPath = ref('/')
const { storageUsed } = useFilesQuery(rootPath)

const usedBytes = computed(() => storageUsed.value ?? 0)
const storagePercent = computed(() => {
  if (!STORAGE_TOTAL_BYTES) return null
  return Math.min(100, Math.round((usedBytes.value / STORAGE_TOTAL_BYTES) * 100))
})

function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  const k = 1024
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${units[i]}`
}
</script>

<template>
  <aside
    class="fixed inset-y-0 left-0 z-50 flex h-full w-[268px] shrink-0 flex-col overflow-hidden bg-[#0a0f1f] text-slate-300 transition-[transform,width] duration-300 lg:static lg:z-auto lg:translate-x-0"
    :class="[
      mobileOpen ? 'translate-x-0 shadow-2xl' : '-translate-x-full',
      collapsed ? 'lg:w-[86px]' : 'lg:w-[268px]',
    ]"
  >
    <!-- ambient glow -->
    <div
      class="pointer-events-none absolute inset-0 bg-[radial-gradient(620px_320px_at_10%_-10%,rgba(99,102,241,0.4),transparent_60%),radial-gradient(520px_280px_at_110%_10%,rgba(14,165,233,0.22),transparent_55%)]"
    />
    <div class="pointer-events-none absolute inset-x-0 bottom-0 h-40 bg-linear-to-t from-black/40 to-transparent" />

    <!-- Brand -->
    <div class="relative flex h-16 shrink-0 items-center gap-3 px-4">
      <div
        class="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl bg-linear-to-br from-indigo-400 via-indigo-500 to-violet-600 shadow-lg shadow-indigo-900/50"
      >
        <Cloud :size="20" class="text-white" :stroke-width="2.2" />
      </div>
      <div v-if="!collapsed" class="min-w-0 flex-1">
        <p class="flex items-center gap-2 text-base font-extrabold tracking-tight text-white">
          Drive OS
          <span class="rounded-md bg-white/10 px-1.5 py-0.5 text-[10px] font-extrabold text-indigo-200">
            V2
          </span>
        </p>
        <p class="truncate text-[11px] font-bold text-slate-400">Telegram Cloud Storage</p>
      </div>
      <button
        v-if="!collapsed"
        class="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg text-slate-400 transition-colors hover:bg-white/10 hover:text-white lg:hidden"
        aria-label="Close navigation"
        @click="emit('close')"
      >
        <X :size="18" />
      </button>
    </div>

    <!-- Nav -->
    <nav class="relative flex-1 overflow-y-auto px-3 pb-4 no-scrollbar">
      <template v-for="section in sections" :key="section">
        <p
          v-if="!collapsed"
          class="px-3 pb-1.5 pt-4 text-[10px] font-extrabold uppercase tracking-[0.2em] text-white/30"
        >
          {{ t(`nav.section_${section}`) }}
        </p>
        <div v-else class="mx-2 my-3 h-px bg-white/10" />

        <button
          v-for="item in navItems.filter((i) => i.section === section)"
          :key="item.key"
          class="group relative mb-1 flex min-h-11 w-full items-center gap-3 rounded-2xl px-3 py-2.5 text-sm font-bold transition-all duration-200"
          :class="
            isActive(item)
              ? 'bg-linear-to-r from-indigo-500/90 via-indigo-500/70 to-violet-500/60 text-white shadow-lg shadow-indigo-950/50 ring-1 ring-white/10'
              : 'text-slate-400 hover:bg-white/5 hover:text-white'
          "
          :title="collapsed ? t(item.label) : undefined"
          @click="go(item)"
        >
          <component
            :is="item.icon"
            :size="19"
            :stroke-width="2"
            class="shrink-0 transition-transform duration-200 group-hover:scale-105"
          />
          <span v-if="!collapsed" class="truncate">{{ t(item.label) }}</span>
          <span
            v-if="isActive(item) && !collapsed"
            class="ml-auto h-1.5 w-1.5 rounded-full bg-white/80 shadow-[0_0_10px_2px_rgba(255,255,255,0.55)]"
          />
        </button>
      </template>
    </nav>

    <!-- Footer -->
    <div class="relative shrink-0 space-y-3 border-t border-white/5 p-3">
      <!-- Storage widget -->
      <div
        v-if="!collapsed"
        class="rounded-2xl border border-white/10 bg-white/5 p-3.5 backdrop-blur-sm"
      >
        <div class="mb-2 flex items-center gap-2">
          <HardDrive :size="14" class="text-indigo-300" />
          <span class="text-[11px] font-extrabold uppercase tracking-[0.14em] text-slate-300">
            {{ t('storage.title') }}
          </span>
        </div>
        <div class="h-1.5 w-full overflow-hidden rounded-full bg-white/10">
          <div
            class="h-full rounded-full bg-linear-to-r from-indigo-400 to-violet-400 transition-all duration-500"
            :style="{ width: `${storagePercent ?? (usedBytes ? 100 : 0)}%`, opacity: storagePercent === null ? 0.6 : 1 }"
          />
        </div>
        <p class="mt-2 text-[11px] font-bold text-slate-400">
          {{ formatBytes(usedBytes) }}
          <span v-if="STORAGE_TOTAL_BYTES" class="text-slate-500">/ {{ formatBytes(STORAGE_TOTAL_BYTES) }}</span>
          <span v-else>{{ t('storage.used') }}</span>
        </p>
      </div>

      <!-- Status -->
      <div
        class="flex items-center gap-2 px-1 text-[11px] font-bold"
        :class="collapsed ? 'justify-center' : ''"
      >
        <span class="relative flex h-2 w-2">
          <span
            class="absolute inline-flex h-full w-full rounded-full opacity-60"
            :class="wsConnected ? 'animate-ping bg-emerald-400' : 'bg-amber-400'"
          />
          <span
            class="relative inline-flex h-2 w-2 rounded-full"
            :class="wsConnected ? 'bg-emerald-400' : 'bg-amber-400'"
          />
        </span>
        <span v-if="!collapsed" class="truncate text-slate-400">
          {{ wsConnected ? t('status_online') : t('status_reconnecting') }}
        </span>
      </div>

      <!-- Collapse toggle (desktop) -->
      <button
        class="hidden w-full items-center justify-center gap-2 rounded-xl border border-white/10 bg-white/5 px-3 py-2 text-xs font-bold text-slate-400 transition-colors hover:bg-white/10 hover:text-white lg:flex"
        :aria-label="collapsed ? 'Expand sidebar' : 'Collapse sidebar'"
        @click="emit('toggle')"
      >
        <component :is="collapsed ? ChevronRight : ChevronLeft" :size="15" />
      </button>
    </div>
  </aside>
</template>
