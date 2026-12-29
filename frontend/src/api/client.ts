const API_BASE_KEY = 'mgl.mail.apiBase';
const TOKEN_KEY = 'mgl.mail.token';

export class ApiError extends Error {
  status: number;
  code: string;
  body: unknown;

  constructor(message: string, opts: { status?: number; code?: string; body?: unknown } = {}) {
    super(message);
    this.name = 'ApiError';
    this.status = opts.status ?? 0;
    this.code = opts.code ?? '';
    this.body = opts.body ?? null;
  }

  get network(): boolean {
    return this.status === 0;
  }
}

let unauthorizedHandler: (() => void) | null = null;

export function onUnauthorized(fn: () => void): void {
  unauthorizedHandler = fn;
}

function cleanUrl(raw: string | undefined | null): string {
  return String(raw ?? '').trim().replace(/\/+$/, '');
}

function isBlockedMixedContent(url: string): boolean {
  try {
    if (location.protocol !== 'https:') return false;
    const u = new URL(url);
    return u.protocol === 'http:' && u.hostname !== 'localhost' && u.hostname !== '127.0.0.1';
  } catch {
    return false;
  }
}

export function defaultApiBase(): string {
  const env = cleanUrl(import.meta.env.VITE_API_BASE as string | undefined);
  if (env) return env;
  if (location.protocol === 'https:') return cleanUrl(location.origin);
  return 'http://localhost:8085';
}

export function apiBase(): string {
  try {
    const stored = cleanUrl(localStorage.getItem(API_BASE_KEY));
    if (stored && !isBlockedMixedContent(stored)) return stored;
  } catch {
    /* ignore */
  }
  return defaultApiBase();
}

export function setApiBase(url: string): void {
  const v = cleanUrl(url);
  try {
    if (v) localStorage.setItem(API_BASE_KEY, v);
    else localStorage.removeItem(API_BASE_KEY);
  } catch {
    /* ignore */
  }
}

export function getStoredToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

export function setStoredToken(token: string | null): void {
  try {
    if (token) localStorage.setItem(TOKEN_KEY, token);
    else localStorage.removeItem(TOKEN_KEY);
  } catch {
    /* ignore */
  }
}

export interface RequestOptions {
  method?: string;
  body?: unknown;
  auth?: boolean;
  query?: Record<string, string | number | boolean | null | undefined>;
  timeoutMs?: number;
}

export async function apiRequest<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const { method = 'GET', body, auth = true, query, timeoutMs = 20000 } = opts;
  const url = new URL(apiBase() + path);
  if (query) {
    for (const [k, v] of Object.entries(query)) {
      if (v != null && v !== '') url.searchParams.set(k, String(v));
    }
  }

  const headers: Record<string, string> = { Accept: 'application/json' };
  let fetchBody: BodyInit | undefined;
  if (body instanceof FormData) {
    fetchBody = body;
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
    fetchBody = JSON.stringify(body);
  }

  const tok = auth ? getStoredToken() : null;
  if (tok) headers.Authorization = `Bearer ${tok}`;

  const controller = new AbortController();
  const timer = timeoutMs > 0 ? window.setTimeout(() => controller.abort(), timeoutMs) : 0;

  let res: Response;
  try {
    res = await fetch(url.toString(), { method, headers, body: fetchBody, signal: controller.signal });
  } catch (err) {
    throw new ApiError('Cannot reach mail server', { status: 0, code: 'network_error', body: String(err) });
  } finally {
    if (timer) window.clearTimeout(timer);
  }

  const text = await res.text();
  let data: Record<string, unknown> | null = null;
  try {
    data = text ? (JSON.parse(text) as Record<string, unknown>) : null;
  } catch {
    data = null;
  }

  if (res.status === 401 && auth && tok) {
    unauthorizedHandler?.();
  }

  if (!res.ok) {
    const msg = typeof data?.error === 'string' ? data.error : `HTTP ${res.status}`;
    const code = typeof data?.code === 'string' ? data.code : '';
    throw new ApiError(msg, { status: res.status, code, body: data });
  }

  return data as T;
}
