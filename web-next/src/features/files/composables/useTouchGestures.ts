/**
 * useIsTouch — phát hiện thiết bị cảm ứng chính (không có hover chuột).
 *
 * GHI CHÚ QUAN TRỌNG (bài học từ v1):
 * v1 KHÔNG tự viết gesture tap/long-press cho danh sách file. Họ chỉ dùng
 * `@click` của trình duyệt — trình duyệt đã tự phân biệt "chạm" và "vuốt":
 * khi người dùng vuốt để cuộn, trình duyệt KHÔNG bắn `click`.
 *
 * Việc tự chế touchstart/touchmove/touchend + long-press đã gây ra lỗi
 * "chạm vào file rồi vuốt thì bị chọn file". Vì vậy ở đây bỏ hẳn cách đó,
 * chỉ giữ lại phần phát hiện thiết bị cảm ứng để đổi nhãn/hành vi UI.
 */
import { onUnmounted, ref } from 'vue'

/** Thiết bị cảm ứng: không có hover, con trỏ thô (điện thoại/tablet). */
export function useIsTouch() {
  const isTouch = ref(false)
  if (typeof window !== 'undefined') {
    const mq = window.matchMedia('(hover: none), (pointer: coarse)')
    isTouch.value = mq.matches
    const onChange = (e: MediaQueryListEvent) => (isTouch.value = e.matches)
    mq.addEventListener?.('change', onChange)
    onUnmounted(() => mq.removeEventListener?.('change', onChange))
  }
  return isTouch
}
