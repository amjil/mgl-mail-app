import { apiRequest, ApiError } from './client';
import { sha256 } from '@/utils/sha256';

const PENDING_OIDC_KEY = 'mgl.mail.oidc';
const POLL_INTERVAL_MS = 1200;
const POLL_MAX_TRIES = 8;

export interface AuthUser {
  id: string;
  mgl_id_sub: string;
  username: string;
  display_name?: string;
  email?: string;
  avatar_url?: string;
}

export class OidcError extends Error {
  code: string;
  constructor(code: string, message?: string) {
    super(message || code);
    this.name = 'OidcError';
    this.code = code;
  }
}

function base64url(bytes: Uint8Array): string {
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

async function pkceChallenge(verifier: string): Promise<string> {
  const bytes = new TextEncoder().encode(verifier);
  if (globalThis.crypto?.subtle) {
    const digest = await crypto.subtle.digest('SHA-256', bytes);
    return base64url(new Uint8Array(digest));
  }
  return base64url(sha256(bytes));
}

export function oidcRedirectUri(): string {
  return `${location.origin}${location.pathname}#/login`;
}

export async function fetchOidcConfig(): Promise<boolean> {
  try {
    const res = await apiRequest<{ ok: boolean; enabled: boolean }>('/api/auth/oidc/config', { auth: false });
    return Boolean(res?.enabled);
  } catch (err) {
    if (err instanceof ApiError && err.status === 503) return false;
    throw err;
  }
}

export async function startOidcLogin(): Promise<string> {
  const verifier = base64url(crypto.getRandomValues(new Uint8Array(32)));
  const res = await apiRequest<{ ok: boolean; authorize_url: string; state: string }>(
    '/api/auth/oidc/start',
    {
      method: 'POST',
      auth: false,
      body: {
        code_challenge: await pkceChallenge(verifier),
        redirect_uri: oidcRedirectUri(),
      },
    },
  );
  sessionStorage.setItem(PENDING_OIDC_KEY, JSON.stringify({ state: res.state, verifier }));
  return res.authorize_url;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

export async function finishOidcLogin(params: {
  state: string;
  status: string;
  result: string;
}): Promise<{ token: string; user: AuthUser }> {
  const raw = sessionStorage.getItem(PENDING_OIDC_KEY);
  const pending = raw ? (JSON.parse(raw) as { state: string; verifier: string }) : null;
  if (!params.state || !pending || pending.state !== params.state) {
    throw new OidcError('invalid_state');
  }

  let shouldClear = true;
  try {
    if (params.status !== 'ok') {
      throw new OidcError(params.result || 'login_failed');
    }
    for (let i = 0; i < POLL_MAX_TRIES; i += 1) {
      try {
        const res = await apiRequest<{ ok: boolean; pending?: boolean; token?: string; user?: AuthUser }>(
          '/api/auth/oidc/exchange',
          {
            method: 'POST',
            auth: false,
            body: { state: params.state, code_verifier: pending.verifier },
          },
        );
        if (res.token && res.user) {
          return { token: res.token, user: res.user };
        }
        if (res.pending) {
          await sleep(POLL_INTERVAL_MS);
          continue;
        }
        throw new OidcError('login_failed');
      } catch (err) {
        if (err instanceof ApiError) {
          if (err.network) {
            shouldClear = false;
            throw err;
          }
          if (err.status === 404) throw new OidcError('invalid_state', err.message);
          if (err.status === 410) throw new OidcError('expired', err.message);
          if (err.status === 401) throw new OidcError(err.code || 'login_failed', err.message);
        }
        throw err;
      }
    }
    throw new OidcError('expired');
  } finally {
    if (shouldClear) sessionStorage.removeItem(PENDING_OIDC_KEY);
  }
}

export async function fetchMe(): Promise<AuthUser> {
  const res = await apiRequest<{ ok: boolean; user: AuthUser }>('/api/users/me');
  return res.user;
}

export async function logoutApi(): Promise<void> {
  try {
    await apiRequest('/api/auth/logout', { method: 'POST' });
  } catch {
    /* Clear the local session even if the network request fails. */
  }
}
