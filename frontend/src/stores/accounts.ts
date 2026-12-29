import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import { fetchAccountsApi, type MailAccount } from '@/api/accounts';
import { getMailDB, type CachedAccount } from '@/db';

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
    account_name: row.accountName,
    email_address: row.emailAddress,
    provider: row.provider,
    status: row.status,
  };
}

export const useAccountsStore = defineStore('accounts', () => {
  const accounts = ref<MailAccount[]>([]);
  const activeAccountId = ref(readStoredActiveId());
  const loaded = ref(false);
  const loading = ref(false);

  const activeAccount = computed(
    () => accounts.value.find((a) => a.id === activeAccountId.value) ?? accounts.value[0] ?? null,
  );

  function applyList(list: MailAccount[]): void {
    accounts.value = list;
    if (!list.length) {
      activeAccountId.value = '';
      writeStoredActiveId('');
      return;
    }
    const stillThere = list.some((a) => a.id === activeAccountId.value);
    if (!stillThere) {
      activeAccountId.value = list[0].id;
      writeStoredActiveId(list[0].id);
    }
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
      await db.accounts.clear();
      if (list.length) await db.accounts.bulkPut(list.map((a) => toCached(a, now)));
    } catch {
      /* ignore */
    }
  }

  async function loadAccounts(): Promise<void> {
    loading.value = true;
    const cached = await readCachedAccounts();
    if (cached.length) applyList(cached);
    try {
      const remote = await fetchAccountsApi();
      applyList(remote);
      await writeCachedAccounts(remote);
    } catch (err) {
      if (!accounts.value.length) throw err;
    } finally {
      loading.value = false;
      loaded.value = true;
    }
  }

  function selectAccount(id: string): void {
    if (!accounts.value.some((a) => a.id === id)) return;
    activeAccountId.value = id;
    writeStoredActiveId(id);
  }

  function reset(): void {
    accounts.value = [];
    activeAccountId.value = '';
    loaded.value = false;
    loading.value = false;
    writeStoredActiveId('');
  }

  return {
    accounts,
    activeAccountId,
    activeAccount,
    loaded,
    loading,
    loadAccounts,
    selectAccount,
    reset,
  };
});
