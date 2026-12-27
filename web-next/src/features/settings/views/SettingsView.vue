<script setup lang="ts">
/**
 * SettingsView — settings workspace with a responsive tab rail.
 * Admin toggles are hydrated from /api/settings/admin instead of defaulting to off.
 */
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  User,
  HardDrive,
  Globe,
  Cloud,
  Key,
  Bot,
  Database,
  Settings,
  ShieldCheck,
  type LucideIcon,
} from '@lucide/vue'
import {
  useAdmin,
  useUserSettingsQuery,
  useAdminSettingsQuery,
} from '../composables/useSettings'
import AccountSection from '../components/AccountSection.vue'
import WebDAVSection from '../components/WebDAVSection.vue'
import S3Section from '../components/S3Section.vue'
import UploadAPISection from '../components/UploadAPISection.vue'
import BotPoolSection from '../components/BotPoolSection.vue'
import BackupSection from '../components/BackupSection.vue'
import PasskeysSection from '../components/PasskeysSection.vue'
import TelegramSection from '../components/TelegramSection.vue'
import UpdateSection from '../components/UpdateSection.vue'
import GDriveSection from '../components/GDriveSection.vue'
import PageHero from '@/shared/components/PageHero.vue'
import MigrationReviewNotice from '../components/MigrationReviewNotice.vue'

const { t } = useI18n()
const { isAdmin, setAdmin } = useAdmin()
const { data: userSettings } = useUserSettingsQuery()
const { data: adminSettings, refetch: refetchAdminSettings } = useAdminSettingsQuery()

// Derive the role from the session payload (single source of truth).
watch(
  userSettings,
  (value) => {
    if (value) setAdmin(value.is_admin === true)
  },
  { immediate: true },
)

// ── Hydrate global toggles ──
const webdavEnabled = ref(false)
const webdavUrl = ref('')
const adminUsername = ref('')
const s3Enabled = ref(false)
const s3Endpoint = ref('')
const s3AccessKey = ref('')
const s3SecretKey = ref('')
const uploadApiEnabled = ref(false)
const uploadApiUrl = ref('')
const uploadApiKey = ref('')

watch(adminSettings, (value) => {
  if (!value) return
  webdavEnabled.value = value.webdav_enabled
  webdavUrl.value = value.webdav_url ?? ''
  adminUsername.value = value.admin_username ?? ''
  s3Enabled.value = value.s3_enabled
  s3Endpoint.value = value.s3_endpoint ?? ''
  s3AccessKey.value = value.s3_access_key ?? ''
  s3SecretKey.value = value.s3_secret_key ?? ''
  uploadApiEnabled.value = value.upload_api_enabled
  uploadApiUrl.value = value.upload_api_url ?? ''
  uploadApiKey.value = value.upload_api_key ?? ''
})

function refreshGlobalSettings() {
  refetchAdminSettings()
}

// ── Tabs ──
type TabKey =
  | 'account'
  | 'telegram'
  | 'webdav'
  | 's3'
  | 'upload-api'
  | 'bot-pool'
  | 'gdrive'
  | 'backup'
  | 'system-update'
  | 'passkeys'

interface Tab {
  key: TabKey
  label: string
  icon: LucideIcon
  adminOnly: boolean
}

const tabs: Tab[] = [
  { key: 'account', label: 'settings.account', icon: User, adminOnly: false },
  { key: 'telegram', label: 'setup.telegram_section', icon: Bot, adminOnly: true },
  { key: 'webdav', label: 'webdav_guide', icon: Globe, adminOnly: true },
  { key: 's3', label: 's3_doc_title', icon: Cloud, adminOnly: true },
  { key: 'upload-api', label: 'upload_api', icon: HardDrive, adminOnly: true },
  { key: 'gdrive', label: 'gdrive.title', icon: Cloud, adminOnly: true },
  { key: 'bot-pool', label: 'bot_user_settings_title', icon: Bot, adminOnly: false },
  { key: 'system-update', label: 'system_update_title', icon: Settings, adminOnly: true },
  { key: 'backup', label: 'backup_and_security', icon: Database, adminOnly: true },
  { key: 'passkeys', label: 'passkeys', icon: Key, adminOnly: false },
]

const visibleTabs = computed(() => tabs.filter((tab) => !tab.adminOnly || isAdmin.value === true))
const activeTab = ref<TabKey>('account')

// ── Báo hiệu tab rail còn tab bị khuất bên phải (mobile) ──────────────────
// Không có gợi ý này, người dùng tưởng đã hết tab và không vuốt tiếp.
const tabRail = ref<HTMLElement | null>(null)
const hasMoreTabsRight = ref(false)

function updateTabOverflow() {
  const el = tabRail.value
  if (!el) return
  hasMoreTabsRight.value = el.scrollLeft + el.clientWidth < el.scrollWidth - 4
}

onMounted(() => {
  updateTabOverflow()
  tabRail.value?.addEventListener('scroll', updateTabOverflow, { passive: true })
  window.addEventListener('resize', updateTabOverflow)
})

onUnmounted(() => {
  tabRail.value?.removeEventListener('scroll', updateTabOverflow)
  window.removeEventListener('resize', updateTabOverflow)
})
const activeTabMeta = computed(() => tabs.find((tab) => tab.key === activeTab.value) ?? tabs[0]!)
</script>

<template>
  <div class="no-scrollbar h-full min-w-0 w-full overflow-y-auto">
    <div class="workspace-fluid flex flex-col gap-4 p-4 md:p-6">
      <PageHero
        :title="t('settings_label')"
        :subtitle="t('settings_desc')"
        :icon="Settings"
        tone="slate"
        compact
      >
        <template #stats>
          <span class="chip-glass">
            <ShieldCheck :size="12" />
            {{ isAdmin ? t('global_settings') : t('personal_settings') }}
          </span>
        </template>
      </PageHero>
      <MigrationReviewNotice v-if="isAdmin === true" />

      <div class="workspace-settings-grid min-w-0">
        <!-- Tab rail: trên mobile cuộn ngang. Bọc ngoài để thêm bóng mờ mép phải
             báo hiệu còn tab chưa nhìn thấy (nếu không người dùng tưởng đã hết tab). -->
        <div class="relative min-w-0">
          <nav
            ref="tabRail"
            class="app-card no-scrollbar flex h-max gap-1 overflow-x-auto p-2 xl:flex-col xl:overflow-visible"
          >
          <button
            v-for="tab in visibleTabs"
            :key="tab.key"
            class="flex min-h-11 shrink-0 items-center gap-2.5 rounded-xl px-3 py-2.5 text-left text-sm font-bold transition-all xl:w-full"
            :class="
              activeTab === tab.key
                ? 'bg-linear-to-r from-primary-500 to-primary-600 text-white shadow-md shadow-primary-500/25'
                : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-white/5'
            "
            @click="activeTab = tab.key"
          >
              <component :is="tab.icon" :size="17" />
              <span class="whitespace-nowrap">{{ t(tab.label) }}</span>
            </button>
          </nav>
          <!-- Bóng mờ báo hiệu còn tab bên phải (chỉ mobile) -->
          <div
            v-if="hasMoreTabsRight"
            class="pointer-events-none absolute inset-y-0 right-0 w-10 rounded-r-2xl bg-linear-to-l from-white to-transparent xl:hidden dark:from-slate-900"
          />
        </div>

        <!-- Content -->
        <section class="app-card min-w-0 overflow-x-hidden p-4 md:p-6">
          <div class="mb-5 flex items-center gap-3 border-b border-slate-100 pb-4 dark:border-white/10">
            <span
              class="flex h-10 w-10 items-center justify-center rounded-xl bg-primary-50 text-primary-600 dark:bg-primary-500/15 dark:text-primary-300"
            >
              <component :is="activeTabMeta.icon" :size="19" />
            </span>
            <div>
              <h2 class="text-base font-extrabold text-slate-800 dark:text-white">
                {{ t(activeTabMeta.label) }}
              </h2>
              <p class="text-[11px] font-bold text-slate-400">
                {{ isAdmin ? t('admin_toggle_note') : t('child_toggle_note') }}
              </p>
            </div>
          </div>

          <UpdateSection v-if="activeTab === 'system-update' && isAdmin === true" />
          <AccountSection v-if="activeTab === 'account'" />
          <TelegramSection v-if="activeTab === 'telegram'" />
          <WebDAVSection
            v-if="activeTab === 'webdav'"
            :enabled="webdavEnabled"
            :url="webdavUrl"
            :username="adminUsername"
            @toggled="refreshGlobalSettings"
          />
          <S3Section
            v-if="activeTab === 's3'"
            :enabled="s3Enabled"
            :endpoint="s3Endpoint"
            :access-key="s3AccessKey"
            :secret-key="s3SecretKey"
            @toggled="refreshGlobalSettings"
          />
          <GDriveSection v-if="activeTab === 'gdrive'" />
          <UploadAPISection
            v-if="activeTab === 'upload-api'"
            :enabled="uploadApiEnabled"
            :base-url="uploadApiUrl"
            :api-key="uploadApiKey"
            @toggled="refreshGlobalSettings"
          />
          <BotPoolSection v-if="activeTab === 'bot-pool'" />
          <BackupSection v-if="activeTab === 'backup'" />
          <PasskeysSection v-if="activeTab === 'passkeys'" />
        </section>
      </div>
    </div>
  </div>
</template>
