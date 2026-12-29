import { apiRequest } from './client';

export interface MailAccount {
  id: string;
  account_name: string;
  email_address: string;
  provider: string;
  status: string;
}

/** List mailbox accounts bound to the signed-in user. */
export async function fetchAccountsApi(): Promise<MailAccount[]> {
  const res = await apiRequest<{ ok: boolean; accounts: MailAccount[] }>('/api/accounts', {
    timeoutMs: 20000,
  });
  return res.accounts ?? [];
}
