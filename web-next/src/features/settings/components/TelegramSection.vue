<script setup lang="ts">
/**
 * TelegramSection — Telegram connection status + bot pool management.
 * Hiển thị trong Settings cho post-setup reconfig.
 */
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { RefreshCw, Plus, Bot, Trash2 } from '@lucide/vue'
import { api } from '@/shared/api/apiClient'

const { t } = useI18n()

interface SystemStatus {
  authorized: boolean
  ready: boolean
  running: boolean
}

const status = ref<SystemStatus | null>(null)
const loading = ref(false)

// Danh sách bot đã thêm (id + token đã che). Backend trả ở /api/settings/admin.
interface BotInfo {
  id: string
  masked: string
}
const bots = ref<BotInfo[]>([])

// Đang xoá bot nào (id) và đang xác nhận xoá bot nào
const deletingId = ref('')
const confirmId = ref('')

/**
 * Xoá một bot khỏi pool.
 * Backend không có endpoint xoá riêng: pool được dựng lại từ danh sách token ở
 * `bot_tokens`. Nên xoá = gửi lại danh sách token CÒN LẠI vào /api/settings/bot-pool.
 * Cần token đầy đủ để gửi lại, mà UI chỉ có bản che -> lấy từ /api/settings/admin
 * (trường bot_tokens) rồi lọc bỏ bot cần xoá.
 */
async function deleteBot(id: string) {
  deletingId.value = id
  saveResult.value = ''
  try {
    const full = await api.get<{ bot_tokens?: string }>('/api/settings/admin')
    const all = (full.bot_tokens ?? '')
      .split(',')
      .map((t) => t.trim())
      .filter(Boolean)
    const kept = all.filter((t) => t.split(':')[0] !== id)

    if (kept.length === all.length) {
      saveResult.value = t('bot_not_found')
      return
    }

    await api.post('/api/settings/bot-pool', {
      tokens: kept,
      admin_ids: '',
      upload_folder: '',
    })
    // Nếu vừa xoá bot cuối cùng, bot_tokens rỗng -> backend nhận mảng rỗng
    saveResult.value = t('bot_deleted', { id })
    confirmId.value = ''
    await Promise.all([fetchStatus(), fetchBots()])
  } catch {
    saveResult.value = t('error.load_failed')
  } finally {
    deletingId.value = ''
  }
}

async function fetchBots() {
  try {
    const s = await api.get<{ bots?: BotInfo[]; bot_count?: number }>('/api/settings/admin')
    bots.value = s.bots ?? []
  } catch {
    /* ignore */
  }
}

// Bot pool
const botTokens = ref('')
const saving = ref(false)
const saveResult = ref('')

async function fetchStatus() {
  loading.value = true
  try {
    status.value = await api.get<SystemStatus>('/api/system/status')
  } catch {
    /* ignore */
  } finally {
    loading.value = false
  }
}

async function saveBotPool() {
  const tokens = botTokens.value
    .split('\n')
    .map((t) => t.trim())
    .filter(Boolean)
  if (tokens.length === 0) return

  saving.value = true
  saveResult.value = ''
  try {
    const resp = await api.post<{
      results: Array<{ token: string; status: string; error?: string }>
    }>('/api/settings/bot-pool', { tokens, admin_ids: '', upload_folder: '' })
    const successCount = resp.results?.filter((r) => r.status === 'success').length ?? 0
    saveResult.value = t('setup.bots_saved', { n: successCount })
    botTokens.value = ''
    // Refresh existing tokens
    await Promise.all([fetchStatus(), fetchBots()])
  } catch {
    saveResult.value = t('error.load_failed')
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  fetchStatus()
  fetchBots()
})
</script>

<template>
  <div class="space-y-6">
    <h3 class="text-lg font-semibold">{{ t('setup.telegram_section') }}</h3>

    <!-- Connection status -->
    <div class="rounded-lg border border-slate-200 p-4 dark:border-slate-700">
      <div class="flex items-center justify-between">
        <div class="flex items-center gap-3">
          <div
            class="h-3 w-3 rounded-full"
            :class="
              status?.ready ? 'bg-green-500' : status?.authorized ? 'bg-amber-500' : 'bg-red-500'
            "
          />
          <div>
            <p class="text-sm font-medium">
              {{
                status?.ready
                  ? t('setup.tg_connected')
                  : status?.authorized
                    ? t('setup.tg_authorized_not_ready')
                    : t('setup.tg_not_connected')
              }}
            </p>
            <p v-if="status" class="text-xs text-slate-400">
              authorized: {{ status.authorized }} · ready: {{ status.ready }} · running:
              {{ status.running }}
            </p>
          </div>
        </div>
        <button
          class="rounded-lg p-2 text-slate-400 hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-700"
          @click="fetchStatus"
        >
          <RefreshCw :size="16" :class="{ 'animate-spin': loading }" />
        </button>
      </div>
    </div>

    <!-- Danh sách bot đã thêm -->
    <div class="rounded-lg border border-slate-200 p-4 dark:border-slate-700">
      <div class="mb-3 flex items-center justify-between">
        <h4 class="flex items-center gap-2 text-sm font-medium">
          <Bot :size="15" />
          {{ t('bot_pool_list') }}
          <span
            class="rounded-full bg-slate-100 px-2 py-0.5 text-[11px] font-bold text-slate-600 dark:bg-white/10 dark:text-slate-300"
          >
            {{ bots.length }}
          </span>
        </h4>
      </div>
      <p v-if="bots.length === 0" class="text-xs text-slate-400">
        {{ t('bot_pool_empty') }}
      </p>
      <ul v-else class="space-y-1.5">
        <li
          v-for="b in bots"
          :key="b.id"
          class="flex items-center justify-between gap-2 rounded-lg bg-slate-50 px-3 py-2 dark:bg-white/5"
        >
          <span class="font-mono text-xs text-slate-700 dark:text-slate-200">{{ b.id }}</span>
          <span class="ml-auto font-mono text-xs text-slate-400">{{ b.masked }}</span>

          <!-- Bước 2: xác nhận xoá -->
          <template v-if="confirmId === b.id">
            <button
              class="rounded-md bg-red-600 px-2.5 py-1 text-[11px] font-semibold text-white hover:bg-red-700 disabled:opacity-50"
              :disabled="deletingId === b.id"
              @click="deleteBot(b.id)"
            >
              {{ deletingId === b.id ? t('deleting') : t('confirm_delete') }}
            </button>
            <button
              class="rounded-md px-2 py-1 text-[11px] font-medium text-slate-500 hover:bg-slate-200 dark:hover:bg-white/10"
              :disabled="deletingId === b.id"
              @click="confirmId = ''"
            >
              {{ t('cancel') }}
            </button>
          </template>

          <!-- Bước 1: nút xoá -->
          <button
            v-else
            class="rounded-md p-1.5 text-slate-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-500/10"
            :title="t('delete_bot')"
            :aria-label="t('delete_bot')"
            @click="confirmId = b.id"
          >
            <Trash2 :size="14" />
          </button>
        </li>
      </ul>
    </div>

    <!-- Bot pool management -->
    <div>
      <h4 class="mb-2 text-sm font-medium">{{ t('setup.manage_bots') }}</h4>
      <p class="mb-3 text-xs text-slate-400">{{ t('setup.manage_bots_desc') }}</p>

      <textarea
        v-model="botTokens"
        rows="3"
        class="mb-2 w-full rounded-lg border border-slate-300 px-3 py-2 text-sm font-mono focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
        placeholder="123456:ABC-DEF..."
      />

      <div class="flex items-center gap-3">
        <button
          class="flex items-center gap-1.5 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
          :disabled="saving || !botTokens.trim()"
          @click="saveBotPool"
        >
          <Plus :size="14" />
          {{ t('setup.add_bots') }}
        </button>
        <span v-if="saveResult" class="text-sm text-green-600 dark:text-green-400">
          {{ saveResult }}
        </span>
      </div>
    </div>
  </div>
</template>
