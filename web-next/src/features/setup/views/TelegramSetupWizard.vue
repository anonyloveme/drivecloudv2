<script setup lang="ts">
/**
 * TelegramSetupWizard — multi-step wizard cho Telegram setup.
 *
 * Thứ tự: API → Telegram auth → Bot tokens → Log Group → Admin account → Restart.
 * Bot tokens và log group được xác minh TRƯỚC khi admin được tạo.
 */
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertCircle, Check, ChevronRight, Loader2 } from '@lucide/vue'
import AuthShell from '@/shared/components/AuthShell.vue'
import { useSetupWizard } from '../composables/useSetupWizard'
import StepApiConfig from '../components/StepApiConfig.vue'
import StepLoginMethod from '../components/StepLoginMethod.vue'
import StepPhoneInput from '../components/StepPhoneInput.vue'
import StepQrScan from '../components/StepQrScan.vue'
import StepOtpCode from '../components/StepOtpCode.vue'
import StepTwoFactor from '../components/StepTwoFactor.vue'
import StepBotTokens from '../components/StepBotTokens.vue'
import StepLogGroup from '../components/StepLogGroup.vue'
import StepAdminAccount from '../components/StepAdminAccount.vue'
import StepFinishing from '../components/StepFinishing.vue'

const { t } = useI18n()
const w = useSetupWizard()

onMounted(w.fetchSystemStatus)

const labels = computed(() => [
  t('setup.step_api'),
  t('setup.step_telegram'),
  t('setup.step_log'),
  t('setup.step_bots'),
  t('setup.step_account'),
  t('setup.step_finish'),
])

const stepIndex = computed(() => {
  const step = w.step.value
  if (step === 'api-config') return 0
  if (['login-method', 'phone-input', 'qr-scan', 'otp-code', 'two-factor'].includes(step)) return 1
  if (step === 'log-group') return 2
  if (step === 'bot-tokens') return 3
  if (step === 'admin-account') return 4
  return 5
})

const progress = computed(() => (stepIndex.value / (labels.value.length - 1)) * 100)
</script>

<template>
  <AuthShell
    wide
    :title="t('setup.wizard_title')"
    :subtitle="t('setup.wizard_subtitle')"
  >
    <!-- Step rail -->
    <div class="mb-5">
      <div class="flex items-center gap-1 overflow-x-auto pb-1 no-scrollbar">
        <template v-for="(label, index) in labels" :key="label">
          <div class="flex shrink-0 items-center gap-1.5" :aria-current="index === stepIndex ? 'step' : undefined">
            <span
              class="flex h-6 w-6 items-center justify-center rounded-full text-[10px] font-extrabold transition-colors"
              :class="
                index < stepIndex
                  ? 'bg-emerald-100 text-emerald-600 dark:bg-emerald-500/20 dark:text-emerald-300'
                  : index === stepIndex
                    ? 'bg-primary-600 text-white shadow-md shadow-primary-500/30'
                    : 'bg-slate-100 text-slate-400 dark:bg-white/10 dark:text-slate-500'
              "
            >
              <Check v-if="index < stepIndex" :size="12" :stroke-width="3" />
              <span v-else>{{ index + 1 }}</span>
            </span>
            <span
              class="hidden text-[10px] font-extrabold uppercase tracking-wide sm:inline"
              :class="index === stepIndex ? 'text-primary-600 dark:text-primary-300' : 'text-slate-400'"
            >
              {{ label }}
            </span>
          </div>
          <ChevronRight
            v-if="index < labels.length - 1"
            :size="13"
            class="shrink-0 text-slate-300 dark:text-slate-600"
          />
        </template>
      </div>
      <p class="mt-2 text-sm font-semibold text-primary-700 sm:hidden dark:text-primary-300">{{ labels[stepIndex] }}</p>
      <div class="mt-3 h-1.5 overflow-hidden rounded-full bg-slate-100 dark:bg-white/10" aria-hidden="true">
        <div
          class="h-full rounded-full bg-linear-to-r from-primary-500 to-primary-500 transition-all duration-500"
          :style="{ width: `${progress}%` }"
        />
      </div>
    </div>

    <!-- Global error -->
    <div
      v-if="w.error.value"
      class="mb-4 flex items-start gap-2 rounded-xl bg-rose-50 p-3 text-sm font-semibold text-rose-600 dark:bg-rose-500/10 dark:text-rose-300"
    >
      <AlertCircle :size="16" class="mt-0.5 shrink-0" />
      {{ w.error.value }}
    </div>

    <!-- Transient error from TG status -->
    <div
      v-if="w.transientError.value"
      class="mb-4 rounded-xl bg-amber-50 p-3 text-sm font-semibold text-amber-700 dark:bg-amber-500/10 dark:text-amber-300"
    >
      {{ w.transientError.value }}
    </div>

    <StepApiConfig
      v-if="w.step.value === 'api-config'"
      :loading="w.loading.value"
      :has-default-api="w.hasDefaultApi.value"
      :api-id="w.apiId.value"
      :api-hash="w.apiHash.value"
      :site-url="w.siteUrl.value"
      @update:api-id="w.apiId.value = $event"
      @update:api-hash="w.apiHash.value = $event"
      @update:site-url="w.siteUrl.value = $event"
      @submit="w.submitApiConfig"
      @use-default="w.useDefaultApi"
    />

    <StepLoginMethod
      v-if="w.step.value === 'login-method'"
      :loading="w.loading.value"
      @select-phone="w.selectPhoneLogin"
      @select-qr="w.selectQRLogin"
    />

    <StepPhoneInput
      v-if="w.step.value === 'phone-input'"
      :loading="w.loading.value"
      :phone="w.phone.value"
      @update:phone="w.phone.value = $event"
      @submit="w.submitPhone"
      @back="w.step.value = 'login-method'"
    />

    <StepQrScan
      v-if="w.step.value === 'qr-scan'"
      :auth-state="w.currentAuthState.value"
      :qr-url="w.tgStatus.value?.qr_url ?? ''"
      :error-code="w.qrError.value"
      :loading="w.loading.value"
      @retry="w.selectQRLogin"
      @edit-api="w.editApiCredentials"
      @cancel="w.cancelAuth"
    />

    <StepOtpCode
      v-if="w.step.value === 'otp-code'"
      :loading="w.loading.value"
      :code="w.otpCode.value"
      :transient-error="w.transientError.value"
      @update:code="w.otpCode.value = $event"
      @submit="w.submitCode"
      @cancel="w.cancelAuth"
    />

    <StepTwoFactor
      v-if="w.step.value === 'two-factor'"
      :loading="w.loading.value"
      :password="w.twoFactorPassword.value"
      :transient-error="w.transientError.value"
      @update:password="w.twoFactorPassword.value = $event"
      @submit="w.submitPassword"
      @cancel="w.cancelAuth"
    />

    <StepBotTokens
      v-if="w.step.value === 'bot-tokens'"
      :loading="w.loading.value"
      :tokens="w.botTokens.value"
      :results="w.botResults.value"
      @update:tokens="w.botTokens.value = $event"
      @submit="w.submitBotTokens"
      @skip="w.skipBotTokens"
      @back="w.backToLogGroup"
    />

    <StepLogGroup
      v-if="w.step.value === 'log-group'"
      :loading="w.loading.value"
      :log-group-id="w.logGroupId.value"
      @update:log-group-id="w.logGroupId.value = $event"
      @submit="w.submitLogGroup"
      @back="w.backToTelegram"
    />

    <StepAdminAccount
      v-if="w.step.value === 'admin-account'"
      :loading="w.loading.value"
      :username="w.adminUsername.value"
      :password="w.adminPassword.value"
      :confirm="w.adminConfirm.value"
      @update:username="w.adminUsername.value = $event"
      @update:password="w.adminPassword.value = $event"
      @update:confirm="w.adminConfirm.value = $event"
      @submit="w.createAdmin"
    />

    <StepFinishing
      v-if="w.step.value === 'finishing' || w.step.value === 'done'"
      :done="w.step.value === 'done'"
      :failure="w.finishFailure.value"
      @retry="w.retryFinishSetup"
    />

    <!-- Loading indicator -->
    <div
      v-if="w.loading.value && w.step.value !== 'finishing'"
      class="mt-4 flex items-center justify-center gap-2 text-sm font-semibold text-slate-400"
    >
      <Loader2 :size="16" class="animate-spin" />
      {{ t('loading') }}
    </div>

    <template #footer>
      <span>{{ t('setup.order_note') }}</span>
    </template>
  </AuthShell>
</template>
