import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import {
  createAccountApi,
  deleteAccountApi,
  fetchAccountsApi,
  fetchProvidersApi,
  reconnectAccountApi,
  startAccountOAuthApi,
  testAccountApi,
  updateAccountApi,
  type AccountStatus,
  type CreateAccountPayload,
  type MailAccount,
  type ProbeResult,
  type ProviderPreset,
  type UpdateAccountPayload,
} from '@/api/accounts';
import { onWSEvent } from '@/api/ws';
import { clearAccountCache, getMailDB, type CachedAccount } from '@/db';

const ACTIVE_KEY = 'mgl.mail.activeAccountId';

function readStoredActiveId(): string {
  try {
    return localStorage.getItem(ACTIVE_KEY) || '';
  } catch {
    return '';
  }
}

function writeStoredActiveId(id: string): void {
  try {
    if (id) localStorage.setItem(ACTIVE_KEY, id);
    else localStorage.removeItem(ACTIVE_KEY);
  } catch {
    /* ignore */
  }
}

function toCached(acc: MailAccount, now: number): CachedAccount {
  return {
    id: acc.id,
    accountName: acc.account_name,
    emailAddress: acc.email_address,
    provider: acc.provider,
    status: acc.status,
    updatedAt: now,
  };
}

function fromCached(row: CachedAccount): MailAccount {
  return {
    id: row.id,
    user_id: '',
    account_name: row.accountName,
    email_address: row.emailAddress,
    provider: row.provider,
    imap_host: '',
    imap_port: 993,
    imap_tls_mode: 'ssl',
    smtp_host: '',
    smtp_port: 465,
    smtp_tls_mode: 'ssl',
    username: row.emailAddress,
    auth_type: 'password',
    auto_saves_sent: false,
    require_imap_id: false,
    status: (row.status as AccountStatus) || 'active',
    created_at: '',
    updated_at: '',
  };
}

export const useAccountsStore = defineStore('accounts', () => {
  const providers = ref<ProviderPreset[]>([]);
  const accounts = ref<MailAccount[]>([]);
  const activeAccountId = ref(readStoredActiveId());
  const loaded = ref(false);
  const loading = ref(false);
  let wsBound = false;

  const activeAccount = computed(
    () => accounts.value.find((a) => a.id === activeAccountId.value) ?? accounts.value[0] ?? null,
  );

  function ensureActiveSelection(): void {
    if (!accounts.value.length) {
      activeAccountId.value = '';
      writeStoredActiveId('');
      return;
    }
    if (!accounts.value.some((a) => a.id === activeAccountId.value)) {
      activeAccountId.value = accounts.value[0].id;
      writeStoredActiveId(accounts.value[0].id);
    }
  }

  function bindWSEvents(): void {
    if (wsBound) return;
    wsBound = true;
    onWSEvent((env) => {
      if (env.type !== 'mail.connection.changed' || !env.account_id) return;
      const target = accounts.value.find((a) => a.id === env.account_id);
      if (!target) return;
      const nextStatus = env.payload?.status;
      if (nextStatus === 'active' || nextStatus === 'auth_error' || nextStatus === 'disabled') {
        target.status = nextStatus;
      }
      if (typeof env.payload?.error === 'string') {
        target.last_error = env.payload.error;
      }
    });
  }

  async function readCachedAccounts(): Promise<MailAccount[]> {
    try {
      const rows = await getMailDB().accounts.toArray();
      return rows.map(fromCached);
    } catch {
      return [];
    }
  }

  async function writeCachedAccounts(list: MailAccount[]): Promise<void> {
    try {
      const db = getMailDB();
      const now = Date.now();
      await db.transaction('rw', db.accounts, async () => {
        await db.accounts.clear();
        if (list.length) await db.accounts.bulkPut(list.map((a) => toCached(a, now)));
      });
    } catch {
      /* ignore */
    }
  }

  async function loadProviders(): Promise<ProviderPreset[]> {
    if (providers.value.length) return providers.value;
    providers.value = await fetchProvidersApi();
    return providers.value;
  }

  async function loadAccounts(force = false): Promise<MailAccount[]> {
    bindWSEvents();
    if (loading.value && !force) return accounts.value;
    loading.value = true;
    if (!loaded.value) {
      const cached = await readCachedAccounts();
      if (cached.length) {
        accounts.value = cached;
        ensureActiveSelection();
      }
    }
    try {
      const remote = await fetchAccountsApi();
      accounts.value = remote;
      ensureActiveSelection();
      await writeCachedAccounts(remote);
      return remote;
    } catch (err) {
      if (!accounts.value.length) throw err;
      return accounts.value;
    } finally {
      loading.value = false;
      loaded.value = true;
    }
  }

  function upsertLocal(acc: MailAccount): void {
    const idx = accounts.value.findIndex((a) => a.id === acc.id);
    if (idx >= 0) accounts.value.splice(idx, 1, acc);
    else accounts.value.push(acc);
    ensureActiveSelection();
    void writeCachedAccounts(accounts.value);
  }

  function selectAccount(id: string): void {
    if (!accounts.value.some((a) => a.id === id)) return;
    activeAccountId.value = id;
    writeStoredActiveId(id);
  }

  async function createPasswordAccount(
    payload: CreateAccountPayload,
  ): Promise<{ account: MailAccount; probe?: ProbeResult }> {
    const res = await createAccountApi(payload);
    upsertLocal(res.account);
    selectAccount(res.account.id);
    return res;
  }

  async function updateAccount(id: string, payload: UpdateAccountPayload): Promise<MailAccount> {
    const updated = await updateAccountApi(id, payload);
    upsertLocal(updated);
    return updated;
  }

  async function removeAccount(id: string): Promise<void> {
    await deleteAccountApi(id);
    accounts.value = accounts.value.filter((a) => a.id !== id);
    await clearAccountCache(id);
    ensureActiveSelection();
  }

  async function testAccount(
    id: string,
  ): Promise<{ ok: boolean; account: MailAccount; probe: ProbeResult }> {
    const res = await testAccountApi(id);
    upsertLocal(res.account);
    return res;
  }

  async function reconnectAccount(
    id: string,
  ): Promise<{ ok: boolean; account: MailAccount; probe: ProbeResult }> {
    const res = await reconnectAccountApi(id);
    upsertLocal(res.account);
    return res;
  }

  async function startOAuth(
    provider: 'gmail' | 'outlook',
    opts: { accountName?: string; accountId?: string } = {},
  ): Promise<string> {
    return startAccountOAuthApi({
      provider,
      account_name: opts.accountName,
      account_id: opts.accountId,
    });
  }

  function reset(): void {
    accounts.value = [];
    activeAccountId.value = '';
    loaded.value = false;
    loading.value = false;
    writeStoredActiveId('');
  }

  return {
    providers,
    accounts,
    activeAccountId,
    activeAccount,
    loaded,
    loading,
    loadProviders,
    loadAccounts,
    selectAccount,
    createPasswordAccount,
    updateAccount,
    removeAccount,
    testAccount,
    reconnectAccount,
    startOAuth,
    reset,
  };
});
