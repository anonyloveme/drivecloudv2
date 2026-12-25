<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ChevronLeft,
  ChevronRight,
  Cloud,
  Wrench,
  FolderOpen,
  Globe2,
  HardDrive,
  History,
  House,
  Play,
  Settings,
  Share2,
  Trash2,
  Users,
  X,
  type LucideIcon,
} from '@lucide/vue'
import { useHomeQuery } from '@/features/home/composables/useHomeQuery'
import { formatHomeBytes } from '@/features/home/utils/homeFormat'
import { useAdmin } from '@/features/settings/composables/useSettings'

const props = defineProps<{
  collapsed: boolean
  mobile: boolean
  mobileOpen: boolean
  wsConnected: boolean
}>()

const emit = defineEmits<{
  toggle: []
  close: []
}>()

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()
const drawerRoot = ref<HTMLElement | null>(null)

function handleDrawerKey(event: KeyboardEvent) {
  if (!props.mobileOpen) return
  if (event.key === 'Escape') {
    event.preventDefault()
    emit('close')
    return
  }
  if (event.key !== 'Tab' || !drawerRoot.value) return
  const focusable = Array.from(drawerRoot.value.querySelectorAll<HTMLElement>('button:not([disabled]), a[href], input:not([disabled]), select:not([disabled])')).filter((item) => item.getClientRects().length > 0)
  if (!focusable.length) return
  const first = focusable[0], last = focusable[focusable.length - 1]
  if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus() }
  else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus() }
}

interface NavItem {
  key: string
  label: string
  icon: LucideIcon
  to: string
  section: 'main' | 'tools' | 'admin'
  /** Set for entries a child account may open even though they sit in the
   *  admin group. `/settings` is one: children need the Account tab to change
   *  their own password, while the admin-only tabs are hidden server-side. */
  allowChild?: boolean
}

const navItems: NavItem[] = [
  { key: 'home', label: 'smart.home.nav', icon: House, to: '/home', section: 'main' },
  { key: 'files', label: 'nav.my_files', icon: FolderOpen, to: '/', section: 'main' },
  { key: 'activity', label: 'smart.activity.title', icon: History, to: '/activity', section: 'main' },
  { key: 'shared', label: 'nav.shared_files', icon: Share2, to: '/shared', section: 'main' },
  { key: 'trash', label: 'nav.trash', icon: Trash2, to: '/trash', section: 'main' },
  { key: 'media', label: 'nav.media_player', icon: Play, to: '/media', section: 'tools' },
  { key: 'remote', label: 'nav.remote_upload', icon: Globe2, to: '/remote', section: 'tools' },
  { key: 'tools-hub', label: 'tools_hub.title', icon: Wrench, to: '/tools', section: 'tools' },
  { key: 'users', label: 'nav.users', icon: Users, to: '/users', section: 'admin' },
  { key: 'settings', label: 'nav.settings', icon: Settings, to: '/settings', section: 'admin', allowChild: true },
]

const sections = ['main', 'tools', 'admin'] as const

// Only the admin group is conditional: entries in `main`/`tools` are available to
// every signed-in account. Within the group a child may still open `allowChild`
// entries (/settings, for its own Account tab), but then it is shown under
// "Tools" so a child never sees an "Admin" heading with one member-only link.
// `isAdmin` is null until /api/settings/user resolves, so admin-only entries stay
// hidden until then instead of flashing links the user cannot open.
const { isAdmin } = useAdmin()

function sectionFor(item: NavItem, admin: boolean): NavItem['section'] {
  if (item.section === 'admin' && !admin) return 'tools'
  return item.section
}

const visibleItems = computed(() => {
  const admin = isAdmin.value === true
  return navItems
    .filter((i) => i.section !== 'admin' || admin || i.allowChild === true)
    .map((i) => ({ ...i, section: sectionFor(i, admin) }))
})

const visibleSections = computed(() => {
  const present = new Set(visibleItems.value.map((i) => i.section))
  return sections.filter((s) => present.has(s))
})

function isActive(item: NavItem): boolean {
  if (item.to === '/') return route.path === '/'
  return route.path.startsWith(item.to)
}

function go(item: NavItem) {
  router.push(item.to)
  emit('close')
}

// ── Storage widget ─────────────────────────────────
const home = useHomeQuery(true)
const usedBytes = computed(() => home.data.value?.storage.active_bytes)
</script>

<template>
  <aside
    id="drive-sidebar"
    ref="drawerRoot"
    :inert="mobile && !mobileOpen"
    :aria-hidden="mobile && !mobileOpen ? true : undefined"
    :role="mobileOpen ? 'dialog' : undefined"
    :aria-modal="mobileOpen ? true : undefined"
    :aria-label="t('workspace_ui.navigation')"
    @keydown="handleDrawerKey"
    class="fixed inset-y-0 left-0 z-[80] flex h-full w-[268px] max-w-[calc(100vw_-_2rem)] shrink-0 flex-col overflow-hidden border-r border-slate-200/80 bg-slate-50 lg:bg-slate-50/60 text-slate-700 dark:border-white/10 dark:bg-slate-900 dark:text-slate-300 transition-[transform,width] duration-300 lg:static lg:z-auto lg:translate-x-0"
    :class="[
      mobileOpen ? 'translate-x-0 shadow-2xl' : '-translate-x-full',
      collapsed ? 'lg:w-[86px]' : 'lg:w-[268px]',
    ]"
  >
    <!-- Vạch màu dọc theo mép phải sidebar: nối liền vạch ngang của topbar,
         tạo thành một khung có bản sắc thay vì trắng trơn. -->
    <span
      aria-hidden="true"
      class="pointer-events-none absolute inset-y-0 right-0 hidden w-[2px] bg-gradient-to-b from-primary-400/70 via-sky-400/40 to-transparent lg:block dark:from-primary-300/60 dark:via-sky-300/30"
    />

    <!-- Brand -->
    <div class="relative flex h-16 shrink-0 items-center gap-3 px-4">
      <div
        class="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl bg-primary-600"
      >
        <Cloud :size="20" class="text-white" :stroke-width="2.2" />
      </div>
      <div v-if="!collapsed" class="min-w-0 flex-1">
        <p class="flex items-center gap-2 text-base font-semibold tracking-tight text-slate-800 dark:text-white">
          Drive OS
          <span class="rounded-md bg-primary-50 px-1.5 py-0.5 text-[10px] font-bold text-primary-700 dark:bg-white/10 dark:text-primary-200">
            V2
          </span>
        </p>
        <p class="truncate text-[11px] text-slate-500 dark:text-slate-400">Telegram Cloud Storage</p>
      </div>
      <button
        v-if="!collapsed"
        class="flex h-11 w-11 shrink-0 items-center justify-center rounded-lg text-slate-500 transition-colors hover:bg-slate-100 lg:hidden dark:text-slate-400 dark:hover:bg-white/10"
        id="mobile-navigation-close"
        :aria-label="t('workspace_ui.close_navigation')"
        @click="emit('close')"
      >
        <X :size="18" />
      </button>
    </div>

    <!-- Nav -->
    <nav class="relative flex-1 overflow-y-auto px-3 pb-4 no-scrollbar">
      <template v-for="section in visibleSections" :key="section">
        <p
          v-if="!collapsed"
          class="px-3 pb-1.5 pt-4 text-[10px] font-semibold uppercase tracking-[0.14em] text-slate-400 dark:text-white/30"
        >
          {{ t(`nav.section_${section}`) }}
        </p>
        <div v-else class="mx-2 my-3 h-px bg-white/10" />

        <button
          v-for="item in visibleItems.filter((i) => i.section === section)"
          :key="item.key"
          class="group relative mb-0.5 flex min-h-11 w-full items-center gap-3 rounded-full px-4 py-2 text-sm font-medium transition-colors duration-150"
          :class="
            isActive(item)
              ? 'bg-primary-50 font-semibold text-primary-700 dark:bg-primary-500/15 dark:text-primary-200'
              : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-white/10'
          "
          :title="collapsed ? t(item.label) : undefined"
          :aria-label="t(item.label)"
          :aria-current="isActive(item) ? 'page' : undefined"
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
    <div class="relative shrink-0 space-y-3 border-t border-slate-100 p-3 dark:border-white/10">
      <!-- Storage widget -->
      <div
        v-if="!collapsed"
        class="rounded-xl border border-slate-200 p-3 dark:border-white/10"
      >
        <div class="mb-2 flex items-center gap-2">
          <HardDrive :size="14" class="text-primary-600 dark:text-primary-300" />
          <span class="text-[11px] font-semibold uppercase tracking-[0.14em] text-slate-500 dark:text-slate-300">
            {{ t('smart.storage.sidebar') }}
          </span>
        </div>
        <p class="mt-2 break-words text-sm font-semibold text-slate-800 dark:text-slate-200" role="status">
          {{ usedBytes != null ? formatHomeBytes(usedBytes, locale) : (home.isPending.value ? t('loading') : t('smart.storage.sidebar_unavailable')) }}
        </p>
      </div>
      <!-- Status -->
      <div
        class="flex items-center gap-2 px-1 text-[11px] font-medium"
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
        <span v-if="!collapsed" class="truncate text-slate-500 dark:text-slate-400">
          {{ wsConnected ? t('status_online') : t('status_reconnecting') }}
        </span>
      </div>

      <!-- Collapse toggle (desktop) -->
      <button
        class="hidden w-full items-center justify-center gap-2 rounded-xl border border-slate-200 px-3 py-2 text-xs font-medium text-slate-500 transition-colors hover:bg-slate-100 lg:flex dark:border-white/10 dark:text-slate-400 dark:hover:bg-white/10"
        :aria-label="t(collapsed ? 'workspace_ui.expand_navigation' : 'workspace_ui.collapse_navigation')"
        @click="emit('toggle')"
      >
        <component :is="collapsed ? ChevronRight : ChevronLeft" :size="15" />
      </button>
    </div>
  </aside>
</template>
