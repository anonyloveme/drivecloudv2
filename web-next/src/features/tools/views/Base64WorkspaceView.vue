<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Cloud, Laptop } from '@lucide/vue'
import { onBeforeRouteLeave } from 'vue-router'
import Base64ToolView from './Base64ToolView.vue'
import Base64VaultView from './Base64VaultView.vue'
const { locale } = useI18n({ useScope: 'global' })
const text = computed(() =>
  locale.value === 'vi'
    ? {
        device: 'Trên thiết bị',
        deviceSub: 'Riêng trong trình duyệt • 10 MiB',
        vault: 'Kho Base64',
        vaultSub: 'Lưu tệp gốc vào Telegram • 50 MiB',
        leave:
          'Có lượt tải kho đang chạy. Hãy chờ hoàn tất hoặc yêu cầu hủy trước khi rời công cụ.',
        running: 'Đang tải',
      }
    : {
        device: 'On this device',
        deviceSub: 'Browser only • 10 MiB',
        vault: 'Base64 vault',
        vaultSub: 'Store original in Telegram • 50 MiB',
        leave:
          'A vault transfer is in progress. Wait for it to finish or request cancellation before leaving.',
        running: 'Transferring',
      },
)
const selected = ref<'device' | 'vault'>('device')
const openedVault = ref(false)
const transfer = ref(false)
const leaveWarning = ref(false)
function select(tab: 'device' | 'vault') {
  selected.value = tab
  if (tab === 'vault') openedVault.value = true
}
function setTransfer(active: boolean) {
  transfer.value = active
  if (!active) leaveWarning.value = false
}
onBeforeRouteLeave(() => {
  if (transfer.value) {
    select('vault')
    leaveWarning.value = true
    return false
  }
  return true
})
</script>

<template>
  <div class="flex h-full min-h-0 w-full min-w-0 flex-col overflow-hidden">
    <div class="shrink-0 space-y-2 px-3 pt-3 md:px-6">
      <div
        class="grid grid-cols-2 gap-1 rounded-2xl border border-slate-200 bg-white p-1.5 dark:border-white/10 dark:bg-slate-900/60"
      >
        <button
          type="button"
          :aria-pressed="selected === 'device'"
          class="workspace-tab"
          :class="
            selected === 'device'
              ? 'bg-primary-600 text-white'
              : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-white/10'
          "
          @click="select('device')"
        >
          <Laptop :size="19" class="shrink-0" /><span class="min-w-0"
            ><strong class="block text-sm">{{ text.device }}</strong
            ><span class="block text-xs font-normal opacity-90">{{ text.deviceSub }}</span></span
          >
        </button>
        <button
          type="button"
          :aria-pressed="selected === 'vault'"
          class="workspace-tab"
          :class="
            selected === 'vault'
              ? 'bg-primary-600 text-white'
              : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-white/10'
          "
          @click="select('vault')"
        >
          <Cloud :size="19" class="shrink-0" /><span class="min-w-0"
            ><strong class="block text-sm">{{ text.vault }}</strong
            ><span class="block text-xs font-normal opacity-90">{{ text.vaultSub }}</span
            ><span
              v-if="transfer"
              class="mt-1 inline-block rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-semibold text-amber-900"
              >{{ text.running }}</span
            ></span
          >
        </button>
      </div>
      <p
        v-if="leaveWarning"
        role="alert"
        class="rounded-lg bg-amber-50 p-2 text-sm text-amber-900 dark:bg-amber-950/40 dark:text-amber-200"
      >
        {{ text.leave }}
      </p>
    </div>
    <div class="min-h-0 min-w-0 flex-1 overflow-hidden">
      <Base64ToolView v-show="selected === 'device'" />
      <Base64VaultView v-if="openedVault" v-show="selected === 'vault'" @transfer="setTransfer" />
    </div>
  </div>
</template>

<style scoped>
.workspace-tab {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  min-height: 56px;
  min-width: 0;
  padding: 0.5rem;
  border-radius: 0.75rem;
  text-align: left;
  overflow-wrap: anywhere;
}
.workspace-tab:focus-visible {
  outline: 2px solid var(--color-primary-500, #3b82f6);
  outline-offset: 2px;
}
@media (max-width: 480px) {
  .workspace-tab {
    flex-direction: column;
    text-align: center;
    gap: 0.25rem;
    min-height: 66px;
  }
}
</style>
