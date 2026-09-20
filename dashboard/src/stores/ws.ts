import {defineStore} from 'pinia'
import {ref} from 'vue'
import {vidiWsUrl} from '../vidiOrigin'
import {storedTeacherImpersonationId} from '../impersonation'

type MessageHandler = (data: unknown) => void

export const useWsStore = defineStore('ws', () => {
  const status = ref<'disconnected' | 'connecting' | 'connected'>('disconnected')
  const pendingCount = ref(0)

  // Internal connection state — not reactive (no need to expose raw socket)
  let ws: WebSocket | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let dead = false
  let currentToken: string | null = null
  let reconnectDelay = 3000
  const MAX_RECONNECT_DELAY = 60000

  // Event bus: type → set of handlers
  const handlers = new Map<string, Set<MessageHandler>>()

  function _emit(type: string, data: unknown): void {
    handlers.get(type)?.forEach((fn) => fn(data))
  }

  function _clearReconnect(): void {
    if (reconnectTimer !== null) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
  }

  function _openSocket(token: string): void {
    const wsUrl = vidiWsUrl()
    status.value = 'connecting'

    ws = new WebSocket(wsUrl)

    ws.onopen = () => {
      const impersonateId = storedTeacherImpersonationId()
      ws?.send(JSON.stringify({
        type: 'auth',
        token,
        ...(impersonateId ? { impersonate_id: impersonateId } : {}),
      }))
    }

    ws.onmessage = (event) => {
      try {
        const msg = JSON.parse(event.data)
        if (msg.type === 'auth_ok') {
          status.value = 'connected'
          reconnectDelay = 3000
          return
        }
        if (msg.type && msg.data !== undefined) {
          if (msg.type === 'dns_log' && pendingCount.value < 99) {
            pendingCount.value++
          }
          _emit(msg.type, msg.data)
        }
      } catch {
        // ignore malformed frames
      }
    }

    ws.onclose = () => {
      status.value = 'disconnected'
      if (dead) return
      // Exponential backoff: start at 3s, double each retry, cap at 60s
      const delay = reconnectDelay
      reconnectDelay = Math.min(reconnectDelay * 2, MAX_RECONNECT_DELAY)
      reconnectTimer = setTimeout(() => {
        if (!dead && currentToken) _openSocket(currentToken)
      }, delay)
    }

    ws.onerror = () => {
      ws?.close()
    }
  }

  /**
   * Open (or reopen) the WebSocket with the given token.
   * Safe to call multiple times — will close any existing connection first.
   */
  function connect(token: string): void {
    // If already connected with the same token, do nothing
    if (!dead && currentToken === token && ws && ws.readyState === WebSocket.OPEN) return

    disconnect()

    dead = false
    currentToken = token
    reconnectDelay = 3000
    _openSocket(token)
  }

  /**
   * Permanently close the WebSocket (e.g. on logout).
   * All subscribed handlers are preserved — they will re-fire after the next connect().
   */
  function disconnect(): void {
    dead = true
    currentToken = null
    _clearReconnect()
    if (ws) {
      ws.onclose = null // suppress reconnect on intentional close
      ws.close()
      ws = null
    }
    status.value = 'disconnected'
  }

  /**
   * Subscribe to a specific message type.
   * @param type  WS message type string (e.g. 'dns_log', 'alert')
   * @param handler  Callback receiving the message's `data` field
   */
  function on(type: string, handler: MessageHandler): void {
    if (!handlers.has(type)) handlers.set(type, new Set())
    handlers.get(type)!.add(handler)
  }

  /**
   * Unsubscribe a previously registered handler.
   */
  function off(type: string, handler: MessageHandler): void {
    handlers.get(type)?.delete(handler)
  }

  function resetPendingCount(): void {
    pendingCount.value = 0
  }

  return { status, pendingCount, connect, disconnect, on, off, resetPendingCount }
})
