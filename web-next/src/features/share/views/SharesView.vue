<script setup lang="ts">
/**
 * SharesView — trang quản lý share links.
 */
import { useI18n } from 'vue-i18n'
import { Share2, Copy, Check, Trash2, RefreshCw, ExternalLink, Shield } from '@lucide/vue'
import { ref } from 'vue'
import { useSharesQuery, useRevokeShare } from '../composables/useSharesQuery'
import ConfirmActionDialog from '@/shared/components/ConfirmActionDialog.vue'
import PageHero from '@/shared/components/PageHero.vue'
import FileIcon from '@/shared/components/FileIcon.vue'
import type { FileItem } from '@/shared/types'

const { t } = useI18n()
const { files, isLoading, error, refetch } = useSharesQuery()
const revokeMut = useRevokeShare()

const copiedId = ref<number | null>(null)
const showRevokeConfirm = ref(false)
const revokeTarget = ref<FileItem | null>(null)

function getShareLink(file: FileItem): string {
  return `${window.location.origin}/s/${file.share_token}`
}

async function copyLink(file: FileItem) {
  const link = getShareLink(file)
  try {
    await navigator.clipboard.writeText(link)
  } catch {
    const el = document.createElement('textarea')
    el.value = link
    document.body.appendChild(el)
    el.select()
    document.execCommand('copy')
    document.body.removeChild(el)
  }
  copiedId.value = file.id
  setTimeout(() => (copiedId.value = null), 2000)
}

function handleRevokeClick(file: FileItem) {
  revokeTarget.value = file
  showRevokeConfirm.value = true
}

function confirmRevoke() {
  if (!revokeTarget.value) return
  revokeMut.mutate(revokeTarget.value.id, {
    onSuccess: () => {
      showRevokeConfirm.value = false
      revokeTarget.value = null
    },
  })
}

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}
</script>

<template>
  <div class="flex h-full min-w-0 w-full flex-col overflow-hidden">
    <!-- Header -->
    <div class="shrink-0 px-4 pt-4 md:px-6 md:pt-6">
      <PageHero
        :title="t('shared_links_title')"
        :subtitle="t('shared_links')"
        :icon="Share2"
        tone="violet"
        compact
      >
        <template #stats>
          <span class="chip-glass">
            <Share2 :size="12" />
            {{ files.length }} {{ t('items_suffix') }}
          </span>
        </template>
        <template #actions>
          <button class="btn-glass !py-2 max-sm:min-h-11 max-sm:min-w-11" :aria-label="t('refresh')" :title="t('refresh')" @click="refetch()">
            <RefreshCw :size="16" :class="isLoading ? 'animate-spin' : ''" />
            <span class="hidden sm:inline">{{ t('refresh') }}</span>
          </button>
        </template>
      </PageHero>
    </div>

    <!-- Error -->
    <div v-if="error" class="flex flex-1 flex-col items-center justify-center gap-3 p-6">
      <p class="text-sm text-red-500">{{ t('error.load_failed') }}</p>
      <button
        class="flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
        @click="refetch()"
      >
        <RefreshCw :size="16" />
        {{ t('error.retry') }}
      </button>
    </div>

    <!-- Empty -->
    <div
      v-else-if="!isLoading && files.length === 0"
      class="flex flex-1 flex-col items-center justify-center gap-3 p-6"
    >
      <Share2 :size="48" class="text-slate-300 dark:text-slate-600" />
      <p class="text-lg font-medium text-slate-400 dark:text-slate-500">
        {{ t('no_shared_links') }}
      </p>
    </div>

    <!-- Table -->
    <div
      v-else
      class="no-scrollbar m-4 min-h-0 flex-1 overflow-auto rounded-2xl border border-slate-200/80 bg-white p-4 dark:border-white/10 dark:bg-slate-900/60 md:m-6 md:mt-4"
    >
      <!-- Header (desktop only — mobile uses stacked cards) -->
      <div
        class="mb-1 hidden items-center gap-2 border-b border-slate-200 px-3 py-2 text-xs font-semibold uppercase tracking-wider text-slate-400 dark:border-slate-700 xl:grid"
        style="grid-template-columns: minmax(0, 1fr) minmax(0, clamp(140px, 22vw, 300px)) 88px 100px"
      >
        <span>{{ t('files.name') }}</span>
        <span>{{ t('link_share') }}</span>
        <span class="text-center">{{ t('view_count') }}</span>
        <span></span>
      </div>

      <!-- Loading -->
      <div v-if="isLoading" class="space-y-1">
        <div
          v-for="n in 5"
          :key="n"
          class="h-12 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800"
        />
      </div>

      <!-- Rows: stacked cards on mobile, grid on sm+ -->
      <div
        v-for="file in files"
        :key="file.id"
        class="group flex flex-col gap-2 rounded-lg px-3 py-3 transition-colors hover:bg-slate-50 dark:hover:bg-slate-800/50 xl:grid xl:items-center xl:py-2.5"
        style="grid-template-columns: minmax(0, 1fr) minmax(0, clamp(140px, 22vw, 300px)) 88px 100px"
      >
        <!-- Name + actions (row 1 on mobile) -->
        <div class="flex min-w-0 items-center gap-2">
          <FileIcon
            :folder="file.is_folder"
            :mime="file.mime_type"
            :filename="file.filename"
            size="sm"
          />
          <div class="min-w-0 flex-1">
            <p class="truncate text-sm font-medium">{{ file.filename }}</p>
            <p class="text-xs text-slate-400">
              {{ file.is_folder ? t('files.folder') : formatBytes(file.size) }}
              <span v-if="file.has_share_password" class="ml-1 inline-flex items-center gap-0.5">
                <Shield :size="10" /> {{ t('protected_content') }}
              </span>
            </p>
          </div>
          <!-- Actions sit next to the name on mobile so they stay reachable -->
          <div class="flex shrink-0 items-center gap-1 xl:hidden">
            <button
              class="grid size-11 place-items-center rounded-md text-slate-400 transition-colors hover:bg-slate-100 hover:text-primary-500 dark:hover:bg-slate-700"
              :title="t('copy_share_link')" :aria-label="t('copy_share_link')"
              @click="copyLink(file)"
            >
              <Check v-if="copiedId === file.id" :size="16" class="text-green-500" />
              <Copy v-else :size="16" />
            </button>
            <button
              class="grid size-11 place-items-center rounded-md text-slate-400 transition-colors hover:bg-slate-100 hover:text-red-500 dark:hover:bg-slate-700"
              :title="t('revoke_link')" :aria-label="t('revoke_link')"
              @click="handleRevokeClick(file)"
            >
              <Trash2 :size="16" />
            </button>
          </div>
        </div>

        <!-- Link -->
        <div class="flex min-w-0 items-center gap-1">
          <a
            :href="getShareLink(file)"
            target="_blank"
            class="flex min-w-0 items-center gap-1 truncate text-sm text-primary-600 hover:underline dark:text-primary-400"
          >
            <ExternalLink :size="12" class="shrink-0" />
            <span class="truncate">/s/{{ file.share_token?.slice(0, 8) }}...</span>
          </a>
          <span class="shrink-0 text-xs text-slate-400 xl:hidden">
            · {{ file.share_views }} {{ t('view_count') }}
          </span>
        </div>

        <!-- Views (desktop only) -->
        <span class="hidden text-center text-sm text-slate-500 xl:block">{{ file.share_views }}</span>

        <!-- Actions (desktop only) -->
        <div class="hidden items-center gap-1 xl:flex">
          <button
            class="grid size-11 place-items-center rounded-md text-slate-400 transition-colors hover:bg-slate-100 hover:text-primary-500 dark:hover:bg-slate-700"
            :title="t('copy_share_link')" :aria-label="t('copy_share_link')"
            @click="copyLink(file)"
          >
            <Check v-if="copiedId === file.id" :size="14" class="text-green-500" />
            <Copy v-else :size="14" />
          </button>
          <button
            class="grid size-11 place-items-center rounded-md text-slate-400 transition-colors hover:bg-slate-100 hover:text-red-500 dark:hover:bg-slate-700"
            :title="t('revoke_link')" :aria-label="t('revoke_link')"
            @click="handleRevokeClick(file)"
          >
            <Trash2 :size="14" />
          </button>
        </div>
      </div>
    </div>

    <!-- Confirm revoke dialog -->
    <ConfirmActionDialog
      :open="showRevokeConfirm"
      :title="t('revoke_confirm_title')"
      :message="t('revoke_confirm_msg')"
      :confirm-label="t('revoke_link')"
      variant="danger"
      @close="showRevokeConfirm = false"
      @confirm="confirmRevoke"
    />
  </div>
</template>
