import { ref } from 'vue';
import { apiBase, apiRequest } from './client';

export type WSStatus = 'offline' | 'connecting' | 'connected';

export interface WSEnvelope {
  type: string;
  account_id?: string;
  timestamp: number;
  payload?: Record<string, unknown>;
}

type EventListener = (env: WSEnvelope) => void;

export const wsStatus = ref<WSStatus>('offline');

let socket: WebSocket | null = null;
let wantConnected = false;
let retryCount = 0;
let reconnectTimer = 0;
let pingTimer = 0;
const listeners = new Set<EventListener>();

export function onWSEvent(fn: EventListener): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

function toWSUrl(ticket: string): string {
  const u = new URL(apiBase());
  u.protocol = u.protocol === 'https:' ? 'wss:' : 'ws:';
  u.pathname = '/ws';
  u.searchParams.set('ticket', ticket);
  return u.toString();
}

function clearTimers(): void {
  if (reconnectTimer) {
    window.clearTimeout(reconnectTimer);
    reconnectTimer = 0;
  }
  if (pingTimer) {
    window.clearInterval(pingTimer);
    pingTimer = 0;
  }
}

function scheduleReconnect(): void {
  if (!wantConnected || reconnectTimer) return;
  const delay = Math.min(30_000, 1000 * 2 ** Math.min(retryCount, 5));
  retryCount += 1;
  wsStatus.value = navigator.onLine ? 'connecting' : 'offline';
  reconnectTimer = window.setTimeout(() => {
    reconnectTimer = 0;
    void openSocket();
  }, delay);
}

async function openSocket(): Promise<void> {
  if (!wantConnected) return;
  if (!navigator.onLine) {
    wsStatus.value = 'offline';
    return;
  }
  if (socket && (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING)) {
    return;
  }

  wsStatus.value = 'connecting';
  let ticket: string;
  try {
    const res = await apiRequest<{ ok: boolean; ticket: string }>('/api/ws/ticket', { method: 'POST' });
    ticket = res.ticket;
  } catch {
    scheduleReconnect();
    return;
  }

  if (!wantConnected) return;

  const ws = new WebSocket(toWSUrl(ticket));
  socket = ws;

  ws.onopen = () => {
    retryCount = 0;
    wsStatus.value = 'connected';
    pingTimer = window.setInterval(() => {
      if (ws.readyState === WebSocket.OPEN) ws.send('ping');
    }, 25_000);
  };

  ws.onmessage = (e) => {
    try {
      const env = JSON.parse(String(e.data)) as WSEnvelope;
      if (env.type === 'pong') return;
      listeners.forEach((fn) => fn(env));
    } catch {
      /* ignore malformed frames */
    }
  };

  ws.onclose = () => {
    if (socket === ws) socket = null;
    clearTimers();
    if (wantConnected) scheduleReconnect();
    else wsStatus.value = 'offline';
  };

  ws.onerror = () => {
    ws.close();
  };
}

export function connectWS(): void {
  wantConnected = true;
  retryCount = 0;
  clearTimers();
  void openSocket();
}

export function disconnectWS(): void {
  wantConnected = false;
  clearTimers();
  if (socket) {
    socket.onclose = null;
    socket.close();
    socket = null;
  }
  wsStatus.value = 'offline';
}

window.addEventListener('online', () => {
  if (wantConnected && !socket) {
    retryCount = 0;
    void openSocket();
  }
});

window.addEventListener('offline', () => {
  wsStatus.value = 'offline';
});
