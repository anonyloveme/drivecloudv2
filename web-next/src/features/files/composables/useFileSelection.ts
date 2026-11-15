/**
 * useFileSelection — quản lý vùng chọn, theo mô hình Google Drive web.
 *
 * Quy tắc (theo tài liệu Drive/GNOME SelectionPattern):
 * - click checkbox / vùng hàng -> chọn; click tên hoặc thumbnail -> MỞ
 * - Ctrl/Cmd+click -> thêm/bỏ một mục
 * - Shift+click -> chọn dải từ mục neo đến mục này
 * - click vùng trống, Esc -> bỏ chọn tất cả
 *
 * Cố ý KHÔNG có "click lần hai để mở": Drive dùng click-tên hoặc double-click.
 */
import { ref, computed } from 'vue'
import type { FileItem } from '@/shared/types'

export function useFileSelection(getFiles: () => FileItem[]) {
  const selectedIds = ref<Set<number>>(new Set())
  const lastClickedId = ref<number | null>(null)
  /**
   * Mục đang "trỏ tới" cho Quick Look. Khác `lastClickedId` ở chỗ không bị xoá khi
   * bỏ chọn — nhờ vậy Space vẫn biết phải xem file nào.
   */
  const cursorId = ref<number | null>(null)

  const selectedCount = computed(() => selectedIds.value.size)
  const hasSelection = computed(() => selectedIds.value.size > 0)

  function isSelected(id: number): boolean {
    return selectedIds.value.has(id)
  }

  /**
   * Click vào vùng chọn của hàng (checkbox hoặc phần hàng, KHÔNG phải tên).
   *
   * - Ctrl/Cmd: thêm hoặc bỏ đúng mục này
   * - Shift: chọn dải từ mục neo tới mục này
   * - thường: chọn duy nhất mục này
   *
   * Không mở file — việc mở thuộc về vùng tên/thumbnail.
   */
  function handleClick(file: FileItem, event: MouseEvent): void {
    const files = getFiles()

    cursorId.value = file.id
    if (event.shiftKey && lastClickedId.value !== null) {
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
      lastClickedId.value = file.id
      return
    }

    if (event.ctrlKey || event.metaKey) {
      const newSet = new Set(selectedIds.value)
      if (newSet.has(file.id)) {
        newSet.delete(file.id)
      } else {
        newSet.add(file.id)
      }
      selectedIds.value = newSet
      lastClickedId.value = file.id
      return
    }

    selectedIds.value = new Set([file.id])
    lastClickedId.value = file.id
  }

  /**
   * Toggle một dòng từ checkbox. Không đụng tới `lastClickedId` theo kiểu
   * click-thường, để tick nhiều ô liên tiếp không vô tình mở file.
   */
  function toggle(file: FileItem) {
    const newSet = new Set(selectedIds.value)
    if (newSet.has(file.id)) {
      newSet.delete(file.id)
    } else {
      newSet.add(file.id)
    }
    selectedIds.value = newSet
  }

  /** Select all */
  function selectAll() {
    const files = getFiles()
    selectedIds.value = new Set(files.map((f) => f.id))
  }

  /** Clear selection */
  /**
   * Bỏ chọn nhưng GIỮ `cursorId`.
   *
   * Vì sao: người dùng bấm Space để xem nhanh sau khi đã bỏ chọn, hoặc dùng mũi tên
   * để đi qua danh sách — nếu xoá luôn con trỏ thì không biết mở file nào.
   */
  function clearSelection() {
    selectedIds.value = new Set()
    lastClickedId.value = null
  }

  /** Chọn đúng một mục và đặt con trỏ vào đó (dùng cho phím mũi tên). */
  function selectOnly(id: number): void {
    selectedIds.value = new Set([id])
    lastClickedId.value = id
    cursorId.value = id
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
    /** Mục "đang trỏ tới" — giữ lại kể cả sau khi bỏ chọn (cho Quick Look). */
    cursorId,
    selectOnly,
    selectedCount,
    hasSelection,
    isSelected,
    handleClick,
    toggle,
    selectAll,
    clearSelection,
    getSelectedIds,
    getSelectedFiles,
  }
}
