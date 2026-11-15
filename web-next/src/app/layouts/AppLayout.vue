<script setup lang="ts">
/**
 * AppLayout — root layout.
 * Sidebar + topbar + realtime WS → upload queue, drop overlay, upload panel,
 * and the global conflict resolver for duplicate uploads.
 */
import { computed, ref, provide, onMounted } from 'vue'
import { useRealtime } from '@/shared/composables/useRealtime'
import { useUploadQueue } from '@/features/upload/composables/useUploadQueue'
import type { TaskUpdate } from '@/shared/types'
import AppSidebar from './AppSidebar.vue'
import AppTopbar from './AppTopbar.vue'
import UploadDropOverlay from '@/features/upload/components/UploadDropOverlay.vue'
import type { RelativeFile } from '@/features/upload/utils/relativePath'
import UploadPanel from '@/features/upload/components/UploadPanel.vue'
import ConflictDialog from '@/features/upload/components/ConflictDialog.vue'

const queue = useUploadQueue()

// ──────────────────────────────────────────────
// Realtime WS → upload queue + remote task updates
// ──────────────────────────────────────────────
const taskUpdates = ref(new Map<string, TaskUpdate>())

const { connected } = useRealtime({
  onUpdate(update: TaskUpdate) {
    const next = new Map(taskUpdates.value)
    next.set(update.task_id, update)
    taskUpdates.value = next
    queue.handleTaskUpdate(update)
  },
})

// ──────────────────────────────────────────────
// Rehydrate on mount
// ──────────────────────────────────────────────
onMounted(() => {
  queue.rehydrate()
})

// ──────────────────────────────────────────────
// Duplicate-upload conflicts (global dialog)
// ──────────────────────────────────────────────
const conflicts = computed(() => queue.taskList.value.filter((t) => t.phase === 'checking'))

function resolveConflicts(resolutions: Array<{ taskId: string; action: 'overwrite' | 'skip' }>) {
  queue.resolveConflicts(resolutions)
}

function skipAllConflicts() {
  queue.resolveConflicts(conflicts.value.map((c) => ({ taskId: c.taskId, action: 'skip' as const })))
}

// ──────────────────────────────────────────────
// Shell state
// ──────────────────────────────────────────────
const sidebarCollapsed = ref(false)
const mobileSidebarOpen = ref(false)
const panelCollapsed = ref(true)

// ──────────────────────────────────────────────
// Drag-drop handler
// ──────────────────────────────────────────────
function handleFileDrop(files: File[] | RelativeFile[], structured = false) {
  const w = window as unknown as Record<string, unknown>
  const path = (w.__currentPath as string) || '/'
  // structured = true khi kéo cả thư mục -> tạo cây con trước khi upload.
  queue.enqueueFiles(files, path, { createDirs: structured })
  panelCollapsed.value = false
}

// ──────────────────────────────────────────────
// Picker dùng chung
// ──────────────────────────────────────────────
// Panel upload và trang Files cùng mở hộp chọn tệp. Dùng một input ẩn ở đây
// để panel vẫn thêm được tệp khi người dùng đang ở bất kỳ trang nào.
const globalFileInput = ref<HTMLInputElement | null>(null)

function openGlobalFilePicker() {
  globalFileInput.value?.click()
}

function onGlobalFilesPicked(e: Event) {
  const input = e.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  if (files.length) {
    const w = window as unknown as Record<string, unknown>
    queue.enqueueFiles(files, (w.__currentPath as string) || '/')
    panelCollapsed.value = false
  }
  input.value = ''
}

provide('sidebarCollapsed', sidebarCollapsed)
provide('wsConnected', connected)
provide('uploadQueue', queue)
provide('uploadPanelCollapsed', panelCollapsed)
provide('taskUpdates', taskUpdates)
</script>

<template>
  <div class="flex h-screen overflow-hidden">
    <!-- Left sidebar (drawer on mobile) -->
    <AppSidebar
      :collapsed="sidebarCollapsed"
      :mobile-open="mobileSidebarOpen"
      :ws-connected="connected"
      @toggle="sidebarCollapsed = !sidebarCollapsed"
      @close="mobileSidebarOpen = false"
    />

    <!-- Mobile scrim -->
    <Transition
      enter-active-class="transition-opacity duration-200"
      leave-active-class="transition-opacity duration-200"
      enter-from-class="opacity-0"
      leave-to-class="opacity-0"
    >
      <div
        v-if="mobileSidebarOpen"
        class="fixed inset-0 z-40 bg-slate-950/60 backdrop-blur-sm lg:hidden"
        @click="mobileSidebarOpen = false"
      />
    </Transition>

    <!-- Main column -->
    <div class="flex min-w-0 flex-1 flex-col">
      <AppTopbar :ws-connected="connected" @toggle-mobile-sidebar="mobileSidebarOpen = !mobileSidebarOpen" />

      <main class="app-bg relative flex-1 overflow-hidden">
        <RouterView />
      </main>
    </div>

    <!-- Upload drop overlay (global) -->
    <UploadDropOverlay @drop="handleFileDrop" />

    <!-- Upload panel (docked bottom-right) -->
    <UploadPanel
      v-if="queue.taskList.value.length > 0"
      :collapsed="panelCollapsed"
      @update:collapsed="panelCollapsed = $event"
      @add-files="openGlobalFilePicker"
    />

    <input
      ref="globalFileInput"
      type="file"
      multiple
      class="hidden"
      @change="onGlobalFilesPicked"
    />

    <!-- Duplicate upload resolver -->
    <ConflictDialog
      :open="conflicts.length > 0"
      :conflicts="conflicts"
      @close="skipAllConflicts"
      @resolve="resolveConflicts"
    />
  </div>
</template>
