/**
 * useRealtime — composable quản lý WebSocket connection.
 *
 * Tự động kết nối lại khi mất kết nối.
 * Dispatch TaskUpdate events vào callback được cung cấp.
 */
import { ref, onUnmounted } from 'vue'
import type { TaskUpdate } from '@/shared/types'

export interface RealtimeOptions {
  /** Callback khi nhận được task update */
  onUpdate: (update: TaskUpdate) => void
  /** Callback khi connection state thay đổi */
  onStatusChange?: (connected: boolean) => void
}

export function useRealtime(options: RealtimeOptions) {
  const connected = ref(false)
  let ws: WebSocket | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let reconnectDelay = 1000
  const maxReconnectDelay = 30000
  let intentionallyClosed = false

  function getWsUrl(): string {
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    return `${protocol}//${window.location.host}/api/ws`
  }

  function connect() {
    if (ws?.readyState === WebSocket.OPEN || ws?.readyState === WebSocket.CONNECTING) {
      return
    }

    intentionallyClosed = false
    const url = getWsUrl()

    try {
      ws = new WebSocket(url)
    } catch {
      scheduleReconnect()
      return
    }

    ws.onopen = () => {
      connected.value = true
      reconnectDelay = 1000 // Reset delay on successful connection
      options.onStatusChange?.(true)
    }

    ws.onmessage = (event: MessageEvent) => {
      try {
        const data = JSON.parse(event.data as string) as TaskUpdate
        options.onUpdate(data)
      } catch {
        // Bỏ qua message không parse được
      }
    }

    ws.onclose = () => {
      connected.value = false
      options.onStatusChange?.(false)
      ws = null
      if (!intentionallyClosed) {
        scheduleReconnect()
      }
    }

    ws.onerror = () => {
      // onclose sẽ được gọi sau onerror, nên reconnect logic nằm ở onclose
    }
  }

  function scheduleReconnect() {
    if (reconnectTimer) return
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      connect()
    }, reconnectDelay)
    // Exponential backoff
    reconnectDelay = Math.min(reconnectDelay * 2, maxReconnectDelay)
  }

  function disconnect() {
    intentionallyClosed = true
    if (reconnectTimer) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
    if (ws) {
      ws.close()
      ws = null
    }
    connected.value = false
  }

  // Auto connect
  connect()

  // Cleanup on unmount
  onUnmounted(disconnect)

  return {
    connected,
    disconnect,
    reconnect: () => {
      disconnect()
      intentionallyClosed = false
      connect()
    },
  }
}
