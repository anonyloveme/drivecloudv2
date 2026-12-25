<script setup lang="ts">
/**
 * AppLayout — root layout.
 * Sidebar + topbar + realtime WS → upload queue, drop overlay, upload panel,
 * and the global conflict resolver for duplicate uploads.
 */
import { computed, nextTick, ref, provide, onMounted, onUnmounted } from 'vue'
import { useQueryClient } from '@tanstack/vue-query'
import { SMART_QUERY_KEY } from '@/features/home/composables/useHomeQuery'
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
const qc = useQueryClient()
let active = false
let refreshScheduled = false
let unsubscribe: (() => void) | undefined
let taskSyncTimer: ReturnType<typeof setInterval> | undefined

function syncUploadTasks() {
  if (active && document.visibilityState !== 'hidden') void queue.rehydrate()
}

function scheduleDashboardRefresh() {
  if (!active || refreshScheduled) return
  refreshScheduled = true
  queueMicrotask(() => {
    refreshScheduled = false
    if (active) void qc.invalidateQueries({ queryKey: SMART_QUERY_KEY })
  })
}

// ──────────────────────────────────────────────
// Realtime WS → upload queue + remote task updates
// ──────────────────────────────────────────────
const taskUpdates = ref(new Map<string, TaskUpdate>())

const { connected } = useRealtime({
  onStatusChange(isConnected) {
    if (isConnected) syncUploadTasks()
  },
  onUpdate(update: TaskUpdate) {
    const next = new Map(taskUpdates.value)
    next.set(update.task_id, update)
    taskUpdates.value = next
    queue.handleTaskUpdate(update)
    if (update.status === 'done') scheduleDashboardRefresh()
  },
})

// ──────────────────────────────────────────────
// Rehydrate on mount
// ──────────────────────────────────────────────
onMounted(() => {
  active = true
  unsubscribe = qc.getQueryCache().subscribe((event) => {
    if (event.type !== 'updated' || event.action.type !== 'invalidate') return
    const key = event.query.queryKey[0]
    if (key === 'files' || key === 'shares' || key === 'trash') scheduleDashboardRefresh()
  })
  syncUploadTasks()
  // WS progress is an optimization; periodically reconcile authoritative HTTP
  // snapshots, and refresh immediately when this window becomes visible/online.
  document.addEventListener('visibilitychange', syncUploadTasks)
  window.addEventListener('online', syncUploadTasks)
  taskSyncTimer = setInterval(syncUploadTasks, 8000)
})
onUnmounted(() => {
  active = false
  if (taskSyncTimer !== undefined) clearInterval(taskSyncTimer)
  document.removeEventListener('visibilitychange', syncUploadTasks)
  window.removeEventListener('online', syncUploadTasks)
  unsubscribe?.()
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
const desktopQuery = typeof window !== 'undefined' ? window.matchMedia('(min-width: 1024px)') : null
const desktopLayout = ref(desktopQuery?.matches ?? true)
const panelCollapsed = ref(true)

function closeMobileSidebar() {
  if (!mobileSidebarOpen.value) return
  mobileSidebarOpen.value = false
  void nextTick(() => document.getElementById('mobile-navigation-button')?.focus())
}
function toggleMobileSidebar() {
  if (desktopLayout.value) return
  if (mobileSidebarOpen.value) { closeMobileSidebar(); return }
  mobileSidebarOpen.value = true
  void nextTick(() => document.getElementById('mobile-navigation-close')?.focus())
}
function syncDesktopLayout() {
  desktopLayout.value = desktopQuery?.matches ?? true
  if (desktopLayout.value) mobileSidebarOpen.value = false
}
onMounted(() => desktopQuery?.addEventListener('change', syncDesktopLayout))
onUnmounted(() => desktopQuery?.removeEventListener('change', syncDesktopLayout))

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
  <div class="flex h-dvh w-full min-w-0 overflow-hidden">
    <!-- Left sidebar (drawer on mobile) -->
    <AppSidebar
      :collapsed="desktopLayout && sidebarCollapsed"
      :mobile="!desktopLayout"
      :mobile-open="mobileSidebarOpen"
      :ws-connected="connected"
      @toggle="sidebarCollapsed = !sidebarCollapsed"
      @close="closeMobileSidebar"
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
        class="fixed inset-0 z-[70] bg-slate-950/60 backdrop-blur-sm lg:hidden"
        aria-hidden="true"
        @click="closeMobileSidebar"
      />
    </Transition>

    <!-- Main column -->
    <div class="flex min-h-0 min-w-0 flex-1 flex-col" :inert="mobileSidebarOpen">
      <AppTopbar :ws-connected="connected" :mobile-sidebar-open="mobileSidebarOpen" @toggle-mobile-sidebar="toggleMobileSidebar" />

      <main id="drive-workspace" class="app-bg relative min-h-0 min-w-0 w-full flex-1 overflow-hidden">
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
