/**
 * useFileSearch — tìm kiếm toàn bộ ổ qua backend.
 *
 * Vì sao cần: danh sách file chỉ tải thư mục đang mở, nên lọc ở client chỉ tìm
 * được trong thư mục đó. Với vài chục nghìn file thì gần như vô dụng.
 *
 * Đặc điểm:
 * - debounce 300ms để không bắn 1 request mỗi lần gõ phím
 * - chỉ chạy khi từ khoá >= 2 ký tự (1 ký tự khớp quá nhiều, tốn vô ích)
 * - giữ kết quả cũ trong lúc tải để danh sách không nhấp nháy
 */
import { ref, computed, watch, onUnmounted, type Ref } from 'vue'
import { searchFiles } from '../api/filesApi'
import type { FileItem } from '@/shared/types'

const DEBOUNCE_MS = 300
const MIN_CHARS = 2

export function useFileSearch(query: Ref<string>, path: Ref<string>) {
  const results = ref<FileItem[]>([])
  const total = ref(0)
  const truncated = ref(false)
  const isSearching = ref(false)
  const error = ref<string | null>(null)

  /** true khi từ khoá đủ dài để tìm — dùng để quyết định hiện giao diện kết quả */
  const isActive = computed(() => query.value.trim().length >= MIN_CHARS)

  let timer: ReturnType<typeof setTimeout> | null = null
  /** Tăng mỗi lần gửi request; response của request cũ bị bỏ qua. */
  let seq = 0

  function clearTimer() {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  function reset() {
    clearTimer()
    seq++
    results.value = []
    total.value = 0
    truncated.value = false
    isSearching.value = false
    error.value = null
  }

  async function run(q: string) {
    const mine = ++seq
    isSearching.value = true
    error.value = null
    try {
      const resp = await searchFiles(q, { limit: 200 })
      // Bỏ qua nếu người dùng đã gõ tiếp trong lúc chờ.
      if (mine !== seq) return
      results.value = resp.files ?? []
      total.value = resp.total ?? results.value.length
      truncated.value = !!resp.truncated
    } catch (e) {
      if (mine !== seq) return
      error.value = e instanceof Error ? e.message : String(e)
      results.value = []
      total.value = 0
    } finally {
      if (mine === seq) isSearching.value = false
    }
  }

  watch(
    [query, path],
    ([q]) => {
      clearTimer()
      const term = q.trim()
      if (term.length < MIN_CHARS) {
        reset()
        return
      }
      // Đổi thư mục thì kết quả cũ không còn ý nghĩa.
      timer = setTimeout(() => void run(term), DEBOUNCE_MS)
    },
    { immediate: true },
  )

  onUnmounted(clearTimer)

  return {
    results,
    total,
    truncated,
    isSearching,
    isActive,
    error,
    reset,
    minChars: MIN_CHARS,
  }
}
