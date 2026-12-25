<script setup lang="ts">
/**
 * BotPoolSection — Bot pool + bot user settings.
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useBotUserSettingsQuery, useSetBotUserSettings } from '../composables/useSettings'

const { t } = useI18n()
const { data: botSettings } = useBotUserSettingsQuery()
const setBotUserMut = useSetBotUserSettings()

const telegramUserId = ref('')
const uploadFolder = ref('TelegramUpload')

watch(
  botSettings,
  (s) => {
    if (s) {
      telegramUserId.value = s.telegram_user_id ?? ''
      uploadFolder.value = s.bot_pool_upload_folder ?? 'TelegramUpload'
    }
  },
  { immediate: true },
)

function save() {
  setBotUserMut.mutate({
    telegram_user_id: telegramUserId.value.trim(),
    bot_pool_upload_folder: uploadFolder.value.trim() || 'TelegramUpload',
  })
}
</script>

<template>
  <div>
    <h3 class="mb-4 text-lg font-semibold">{{ t('bot_user_settings_title') }}</h3>
    <p class="mb-4 text-sm text-slate-500">{{ t('bot_user_settings_desc') }}</p>

    <div class="w-full max-w-3xl space-y-4">
      <div>
        <label class="mb-1 block text-sm font-medium">{{ t('bot_user_telegram_id_label') }}</label>
        <input
          v-model="telegramUserId"
          class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
          placeholder="123456789"
        />
        <p class="mt-1 text-xs text-slate-400">{{ t('bot_user_telegram_id_help') }}</p>
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium">{{
          t('bot_pool_upload_folder_label')
        }}</label>
        <input
          v-model="uploadFolder"
          class="w-full rounded-lg border border-slate-300 px-3 py-2.5 text-sm focus:border-primary-500 focus:outline-none dark:border-slate-600 dark:bg-slate-700"
          placeholder="TelegramUpload"
        />
        <p class="mt-1 text-xs text-slate-400">{{ t('bot_pool_upload_folder_help') }}</p>
      </div>

      <button
        class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
        :disabled="setBotUserMut.isPending.value"
        @click="save"
      >
        {{ t('save_changes') }}
      </button>
      <p v-if="setBotUserMut.isSuccess.value" class="text-sm text-green-600">
        {{ t('toast_bot_user_saved') }}
      </p>
    </div>
  </div>
</template>
