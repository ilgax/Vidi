import { onUnmounted } from 'vue'

type MessageHandler = (type: string, data: unknown) => void

export function useWebSocket(token: string, onMessage: MessageHandler): void {
  const wsUrl = `${window.location.origin.replace(/^http/, 'ws')}/api/ws?token=${token}`
  let ws: WebSocket | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let dead = false

  function connect() {
    ws = new WebSocket(wsUrl)

    ws.onmessage = (event) => {
      try {
        const msg = JSON.parse(event.data)
        if (msg.type && msg.data !== undefined) {
          onMessage(msg.type, msg.data)
        }
      } catch {
        // ignore malformed frames
      }
    }

    ws.onclose = () => {
      if (dead) return
      // Reconnect after 3s on unexpected close
      reconnectTimer = setTimeout(connect, 3000)
    }

    ws.onerror = () => {
      ws?.close()
    }
  }

  connect()

  onUnmounted(() => {
    dead = true
    if (reconnectTimer !== null) clearTimeout(reconnectTimer)
    ws?.close()
  })
}
