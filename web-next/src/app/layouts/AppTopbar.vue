<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ChevronDown,
  ChevronRight,
  Globe2,
  LogOut,
  Menu,
  MonitorSmartphone,
  Moon,
  ShieldCheck,
  Sun,
  UserRound,
  Wrench,
} from '@lucide/vue'
import { api } from '@/shared/api/apiClient'
import { useTheme } from '@/shared/composables/useTheme'
import { useAdmin, useUserSettingsQuery } from '@/features/settings/composables/useSettings'

const props = defineProps<{ wsConnected: boolean; mobileSidebarOpen: boolean }>()
const emit = defineEmits<{ toggleMobileSidebar: [] }>()

const route = useRoute()
const { t, locale } = useI18n()
const { mode, setMode } = useTheme()
const { data: userSettings } = useUserSettingsQuery()

const openMenu = ref<'lang' | 'theme' | 'user' | null>(null)
watch(() => props.mobileSidebarOpen, (open) => { if (open) openMenu.value = null })

const titleKeys: Record<string, string> = {
  files: 'nav.my_files',
  'smart-home': 'smart.home.title',
  'storage-history': 'smart.activity.title',
  base64: 'nav.base64',
  'tools-hub': 'tools_hub.title',
  'image-studio': 'tools_hub.image_title',
  'zip-tools': 'tools_hub.zip_title',
  'pdf-tools': 'tools_hub.pdf_title',
  'excel-print': 'tools_hub.excel_title',
  shared: 'nav.shared_files',
  trash: 'nav.trash',
  media: 'nav.media_player',
  remote: 'nav.remote_upload',
  users: 'nav.users',
  settings: 'nav.settings',
}

const pageTitle = computed(() => t(titleKeys[String(route.name)] ?? 'app_name'))
const isToolDetail = computed(() => route.path.startsWith('/tools/'))
const username = computed(() => userSettings.value?.username || 'admin')
// Strict: `is_admin` is absent while the query is loading, and a child account
// must never be treated as admin by default.
const isAdmin = computed(() => userSettings.value?.is_admin === true)

// Publish the role to the module-level singleton so the sidebar (and anything
// else mounted outside SettingsView) can hide admin-only navigation.
const { setAdmin } = useAdmin()
watch(userSettings, (v) => { if (v) setAdmin(v.is_admin === true) }, { immediate: true })
const initial = computed(() => username.value.slice(0, 1).toUpperCase())

const themeLabel = computed(() => {
  if (mode.value === 'light') return t('theme_light')
  if (mode.value === 'dark') return t('theme_dark')
  return t('theme_system')
})

const themeIcon = computed(() => {
  if (mode.value === 'light') return Sun
  if (mode.value === 'dark') return Moon
  return MonitorSmartphone
})

const themeOptions = computed(() => [
  { key: 'light' as const, label: t('theme_light'), icon: Sun },
  { key: 'dark' as const, label: t('theme_dark'), icon: Moon },
  { key: 'system' as const, label: t('theme_system'), icon: MonitorSmartphone },
])

const languages = [
  { code: 'vi', label: 'Tiếng Việt', flag: '🇻🇳' },
  { code: 'en', label: 'English', flag: '🇬🇧' },
  { code: 'ja', label: '日本語', flag: '🇯🇵' },
  { code: 'zh', label: '中文', flag: '🇨🇳' },
  { code: 'ru', label: 'Русский', flag: '🇷🇺' },
  { code: 'hi', label: 'हिन्दी', flag: '🇮🇳' },
  { code: 'km', label: 'ខ្មែរ', flag: '🇰🇭' },
  { code: 'ar', label: 'العربية', flag: '🇸🇦' },
]

function setLocale(code: string) {
  locale.value = code
  localStorage.setItem('locale', code)
  document.documentElement.lang = code
  document.documentElement.dir = code === 'ar' ? 'rtl' : 'ltr'
  openMenu.value = null
}

function pickTheme(next: 'light' | 'dark' | 'system') {
  setMode(next)
  openMenu.value = null
}

async function handleLogout() {
  try {
    // The logout route lives at /logout (CSRF-protected) and clears the
    // session cookie; redirecting without it would bounce straight back in.
    await api.postForm('/logout', {})
  } catch {
    // Still leave the app view if the request fails.
  }
  window.location.href = '/v2/login'
}
</script>

<template>
  <!-- click-away layer -->
  <div v-if="openMenu" class="fixed inset-0 z-40" @click="openMenu = null" />

  <header
    class="relative z-50 flex h-16 w-full min-w-0 shrink-0 items-center gap-2 sm:gap-3 border-b border-slate-200/70 bg-white/75 px-3 backdrop-blur-xl dark:border-white/10 dark:bg-[#080d1c]/80 md:px-6"
  >
    <!--
      Vạch màu nhận diện chạy ngang đỉnh topbar: cho thanh khung một bản sắc
      riêng thay vì trắng trơn, đồng thời nối thị giác với logo xanh ở sidebar.
    -->
    <span
      aria-hidden="true"
      class="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-gradient-to-r from-primary-500 via-primary-400 to-sky-400 dark:from-primary-400 dark:via-primary-300 dark:to-sky-300"
    />
    <button
      id="mobile-navigation-button"
      type="button"
      class="icon-btn !size-11 lg:hidden"
      :aria-label="t('workspace_ui.open_navigation')"
      :aria-expanded="mobileSidebarOpen"
      aria-controls="drive-sidebar"
      @click="emit('toggleMobileSidebar')"
    >
      <Menu :size="20" />
    </button>

    <div class="flex min-w-0 flex-1 items-center gap-2">
      <RouterLink
        v-if="isToolDetail"
        :to="{name:'tools-hub'}"
        :title="t('tools_hub.all_tools')"
        :aria-label="t('tools_hub.all_tools')"
        class="flex min-h-11 min-w-11 shrink-0 items-center justify-center gap-2 rounded-lg px-2 text-slate-500 hover:bg-slate-100 focus-visible:outline-2 focus-visible:outline-primary-500 dark:text-slate-300 dark:hover:bg-slate-700"
      >
        <Wrench :size="17" aria-hidden="true" />
        <span class="hidden text-xs font-semibold md:inline">{{ t('tools_hub.title') }}</span>
      </RouterLink>
      <span v-else class="hidden text-[10px] sm:inline font-extrabold uppercase tracking-[0.22em] text-slate-400 dark:text-slate-500">
        Drive OS
      </span>
      <ChevronRight :size="13" class="hidden shrink-0 text-slate-300 sm:block dark:text-slate-600" />
      <span class="truncate text-sm font-extrabold text-slate-800 dark:text-white">{{ pageTitle }}</span>
    </div>

    <div class="ml-auto flex shrink-0 items-center gap-0.5 sm:gap-1.5">
      <!-- Realtime status -->
      <div
        class="hidden items-center gap-2 rounded-full border px-3 py-1.5 text-[11px] font-extrabold sm:flex"
        :class="
          wsConnected
            ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-400/20 dark:bg-emerald-400/10 dark:text-emerald-300'
            : 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-400/20 dark:bg-amber-400/10 dark:text-amber-300'
        "
      >
        <span class="relative flex h-1.5 w-1.5">
          <span
            class="absolute inline-flex h-full w-full rounded-full opacity-70"
            :class="wsConnected ? 'animate-ping bg-emerald-400' : 'bg-amber-400'"
          />
          <span
            class="relative inline-flex h-1.5 w-1.5 rounded-full"
            :class="wsConnected ? 'bg-emerald-500' : 'bg-amber-500'"
          />
        </span>
        {{ wsConnected ? t('status_online') : t('status_reconnecting') }}
      </div>

      <!-- Theme -->
      <div class="relative">
        <button
          class="icon-btn !size-11"
          :title="`${t('appearance')}: ${themeLabel}`"
          :aria-label="`${t('appearance')}: ${themeLabel}`"
          @click="openMenu = openMenu === 'theme' ? null : 'theme'"
        >
          <component :is="themeIcon" :size="18" />
        </button>
        <div
          v-if="openMenu === 'theme'"
          class="absolute right-0 top-full z-50 mt-2 w-44 overflow-hidden rounded-2xl border border-slate-200 bg-white p-1.5 shadow-xl dark:border-white/10 dark:bg-slate-900"
        >
          <p class="px-2.5 py-1.5 text-[10px] font-extrabold uppercase tracking-[0.16em] text-slate-400">
            {{ t('appearance') }}
          </p>
          <button
            v-for="opt in themeOptions"
            :key="opt.key"
            class="flex w-full items-center gap-2 rounded-xl px-2.5 py-2 text-sm font-bold transition-colors"
            :class="
              mode === opt.key
                ? 'bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-300'
                : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-white/5'
            "
            @click="pickTheme(opt.key)"
          >
            <component :is="opt.icon" :size="15" />
            {{ opt.label }}
          </button>
        </div>
      </div>

      <!-- Language -->
      <div class="relative">
        <button
          class="flex min-h-11 items-center gap-1 rounded-xl px-2 text-slate-500 transition-colors hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-white"
          :aria-label="t('workspace_ui.language')"
          @click="openMenu = openMenu === 'lang' ? null : 'lang'"
        >
          <Globe2 :size="17" />
          <span class="text-[10px] font-extrabold uppercase">{{ locale }}</span>
          <ChevronDown :size="12" class="opacity-60" />
        </button>
        <div
          v-if="openMenu === 'lang'"
          class="absolute right-0 top-full z-50 mt-2 w-48 overflow-hidden rounded-2xl border border-slate-200 bg-white p-1.5 shadow-xl dark:border-white/10 dark:bg-slate-900"
        >
          <button
            v-for="lang in languages"
            :key="lang.code"
            class="flex w-full items-center gap-2.5 rounded-xl px-2.5 py-2 text-sm font-bold transition-colors"
            :class="
              locale === lang.code
                ? 'bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-300'
                : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-white/5'
            "
            @click="setLocale(lang.code)"
          >
            <span class="text-base">{{ lang.flag }}</span>
            {{ lang.label }}
          </button>
        </div>
      </div>

      <div class="mx-0.5 hidden h-6 w-px bg-slate-200 dark:bg-white/10 sm:block" />

      <!-- Account -->
      <div class="relative">
        <button
          class="flex min-h-11 min-w-11 items-center justify-center gap-2 rounded-xl p-1 pr-1.5 transition-colors hover:bg-slate-100 dark:hover:bg-white/10"
          :aria-label="t('workspace_ui.account_menu')"
          @click="openMenu = openMenu === 'user' ? null : 'user'"
        >
          <span
            class="flex h-8 w-8 items-center justify-center rounded-xl bg-linear-to-br from-primary-500 to-primary-600 text-sm font-extrabold text-white shadow-md shadow-primary-500/30"
          >
            {{ initial }}
          </span>
          <span class="hidden max-w-[120px] truncate text-sm font-bold text-slate-700 dark:text-slate-200 md:block">
            {{ username }}
          </span>
          <ChevronDown :size="13" class="hidden text-slate-400 sm:block" />
        </button>

        <div
          v-if="openMenu === 'user'"
          class="absolute right-0 top-full z-50 mt-2 w-60 overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-xl dark:border-white/10 dark:bg-slate-900"
        >
          <div class="flex items-center gap-3 border-b border-slate-100 p-4 dark:border-white/10">
            <span
              class="flex h-10 w-10 items-center justify-center rounded-xl bg-linear-to-br from-primary-500 to-primary-600 text-base font-extrabold text-white"
            >
              {{ initial }}
            </span>
            <div class="min-w-0">
              <p class="truncate text-sm font-extrabold text-slate-800 dark:text-white">{{ username }}</p>
              <p class="flex items-center gap-1 truncate text-[11px] font-bold text-slate-400">
                <ShieldCheck :size="11" />
                {{ isAdmin ? 'Admin' : 'Member' }}
              </p>
            </div>
          </div>
          <div class="p-1.5">
            <RouterLink
              to="/settings"
              class="flex w-full items-center gap-2.5 rounded-xl px-3 py-2.5 text-sm font-bold text-slate-600 transition-colors hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-white/5"
              @click="openMenu = null"
            >
              <UserRound :size="16" />
              {{ t('settings_label') }}
            </RouterLink>
            <button
              class="flex w-full items-center gap-2.5 rounded-xl px-3 py-2.5 text-sm font-bold text-rose-600 transition-colors hover:bg-rose-50 dark:text-rose-300 dark:hover:bg-rose-500/10"
              @click="handleLogout"
            >
              <LogOut :size="16" />
              {{ t('logout') }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </header>
</template>
