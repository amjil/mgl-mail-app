import { apiRequest } from './client';

export type TLSMode = 'ssl' | 'starttls';
export type AccountAuthType = 'oauth2' | 'password';
export type AccountStatus = 'active' | 'auth_error' | 'disabled';

export interface ProviderPreset {
  id: string;
  name: string;
  imap_host: string;
  imap_port: number;
  imap_tls_mode: TLSMode;
  smtp_host: string;
  smtp_port: number;
  smtp_tls_mode: TLSMode;
  auth_types: AccountAuthType[];
  auto_saves_sent: boolean;
  require_imap_id: boolean;
}

export interface MailAccount {
  id: string;
  user_id: string;
  account_name: string;
  email_address: string;
  provider: string;
  imap_host: string;
  imap_port: number;
  imap_tls_mode: TLSMode;
  smtp_host: string;
  smtp_port: number;
  smtp_tls_mode: TLSMode;
  username: string;
  auth_type: AccountAuthType;
  oauth_expires_at?: string;
  auto_saves_sent: boolean;
  require_imap_id: boolean;
  status: AccountStatus;
  last_error?: string;
  created_at: string;
  updated_at: string;
}

export interface ProbeResult {
  imap_ok: boolean;
  smtp_ok: boolean;
  imap_error?: string;
  smtp_error?: string;
  duration_ms: number;
}

export interface CreateAccountPayload {
  account_name: string;
  email_address: string;
  provider: string;
  imap_host: string;
  imap_port: number;
  imap_tls_mode: TLSMode;
  smtp_host: string;
  smtp_port: number;
  smtp_tls_mode: TLSMode;
  username: string;
  password: string;
  auto_saves_sent?: boolean;
  require_imap_id?: boolean;
  skip_probe?: boolean;
}

export interface UpdateAccountPayload {
  account_name?: string;
  email_address?: string;
  provider?: string;
  imap_host?: string;
  imap_port?: number;
  imap_tls_mode?: TLSMode;
  smtp_host?: string;
  smtp_port?: number;
  smtp_tls_mode?: TLSMode;
  username?: string;
  password?: string;
  auto_saves_sent?: boolean;
  require_imap_id?: boolean;
  status?: 'active' | 'disabled';
}

export function accountOAuthRedirectUri(): string {
  return `${location.origin}${location.pathname}#/accounts`;
}

export async function fetchProvidersApi(): Promise<ProviderPreset[]> {
  const res = await apiRequest<{ ok: boolean; providers: ProviderPreset[] }>('/api/providers');
  return res.providers ?? [];
}

export async function fetchAccountsApi(): Promise<MailAccount[]> {
  const res = await apiRequest<{ ok: boolean; accounts: MailAccount[] }>('/api/accounts', {
    timeoutMs: 20000,
  });
  return res.accounts ?? [];
}

export async function createAccountApi(
  payload: CreateAccountPayload,
): Promise<{ account: MailAccount; probe?: ProbeResult }> {
  const res = await apiRequest<{ ok: boolean; account: MailAccount; probe?: ProbeResult }>(
    '/api/accounts',
    { method: 'POST', body: payload, timeoutMs: 35000 },
  );
  return { account: res.account, probe: res.probe };
}

export async function updateAccountApi(
  id: string,
  payload: UpdateAccountPayload,
): Promise<MailAccount> {
  const res = await apiRequest<{ ok: boolean; account: MailAccount }>(
    `/api/accounts/${encodeURIComponent(id)}`,
    { method: 'PUT', body: payload },
  );
  return res.account;
}

export async function deleteAccountApi(id: string): Promise<void> {
  await apiRequest<{ ok: boolean }>(`/api/accounts/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

export async function testAccountApi(
  id: string,
): Promise<{ ok: boolean; account: MailAccount; probe: ProbeResult }> {
  return apiRequest<{ ok: boolean; account: MailAccount; probe: ProbeResult }>(
    `/api/accounts/${encodeURIComponent(id)}/test`,
    { method: 'POST', timeoutMs: 35000 },
  );
}

export async function reconnectAccountApi(
  id: string,
): Promise<{ ok: boolean; account: MailAccount; probe: ProbeResult }> {
  return apiRequest<{ ok: boolean; account: MailAccount; probe: ProbeResult }>(
    `/api/accounts/${encodeURIComponent(id)}/reconnect`,
    { method: 'POST', timeoutMs: 35000 },
  );
}

export async function startAccountOAuthApi(payload: {
  provider: 'gmail' | 'outlook';
  account_name?: string;
  account_id?: string;
  redirect_uri?: string;
}): Promise<string> {
  const res = await apiRequest<{ ok: boolean; authorize_url: string }>('/api/accounts/oauth/start', {
    method: 'POST',
    body: {
      ...payload,
      redirect_uri: payload.redirect_uri ?? accountOAuthRedirectUri(),
    },
  });
  return res.authorize_url;
}
