<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  ArrowRight,
  Bot,
  Hash,
  KeyRound,
  Loader2,
  MessageCircle,
  ShieldCheck,
  UserPlus,
} from '@lucide/vue'
import AuthShell from '@/shared/components/AuthShell.vue'
import { api } from '@/shared/api/apiClient'

const { t } = useI18n()
const router = useRouter()

const checking = ref(true)

const steps = computed(() => [
  { icon: KeyRound, title: t('setup.api_config_title'), desc: t('setup.api_config_desc') },
  { icon: MessageCircle, title: t('setup.wizard_title'), desc: t('setup.login_method_desc') },
  { icon: Hash, title: t('setup.log_title'), desc: t('setup.log_desc') },
  { icon: Bot, title: t('setup.bot_title'), desc: t('setup.bot_desc') },
  { icon: UserPlus, title: t('setup.account_title'), desc: t('setup.account_desc') },
])

onMounted(async () => {
  try {
    const status = await api.get<{
      admin_exists: boolean
      ready: boolean
      authenticated?: boolean
      is_admin?: boolean
    }>('/api/system/status')

    if (status.admin_exists) {
      if (status.ready) {
        await router.replace('/')
      } else if (status.is_admin) {
        await router.replace('/v2/setup/telegram')
      } else {
        await router.replace('/v2/login')
      }
    }
  } catch {
    // Allow the landing to render; the wizard will surface API errors.
  } finally {
    checking.value = false
  }
})

function start() {
  router.push('/v2/setup/telegram')
}
</script>

<template>
  <AuthShell
    wide
    :title="t('setup.start_title')"
    :subtitle="t('setup.start_subtitle')"
  >
    <div v-if="checking" class="flex items-center justify-center gap-2 py-12 text-sm font-semibold text-slate-400">
      <Loader2 :size="18" class="animate-spin" />
      {{ t('loading') }}
    </div>

    <template v-else>
      <div class="flex items-start gap-3 rounded-2xl bg-primary-50 p-4 dark:bg-primary-500/10">
        <ShieldCheck :size="20" class="mt-0.5 shrink-0 text-primary-600 dark:text-primary-300" />
        <p class="text-sm font-semibold leading-relaxed text-primary-800 dark:text-primary-200">
          {{ t('setup.order_note') }}
        </p>
      </div>

      <ol class="mt-5 grid gap-3 sm:grid-cols-2">
        <li
          v-for="(step, index) in steps"
          :key="step.title"
          class="rounded-2xl border border-slate-200/80 bg-white/60 p-4 dark:border-white/10 dark:bg-white/[0.03]"
          :class="index === steps.length - 1 ? 'sm:col-span-2' : ''"
        >
          <div class="flex items-center gap-2.5">
            <span
              class="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary-100 text-xs font-extrabold text-primary-700 dark:bg-primary-500/20 dark:text-primary-300"
            >
              {{ index + 1 }}
            </span>
            <component :is="step.icon" :size="17" class="shrink-0 text-primary-500" />
            <h3 class="text-sm font-extrabold text-slate-800 dark:text-white">{{ step.title }}</h3>
          </div>
          <p class="mt-2 text-xs font-medium leading-relaxed text-slate-500 dark:text-slate-400">
            {{ step.desc }}
          </p>
        </li>
      </ol>

      <button class="btn-primary mt-6 w-full" @click="start">
        {{ t('setup.start_cta') }}
        <ArrowRight :size="16" />
      </button>

      <p class="mt-4 text-center text-xs font-medium text-slate-400">
        {{ t('setup.legacy_hint') }}
        <a href="/setup" class="font-extrabold text-primary-600 hover:underline dark:text-primary-400">
          {{ t('setup.legacy_setup') }}
        </a>
      </p>
    </template>

    <template #footer>
      <span>{{ t('setup.secure_note') }}</span>
    </template>
  </AuthShell>
</template>
