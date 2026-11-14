<script setup lang="ts">
/**
 * OfficeViewer — hiển thị docx/xlsx/pptx bằng vue-office (lazy loaded).
 *
 * CSS của vue-office phải import tường minh, nếu không bảng biểu mất viền và
 * layout lệch. v1 import sẵn hai file CSS dưới đây; v2 thiếu nên phải bổ sung.
 *
 * Định dạng cũ .doc/.xls/.ppt (OLE2, khác hoàn toàn OOXML) KHÔNG đọc được bằng
 * vue-office, nên báo rõ ràng và cho tải về thay vì thử render rồi vỡ.
 */
import { ref, onMounted, watch, computed, shallowRef, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import { FileWarning, Download } from '@lucide/vue'
import { downloadUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'
import '@vue-office/docx/lib/v3/index.css'
import '@vue-office/excel/lib/v3/index.css'

const props = defineProps<{ file: FileItem }>()

const { t } = useI18n()

const loading = ref(true)
const error = ref(false)
const unsupported = ref(false)
const fileUrl = ref('')
const viewerComponent = shallowRef<Component | null>(null)

const ext = computed(() => props.file.filename.split('.').pop()?.toLowerCase() ?? '')

/** Định dạng OLE2 cũ — vue-office không hỗ trợ. */
const LEGACY_FORMATS = ['doc', 'xls', 'ppt']

async function loadOffice() {
  loading.value = true
  error.value = false
  unsupported.value = false
  viewerComponent.value = null
  fileUrl.value = downloadUrl(props.file.id)

  if (LEGACY_FORMATS.includes(ext.value)) {
    unsupported.value = true
    loading.value = false
    return
  }

  try {
    if (ext.value === 'docx') {
      const mod = await import('@vue-office/docx')
      viewerComponent.value = mod.default
    } else if (ext.value === 'xlsx') {
      const mod = await import('@vue-office/excel')
      viewerComponent.value = mod.default
    } else if (ext.value === 'pptx') {
      const mod = await import('@vue-office/pptx')
      viewerComponent.value = mod.default
    } else {
      unsupported.value = true
    }
  } catch (e) {
    console.error('[OfficeViewer] không tải được bộ render:', e)
    error.value = true
  } finally {
    loading.value = false
  }
}

function onError(e: unknown) {
  console.error('[OfficeViewer] lỗi render tài liệu:', e)
  error.value = true
}

onMounted(loadOffice)
watch(() => props.file.id, loadOffice)
</script>

<template>
  <div class="flex h-full w-full flex-col items-center justify-center p-6">
    <div v-if="loading" class="text-white/50">{{ t('viewer.loading_document') }}</div>

    <!-- Định dạng cũ: nói rõ thay vì để người dùng chờ vô vọng -->
    <div v-else-if="unsupported" class="max-w-sm text-center">
      <FileWarning :size="40" class="mx-auto mb-3 text-amber-400" />
      <p class="text-sm text-white/80">
        {{ t('viewer.legacy_office_title') }}
      </p>
      <p class="mt-1 text-xs text-white/50">
        {{ t('viewer.legacy_office_hint', { ext: ext.toUpperCase() }) }}
      </p>
      <a
        :href="fileUrl"
        target="_blank"
        class="mt-4 inline-flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
      >
        <Download :size="16" />
        {{ t('viewer.download_to_view') }}
      </a>
    </div>

    <div v-else-if="error" class="max-w-sm text-center">
      <FileWarning :size="40" class="mx-auto mb-3 text-red-400" />
      <p class="text-sm text-red-400">{{ t('viewer.load_failed') }}</p>
      <a
        :href="fileUrl"
        target="_blank"
        class="mt-4 inline-flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
      >
        <Download :size="16" />
        {{ t('viewer.download_to_view') }}
      </a>
    </div>

    <component
      :is="viewerComponent"
      v-else-if="viewerComponent"
      :src="fileUrl"
      class="h-full w-full"
      @error="onError"
    />
  </div>
</template>
