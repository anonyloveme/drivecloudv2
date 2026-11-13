/**
 * useFileSelection — composable quản lý multi-select cho file list.
 * Hỗ trợ: click, Ctrl/Cmd+click toggle, Shift+click range select.
 */
import { ref, computed } from 'vue'
import type { FileItem } from '@/shared/types'

export function useFileSelection(getFiles: () => FileItem[]) {
  const selectedIds = ref<Set<number>>(new Set())
  const lastClickedId = ref<number | null>(null)

  const selectedCount = computed(() => selectedIds.value.size)
  const hasSelection = computed(() => selectedIds.value.size > 0)

  function isSelected(id: number): boolean {
    return selectedIds.value.has(id)
  }

  /** Click handler — xử lý 3 chế độ: thường, Ctrl/Cmd, Shift */
  function handleClick(file: FileItem, event: MouseEvent) {
    const files = getFiles()

    if (event.shiftKey && lastClickedId.value !== null) {
      // Shift+click: range select
      const lastIndex = files.findIndex((f) => f.id === lastClickedId.value)
      const currentIndex = files.findIndex((f) => f.id === file.id)
      if (lastIndex !== -1 && currentIndex !== -1) {
        const start = Math.min(lastIndex, currentIndex)
        const end = Math.max(lastIndex, currentIndex)
        const newSet = new Set(selectedIds.value)
        for (let i = start; i <= end; i++) {
          newSet.add(files[i]!.id)
        }
        selectedIds.value = newSet
      }
    } else if (event.ctrlKey || event.metaKey) {
      // Ctrl/Cmd+click: toggle
      const newSet = new Set(selectedIds.value)
      if (newSet.has(file.id)) {
        newSet.delete(file.id)
      } else {
        newSet.add(file.id)
      }
      selectedIds.value = newSet
    } else {
      // Click thường: single select
      selectedIds.value = new Set([file.id])
    }

    lastClickedId.value = file.id
  }

  /** Select all */
  function selectAll() {
    const files = getFiles()
    selectedIds.value = new Set(files.map((f) => f.id))
  }

  /** Clear selection */
  function clearSelection() {
    selectedIds.value = new Set()
    lastClickedId.value = null
  }

  /** Lấy danh sách IDs đã chọn */
  function getSelectedIds(): number[] {
    return Array.from(selectedIds.value)
  }

  /** Lấy FileItem đã chọn (dùng cho context menu actions) */
  function getSelectedFiles(): FileItem[] {
    const files = getFiles()
    return files.filter((f) => selectedIds.value.has(f.id))
  }

  return {
    selectedIds,
    selectedCount,
    hasSelection,
    isSelected,
    handleClick,
    selectAll,
    clearSelection,
    getSelectedIds,
    getSelectedFiles,
  }
}
