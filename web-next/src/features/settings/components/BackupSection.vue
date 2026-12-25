<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ShieldAlert } from '@lucide/vue'

const { t, locale } = useI18n()
const notice = computed(() => locale.value.startsWith('vi')
  ? {
      heading: 'Tạm ngừng sao lưu và khôi phục cũ',
      detail: 'Bản sao lưu cũ chưa bảo đảm an toàn dữ liệu và khóa mã hóa. Chức năng tự động, sao lưu thủ công và khôi phục trực tiếp đã được tắt để bảo vệ hệ thống.',
      next: 'Chỉ bật lại khi cơ chế sao lưu chia phần, mã hóa và kiểm tra khôi phục riêng biệt được xác minh. Các bản sao lưu cũ không bị xóa.',
    }
  : {
      heading: 'Legacy backup and restore paused',
      detail: 'The previous backup format did not safely protect database contents and encryption keys. Automatic backup, manual backup, and direct restore have been disabled to protect the system.',
      next: 'These actions will remain disabled until encrypted multipart backup and isolated restore validation are verified. Existing backups are not deleted.',
    })
</script>

<template>
  <section>
    <h3 class="mb-4 text-lg font-semibold">{{ t('backup_and_security') }}</h3>
    <div class="flex items-start gap-3 rounded-xl border border-amber-200 bg-amber-50 p-4 dark:border-amber-900/50 dark:bg-amber-950/30" role="status">
      <ShieldAlert :size="22" class="mt-0.5 shrink-0 text-amber-700 dark:text-amber-300" aria-hidden="true" />
      <div class="min-w-0 space-y-2">
        <p class="font-semibold text-amber-900 dark:text-amber-100">{{ notice.heading }}</p>
        <p class="text-sm text-amber-900 dark:text-amber-100">{{ notice.detail }}</p>
        <p class="text-sm text-slate-600 dark:text-slate-300">{{ notice.next }}</p>
      </div>
    </div>
  </section>
</template>