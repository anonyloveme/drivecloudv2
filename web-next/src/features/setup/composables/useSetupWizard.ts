/**
 * useSetupWizard — state machine cho setup wizard.
 *
 * Thứ tự bắt buộc:
 *   API config → Telegram auth → Log Group → Bot tokens → Admin account → Restart
 *
 * Backend chỉ cho phép verify-bots khi chưa có admin (hoặc khi phiên hiện tại
 * chính là admin), nên admin phải được tạo SAU bước xác minh bot + log group.
 */
import { ref, computed, onUnmounted } from 'vue'
import {
  getSystemStatus,
  setupConfig,
  setupTGPhone,
  setupTGQR,
  setupTGCode,
  setupTGPassword,
  setupTGCancel,
  setupTGStatus,
  setupVerifyBots,
  setupTestLogGroup,
  setupRestart,
  setupCreateAdmin,
  type SystemStatus,
  type TGStatus,
  type BotVerifyResult,
} from '../api/setupApi'
import { invalidateSystemStatus } from '@/app/router'

export type WizardStep =
  | 'api-config'
  | 'login-method'
  | 'phone-input'
  | 'qr-scan'
  | 'otp-code'
  | 'two-factor'
  | 'bot-tokens'
  | 'log-group'
  | 'admin-account'
  | 'finishing'
  | 'done'

export function useSetupWizard() {
  const step = ref<WizardStep>('api-config')
  const loading = ref(false)
  const error = ref('')
  const systemStatus = ref<SystemStatus | null>(null)
  const tgStatus = ref<TGStatus | null>(null)
  const transientError = ref('')
  const finishFailure = ref<'' | 'restart' | 'timeout'>('')
 const qrError = ref('')

  // API config state
  const apiId = ref('')
  const apiHash = ref('')
  const siteUrl = ref('')
  const hasDefaultApi = ref(false)

  // Telegram auth state
  const phone = ref('')
  const otpCode = ref('')
  const twoFactorPassword = ref('')

  // Bot tokens
  const botTokens = ref('')
  const botResults = ref<BotVerifyResult[]>([])

  // Log group
  const logGroupId = ref('')

  // Admin account (created last)
  const adminUsername = ref('')
  const adminPassword = ref('')
  const adminConfirm = ref('')

  // Polling
  let pollTimer: ReturnType<typeof setInterval> | null = null
 let pollGeneration=0
 let pollPending=false
 let qrDeadline:ReturnType<typeof setTimeout>|null=null
 let pollAbort:AbortController|null=null
  let finishAbort: AbortController | undefined

  // ── Computed ──
  const currentAuthState = computed(() => tgStatus.value?.authState ?? 'none')
  const isAuthorized = computed(() => tgStatus.value?.authorized ?? false)
  const systemReady = computed(() => systemStatus.value?.ready ?? false)

  // ── Fetch system status ──
  async function fetchSystemStatus() {
    try {
      const status = await getSystemStatus()
      systemStatus.value = status
      hasDefaultApi.value = status.has_default_api
      if (status.log_group_id) logGroupId.value = status.log_group_id

      // Admin exists but this session is not the admin → SPA login.
      if (status.admin_exists && status.is_admin === false) {
        window.location.href = '/v2/login'
        return
      }

      if (status.ready) {
        if (status.authenticated === false) {
          window.location.href = '/v2/login'
          return
        }
        step.value = 'done'
        return
      }

      // Resuming after a previous Telegram login: skip API/auth steps.
      // Log Group is verified before bot tokens (agents order).
      if (status.authorized) step.value = 'log-group'
    } catch (e: unknown) {
      const status = (e as { status?: number }).status
      if (status === 401 || status === 403) {
        window.location.href = '/v2/login'
      }
    }
  }

  // ── Step 1: API Config ──
  async function submitApiConfig() {
    loading.value = true
    error.value = ''
    try {
      await setupConfig({
        apiId: apiId.value,
        apiHash: apiHash.value,
        siteUrl: siteUrl.value,
      })
      step.value = 'login-method'
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'config_failed'
    } finally {
      loading.value = false
    }
  }

  async function useDefaultApi() {
    loading.value = true
    error.value = ''
    try {
      await setupConfig({ restoreDefault: true, siteUrl: siteUrl.value })
      step.value = 'login-method'
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'config_failed'
    } finally {
      loading.value = false
    }
  }

  // ── Step 2: Login method ──
  function selectPhoneLogin() {
    step.value = 'phone-input'
  }

  async function selectQRLogin() {
    stopPolling()
    loading.value = true
    error.value = ''
    qrError.value=''
    tgStatus.value=null
    step.value='qr-scan'
    const generation=pollGeneration
    try {
      await setupTGQR(AbortSignal.timeout(15000))
      if(generation!==pollGeneration)return
      loading.value=false
      startPolling()
    } catch (e: unknown) {
      if(generation!==pollGeneration)return
      const status=(e as {status?:number}).status
      qrError.value=status===403?'SETUP_SESSION_REQUIRED':'NETWORK_UNAVAILABLE'
    } finally {
      if(generation===pollGeneration)loading.value = false
    }
  }

  async function editApiCredentials(){
    await cancelAuth()
    step.value='api-config'
  }

  // ── Step 3: Phone → OTP ──
  async function submitPhone() {
    if (!phone.value.trim()) return
    loading.value = true
    error.value = ''
    try {
      await setupTGPhone(phone.value.trim())
      step.value = 'otp-code'
      startPolling()
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'phone_failed'
    } finally {
      loading.value = false
    }
  }

  // ── Step 4: OTP code ──
  async function submitCode() {
    if (!otpCode.value.trim()) return
    loading.value = true
    error.value = ''
    transientError.value = ''
    try {
      await setupTGCode(otpCode.value.trim())
      // Polling detects the authState change.
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'code_failed'
    } finally {
      loading.value = false
    }
  }

  // ── Step 5: 2FA ──
  async function submitPassword() {
    if (!twoFactorPassword.value) return
    loading.value = true
    error.value = ''
    transientError.value = ''
    try {
      await setupTGPassword(twoFactorPassword.value)
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'password_failed'
    } finally {
      loading.value = false
    }
  }

  // ── Step order: API → Telegram → **Log Group** → **Bot tokens** → Admin ──

  // ── Log group (required for system ready) — runs BEFORE bot tokens ──
  async function submitLogGroup() {
    if (!logGroupId.value.trim()) return

    loading.value = true
    error.value = ''
    try {
      await setupTestLogGroup(logGroupId.value.trim())
      if (systemStatus.value) {
        systemStatus.value.log_group_id = logGroupId.value.trim()
      }
      step.value = 'bot-tokens'
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'log_group_failed'
    } finally {
      loading.value = false
    }
  }

  function backToLogGroup() {
    error.value = ''
    step.value = 'log-group'
  }

  function backToTelegram() {
    error.value = ''
    step.value = 'login-method'
  }

  // ── Bot tokens (optional) — after log group ──
  async function submitBotTokens() {
    const tokens = botTokens.value
      .split('\n')
      .map((token) => token.trim())
      .filter(Boolean)

    if (tokens.length === 0) {
      await afterBotsVerified()
      return
    }

    loading.value = true
    error.value = ''
    try {
      const resp = await setupVerifyBots(tokens)
      botResults.value = resp.results ?? []
      const hasSuccess = botResults.value.some((result) => result.status === 'success')
      if (hasSuccess) {
        await afterBotsVerified()
      } else {
        error.value = 'All bot tokens failed verification'
      }
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'verify_failed'
    } finally {
      loading.value = false
    }
  }

  async function skipBotTokens() {
    await afterBotsVerified()
  }

  async function afterBotsVerified() {
    error.value = ''
    if (systemStatus.value?.admin_exists) {
      // Resuming an existing admin: no account step, restart to finish.
      await finishSetup()
      return
    }
    step.value = 'admin-account'
  }

  // ── Step 8: Admin account (only after bots + log group) ──
  async function createAdmin() {
    if (!adminUsername.value.trim() || !adminPassword.value) return

    loading.value = true
    error.value = ''
    try {
      const resp = await setupCreateAdmin(adminUsername.value.trim(), adminPassword.value)
      if (resp.status !== 'success') {
        error.value = resp.error || 'account_failed'
        return
      }

      if (systemStatus.value) {
        systemStatus.value.admin_exists = true
        systemStatus.value.authenticated = true
        systemStatus.value.is_admin = true
      }
      invalidateSystemStatus()
      await finishSetup()
    } catch (e: unknown) {
      error.value = (e as { body?: { error?: string } }).body?.error ?? 'account_failed'
    } finally {
      loading.value = false
    }
  }

  // ── Step 9: Finish ──
  async function finishSetup(restart = true) {
    if (finishAbort) return
    const controller = new AbortController()
    finishAbort = controller
    step.value = 'finishing'
    loading.value = true
    error.value = ''
    finishFailure.value = ''
    try {
      if (restart) {
        try {
          await setupRestart(AbortSignal.any([controller.signal, AbortSignal.timeout(8000)]))
        } catch {
          if (!controller.signal.aborted) finishFailure.value = 'restart'
          return
        }
      }
      const ready = await pollUntilReady(controller.signal)
      if (controller.signal.aborted) return
      if (!ready) {
        finishFailure.value = 'timeout'
        return
      }
      invalidateSystemStatus()
      step.value = 'done'
    } finally {
      finishAbort = undefined
      loading.value = false
    }
  }

  async function retryFinishSetup() {
    await finishSetup(finishFailure.value === 'restart')
  }

  // ── Cancel ──
  async function cancelAuth() {
    stopPolling()
    loading.value=false
    try {
      await setupTGCancel()
    } catch {
      /* ignore */
    }
    step.value = 'login-method'
    tgStatus.value = null
    transientError.value = ''
    qrError.value=''
    error.value = ''
  }

  // ── Polling ──
  function startPolling() {
    stopPolling()
    const generation=pollGeneration
    if(step.value==='qr-scan'){
      qrDeadline=setTimeout(()=>{
        if(generation===pollGeneration && step.value==='qr-scan' && !tgStatus.value?.qr_url){
          qrError.value='QR_TIMEOUT';stopPolling()
        }
      },50000)
    }
    pollTimer=setInterval(()=>void pollTGStatus(generation),2000)
    void pollTGStatus(generation)
  }
  function stopPolling() {
    pollGeneration++
    if(pollTimer)clearInterval(pollTimer)
    if(qrDeadline)clearTimeout(qrDeadline)
    pollTimer=null;qrDeadline=null
    pollAbort?.abort();pollAbort=null;pollPending=false
  }
  async function pollTGStatus(generation:number) {
    if(generation!==pollGeneration||pollPending)return
    pollPending=true
    const controller=new AbortController()
    pollAbort=controller
    const deadline=setTimeout(()=>controller.abort(),8000)
    try {
      const status=await setupTGStatus(controller.signal)
      if(generation!==pollGeneration)return
      tgStatus.value=status
      transientError.value=status.transient_error??''
      if(status.error){
        const codes=['API_ID_INVALID','API_HASH_INVALID','API_ID_PUBLISHED_FLOOD','NETWORK_UNAVAILABLE','QR_TIMEOUT','FLOOD_WAIT','AUTH_FAILED','USER_CANCELLED','SESSION_REPLACED']
        const safe=codes.includes(status.error)?status.error:'AUTH_FAILED'
        if(step.value==='qr-scan')qrError.value=safe
        else error.value=safe
        stopPolling();return
      }
      if(status.authorized||status.authState==='success'){
        stopPolling();step.value='log-group'
      }else if(status.authState==='password'||status.authState==='password_error'){
        step.value='two-factor'
        if(qrDeadline){clearTimeout(qrDeadline);qrDeadline=null}
      }else if(status.authState==='code'||status.authState==='code_error'){
        step.value='otp-code'
      }else if(status.qr_url&&qrDeadline){
        clearTimeout(qrDeadline);qrDeadline=null
      }
    }catch(e:unknown){
      if(generation!==pollGeneration)return
      if((e as {status?:number}).status===403){
        if(step.value==='qr-scan')qrError.value='SETUP_SESSION_REQUIRED'
        else error.value='SETUP_SESSION_REQUIRED'
        stopPolling()
      }
    }finally{
      clearTimeout(deadline)
      if(generation===pollGeneration){pollPending=false;pollAbort=null}
    }
  }

  async function pollUntilReady(signal: AbortSignal): Promise<boolean> {
    const deadline = Date.now() + 60000
    while (!signal.aborted && Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 1500))
      const remaining = deadline - Date.now()
      if (signal.aborted || remaining <= 0) break
      try {
        const status = await getSystemStatus(AbortSignal.any([signal, AbortSignal.timeout(Math.min(3500, remaining))]))
        if (signal.aborted) return false
        systemStatus.value = status
        if (status.ready) return true
      } catch {
        /* server is restarting */
      }
    }
    return false
  }

  onUnmounted(() => {
    stopPolling()
    finishAbort?.abort()
  })

  return {
    // State
    step,
    loading,
    error,
    systemStatus,
    tgStatus,
    transientError,
    qrError,
    editApiCredentials,
    currentAuthState,
    isAuthorized,
    systemReady,
    // API config
    apiId,
    apiHash,
    siteUrl,
    hasDefaultApi,
    submitApiConfig,
    useDefaultApi,
    // Login method
    selectPhoneLogin,
    selectQRLogin,
    // Phone
    phone,
    submitPhone,
    // OTP
    otpCode,
    submitCode,
    // 2FA
    twoFactorPassword,
    submitPassword,
    // Bots
    botTokens,
    botResults,
    submitBotTokens,
    skipBotTokens,
    backToLogGroup,
    // Log group
    logGroupId,
    submitLogGroup,
    backToTelegram,
    // Admin account
    adminUsername,
    adminPassword,
    adminConfirm,
    createAdmin,
    // Cancel
    cancelAuth,
    // System
    fetchSystemStatus,
    retryFinishSetup,
    finishFailure,
  }
}
