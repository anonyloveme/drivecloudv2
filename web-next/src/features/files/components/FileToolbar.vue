<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { CheckSquare, Download, LayoutGrid, LayoutList, Loader2, Search, Trash2, X } from '@lucide/vue'

defineProps<{
  viewMode: 'list' | 'grid'
  selectedCount: number
  search: string
  /** Số mục đang hiển thị — 0 thì ẩn nút "Chọn tất cả". */
  totalCount: number
  /** Đang nén ZIP nhiều mục — nút Download hiện trạng thái để không bấm lại. */
  isZipping?: boolean
}>()

const emit = defineEmits<{
  'update:viewMode': [mode: 'list' | 'grid']
  'update:search': [value: string]
  downloadSelected: []
  deleteSelected: []
  clearSelection: []
  selectAll: []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="flex w-full flex-wrap items-center gap-2">
    <!-- Bulk selection bar -->
    <template v-if="selectedCount > 0">
      <span class="chip bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-300">
        {{ t('files.n_selected', { n: selectedCount }) }}
      </span>
      <button
        class="btn-soft min-h-11 max-sm:min-w-11 !px-3 !py-1.5 text-xs sm:min-h-0"
        :disabled="isZipping"
        :aria-busy="isZipping"
        :aria-label="isZipping ? t('files.zipping') : t('download')"
        :title="isZipping ? t('files.zipping') : t('download')"
        @click="emit('downloadSelected')"
      >
        <Loader2 v-if="isZipping" :size="14" class="animate-spin" />
        <Download v-else :size="14" />
        <span class="hidden sm:inline">{{ isZipping ? t('files.zipping') : t('download') }}</span>
      </button>
      <button
        class="btn-danger min-h-11 max-sm:min-w-11 !px-3 !py-1.5 text-xs sm:min-h-0"
        :aria-label="t('delete')"
        :title="t('delete')"
        @click="emit('deleteSelected')"
      >
        <Trash2 :size="14" />
        <span class="hidden sm:inline">{{ t('delete') }}</span>
      </button>
      <button
        class="icon-btn !h-11 !w-11 sm:!h-8 sm:!w-8"
        :title="t('clear')"
        :aria-label="t('clear')"
        @click="emit('clearSelection')"
      >
        <X :size="15" />
      </button>
    </template>

    <!-- Search -->
    <template v-else>
      <div class="relative min-w-0 flex-1 sm:max-w-xs">
        <Search
          :size="15"
          class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-slate-400"
        />
        <input
          :value="search"
          type="text"
          :placeholder="t('search_placeholder')"
          :aria-label="t('search_placeholder')"
          class="field-sm max-sm:min-h-11 !rounded-xl !py-2 !pl-9 !pr-8"
          @input="emit('update:search', ($event.target as HTMLInputElement).value)"
        />
        <button
          v-if="search"
          class="absolute right-2 top-1/2 -translate-y-1/2 rounded-md p-0.5 text-slate-400 hover:text-slate-700 dark:hover:text-white"
          :title="t('clear')"
          :aria-label="t('clear')"
          @click="emit('update:search', '')"
        >
          <X :size="14" />
        </button>
      </div>

      <!-- Chọn tất cả: v1 chỉ có tick từng ô, không có nút này -->
      <button
        v-if="totalCount > 0"
        class="btn-soft min-h-11 max-sm:min-w-11 !px-3 !py-1.5 text-xs sm:min-h-0"
        :title="t('files.select_all')"
        :aria-label="t('files.select_all')"
        @click="emit('selectAll')"
      >
        <CheckSquare :size="14" />
        <span class="hidden sm:inline">{{ t('files.select_all') }}</span>
      </button>
    </template>

    <!-- View toggle -->
    <div class="ml-auto flex items-center gap-0.5 rounded-xl border border-slate-200 bg-white p-1 dark:border-white/10 dark:bg-white/5">
      <button
        class="flex h-11 w-11 sm:h-7 sm:w-7 items-center justify-center rounded-lg transition-all"
        :class="
          viewMode === 'list'
            ? 'bg-primary-50 text-primary-600 shadow-sm dark:bg-primary-500/20 dark:text-primary-300'
            : 'text-slate-400 hover:text-slate-600 dark:hover:text-slate-200'
        "
        :aria-label="t('view_list')" :aria-pressed="viewMode === 'list'" :title="t('view_list')"
        @click="emit('update:viewMode', 'list')"
      >
        <LayoutList :size="16" />
      </button>
      <button
        class="flex h-11 w-11 sm:h-7 sm:w-7 items-center justify-center rounded-lg transition-all"
        :class="
          viewMode === 'grid'
            ? 'bg-primary-50 text-primary-600 shadow-sm dark:bg-primary-500/20 dark:text-primary-300'
            : 'text-slate-400 hover:text-slate-600 dark:hover:text-slate-200'
        "
        :aria-label="t('view_grid')" :aria-pressed="viewMode === 'grid'" :title="t('view_grid')"
        @click="emit('update:viewMode', 'grid')"
      >
        <LayoutGrid :size="16" />
      </button>
    </div>
  </div>
</template>
