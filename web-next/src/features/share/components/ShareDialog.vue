<script setup lang="ts">
/**
 * ShareDialog — dialog tạo/chia sẻ link cho 1 file.
 * Hiển thị link public, nút copy, và nút revoke.
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { X, Copy, Check, Link, ExternalLink, Shield } from '@lucide/vue'
import { useCreateShare } from '../composables/useSharesQuery'
import type { FileItem } from '@/shared/types'

const props = defineProps<{
  open: boolean
  file: FileItem | null
}>()

const emit = defineEmits<{
  close: []
}>()

const { t } = useI18n()
const createShareMut = useCreateShare()

const shareLink = ref('')
const directLink = ref('')
const copied = ref(false)
const password = ref('')
const showPasswordField = ref(false)
/**
 * Hạn dùng của link, tính bằng GIỜ. 0 = không hết hạn.
 *
 * Mặc định để 0 (không hết hạn) cho giống hành vi cũ — người dùng không bị bất ngờ
 * khi link tự chết. Ai cần bảo mật thì tự chọn.
 */
const expiresIn = ref(0)
const EXPIRY_OPTIONS = [
  { hours: 0, key: 'share_expiry_never' },
  { hours: 1, key: 'share_expiry_1h' },
  { hours: 24, key: 'share_expiry_24h' },
  { hours: 168, key: 'share_expiry_7d' },
  { hours: 720, key: 'share_expiry_30d' },
]

// Khi dialog mở, tạo share link nếu chưa có
watch(
  () => props.open,
  async (isOpen) => {
    if (isOpen && props.file) {
      copied.value = false
      password.value = ''
      showPasswordField.value = false
      expiresIn.value = 0

      if (props.file.share_token) {
        // Đã có share link — hiển thị luôn
        shareLink.value = `${window.location.origin}/s/${props.file.share_token}`
        if (props.file.direct_token) {
          directLink.value = `${window.location.origin}/dl/${props.file.direct_token}`
        }
      } else {
        // KHÔNG tạo ngay: phải để người dùng chọn hạn dùng (và mật khẩu) trước.
        // Tạo tự động khi mở dialog thì các lựa chọn đó vĩnh viễn không dùng được.
        shareLink.value = ''
        directLink.value = ''
      }
    }
  },
)

async function createShareLink() {
  if (!props.file) return

  createShareMut.mutate(
    { id: props.file.id, password: password.value || undefined, expiresIn: expiresIn.value },
    {
      onSuccess: (data) => {
        shareLink.value = `${window.location.origin}/s/${data.share_token}`
        if (data.direct_token) {
          directLink.value = `${window.location.origin}/dl/${data.direct_token}`
        }
      },
    },
  )
}

async function copyToClipboard(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
    setTimeout(() => (copied.value = false), 2000)
  } catch {
    // Fallback
    const el = document.createElement('textarea')
    el.value = text
    document.body.appendChild(el)
    el.select()
    document.execCommand('copy')
    document.body.removeChild(el)
    copied.value = true
    setTimeout(() => (copied.value = false), 2000)
  }
}

function submitWithPassword() {
  createShareLink()
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/40"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-md rounded-2xl bg-white p-6 shadow-xl dark:bg-slate-800">
        <!-- Header -->
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <Link :size="20" class="text-primary-500" />
            <h2 class="text-lg font-semibold">{{ t('share_modal_title') }}</h2>
          </div>
          <button
            class="rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            <X :size="18" />
          </button>
        </div>

        <!-- File name -->
        <p class="mb-4 text-sm text-slate-600 dark:text-slate-300">
          {{ t('share_modal_file') }} <span class="font-medium">{{ file?.filename }}</span>
        </p>

        <!-- Hạn dùng (chỉ chọn được TRƯỚC khi tạo link) -->
        <div v-if="!shareLink && !file?.share_token" class="mb-4">
          <label class="mb-1.5 block text-xs font-semibold text-slate-500 dark:text-slate-400">
            {{ t('share_expiry_label') }}
          </label>
          <div class="flex flex-wrap gap-1.5">
            <button
              v-for="opt in EXPIRY_OPTIONS"
              :key="opt.hours"
              class="min-h-11 rounded-lg px-3 py-1.5 text-xs font-semibold transition sm:min-h-0"
              :class="
                expiresIn === opt.hours
                  ? 'bg-primary-600 text-white'
                  : 'bg-slate-100 text-slate-600 hover:bg-slate-200 dark:bg-slate-700 dark:text-slate-300 dark:hover:bg-slate-600'
              "
              :aria-pressed="expiresIn === opt.hours"
              @click="expiresIn = opt.hours"
            >
              {{ t(opt.key) }}
            </button>
          </div>
          <p v-if="expiresIn > 0" class="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
            {{ t('share_expiry_hint') }}
          </p>
        </div>

        <!-- Password toggle (before creating) -->
        <div v-if="!shareLink && !file?.share_token" class="mb-4">
          <label class="flex items-center gap-2 text-sm">
            <input v-model="showPasswordField" type="checkbox" class="rounded border-slate-300" />
            <Shield :size="14" class="text-slate-400" />
            {{ t('share_password_enable') }}
          </label>
          <div v-if="showPasswordField" class="mt-2">
            <input
              v-model="password"
              type="password"
              :placeholder="t('share_password_placeholder')"
              class="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
              @keydown.enter="submitWithPassword"
            />
          </div>
          <!-- Luôn có nút tạo: người dùng phải chủ động tạo SAU khi đã chọn hạn/mật khẩu -->
          <button
            class="mt-3 min-h-11 w-full rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 sm:min-h-0"
            :disabled="createShareMut.isPending.value"
            @click="submitWithPassword"
          >
            {{ t('share_create_btn') }}
          </button>
        </div>

        <!-- Loading -->
        <div v-if="createShareMut.isPending.value" class="py-4 text-center">
          <p class="text-sm text-slate-500">{{ t('loading') }}</p>
        </div>

        <!-- Share link -->
        <div v-else-if="shareLink" class="space-y-3">
          <!-- Public link -->
          <div>
            <label class="mb-1 block text-xs font-medium text-slate-500">
              {{ t('link_share') }}
            </label>
            <div class="flex items-center gap-2">
              <input
                :value="shareLink"
                readonly
                class="flex-1 rounded-lg border border-slate-200 bg-slate-50 px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-900"
              />
              <button
                class="flex items-center gap-1.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors"
                :class="
                  copied
                    ? 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-300'
                    : 'bg-primary-100 text-primary-700 hover:bg-primary-200 dark:bg-primary-900/30 dark:text-primary-300'
                "
                @click="copyToClipboard(shareLink)"
              >
                <Check v-if="copied" :size="14" />
                <Copy v-else :size="14" />
                {{ copied ? t('done') : t('copy') }}
              </button>
            </div>
          </div>

          <!-- Direct link (files only, not folders) — power feature, collapsed -->
          <details v-if="directLink" class="rounded-lg bg-slate-50 dark:bg-slate-800/50">
            <summary class="cursor-pointer select-none px-3 py-2 text-xs font-medium text-slate-500">
              {{ t('link_direct') }}
            </summary>
            <div class="flex items-center gap-2 px-3 pb-3">
              <input
                :value="directLink"
                readonly
                class="flex-1 rounded-lg border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-900"
              />
              <button
                class="flex items-center gap-1.5 rounded-lg bg-slate-100 px-3 py-2 text-sm font-medium text-slate-700 hover:bg-slate-200 dark:bg-slate-700 dark:text-slate-300 dark:hover:bg-slate-600"
                @click="copyToClipboard(directLink)"
              >
                <Copy :size="14" />
                {{ t('copy') }}
              </button>
            </div>
          </details>

          <!-- Open in new tab -->
          <a
            :href="shareLink"
            target="_blank"
            class="inline-flex items-center gap-1.5 text-sm text-primary-600 hover:underline dark:text-primary-400"
          >
            <ExternalLink :size="14" />
            {{ t('share_open') }}
          </a>
        </div>

        <!-- Actions -->
        <div class="mt-4 flex justify-end">
          <button
            class="rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            {{ t('close') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
