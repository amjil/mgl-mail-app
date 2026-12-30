<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { attachPullRightRefresh, type MnPullRefreshApi } from 'mgl-common-ui';
import { useRoute, useRouter } from 'vue-router';
import type { MailAccount, ProbeResult } from '@/api/accounts';
import AccountFormModal from '@/components/AccountFormModal.vue';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import { t } from '@/i18n';
import { useAccountsStore } from '@/stores/accounts';
import { useMailStore } from '@/stores/mail';
import { useUiStore } from '@/stores/ui';

const route = useRoute();
const router = useRouter();
const accountsStore = useAccountsStore();
const mailStore = useMailStore();
const ui = useUiStore();

const formOpen = ref(false);
const editingAccount = ref<MailAccount | null>(null);
const deletingAccount = ref<MailAccount | null>(null);
const deleteBusy = ref(false);
const busyId = ref('');
const probeMap = ref<Record<string, ProbeResult>>({});
const bodyScrollRef = ref<HTMLElement | null>(null);
const bodyContentRef = ref<HTMLElement | null>(null);
let ptrHandle: MnPullRefreshApi | null = null;

watch(
  [bodyScrollRef, bodyContentRef, () => ui.locale] as const,
  ([scrollEl, contentEl]) => {
    ptrHandle?.destroy();
    ptrHandle = null;
    if (!scrollEl || !contentEl) return;
    ptrHandle = attachPullRightRefresh(scrollEl, {
      content: contentEl,
      enabled: () =>
        !accountsStore.loading &&
        !formOpen.value &&
        !deletingAccount.value &&
        !ui.drawerOpen,
      labels: {
        pull: t('ptrPull'),
        release: t('ptrRelease'),
        refreshing: t('ptrRefreshing'),
      },
      onRefresh: handleRefresh,
    });
  },
  { flush: 'post' },
);

onBeforeUnmount(() => {
  ptrHandle?.destroy();
  ptrHandle = null;
});

function openAddModal(): void {
  editingAccount.value = null;
  formOpen.value = true;
}

function openEditModal(acc: MailAccount): void {
  editingAccount.value = acc;
  formOpen.value = true;
}

function openMailbox(acc: MailAccount): void {
  accountsStore.selectAccount(acc.id);
  void router.push({ name: 'mail' });
}

function statusLabel(status: MailAccount['status']): string {
  if (status === 'active') return t('statusActive');
  if (status === 'auth_error') return t('statusAuthError');
  return t('statusDisabled');
}

async function handleRefresh(): Promise<void> {
  try {
    await accountsStore.loadAccounts(true);
  } catch (err) {
    ui.pushToast(err instanceof Error ? err.message : t('probeFailed'), 'error');
  }
}

async function handleTest(acc: MailAccount, reconnect = false): Promise<void> {
  busyId.value = acc.id;
  try {
    const res = reconnect
      ? await accountsStore.reconnectAccount(acc.id)
      : await accountsStore.testAccount(acc.id);
    probeMap.value = { ...probeMap.value, [acc.id]: res.probe };
    if (res.ok) ui.pushToast(t('probeSuccess'));
    else ui.pushToast(t('probeFailed'), 'error');
  } catch (err) {
    ui.pushToast(err instanceof Error ? err.message : t('probeFailed'), 'error');
  } finally {
    busyId.value = '';
  }
}

async function handleReauthorizeOAuth(acc: MailAccount): Promise<void> {
  if (acc.provider !== 'gmail' && acc.provider !== 'outlook') return;
  busyId.value = acc.id;
  try {
    const url = await accountsStore.startOAuth(acc.provider, {
      accountName: acc.account_name,
      accountId: acc.id,
    });
    location.assign(url);
  } catch (err) {
    ui.pushToast(err instanceof Error ? err.message : t('oauthBindFailed'), 'error');
    busyId.value = '';
  }
}

async function confirmDelete(): Promise<void> {
  if (!deletingAccount.value) return;
  const targetId = deletingAccount.value.id;
  deleteBusy.value = true;
  try {
    await accountsStore.removeAccount(targetId);
    if (mailStore.activeAccountId === targetId) {
      mailStore.reset();
    }
    ui.pushToast(t('accountDeleted'));
    deletingAccount.value = null;
  } catch (err) {
    ui.pushToast(err instanceof Error ? err.message : t('probeFailed'), 'error');
  } finally {
    deleteBusy.value = false;
  }
}

onMounted(async () => {
  const oauthStatus = typeof route.query.oauth_status === 'string' ? route.query.oauth_status : '';
  const oauthError = typeof route.query.oauth_error === 'string' ? route.query.oauth_error : '';
  const callbackAccId = typeof route.query.account_id === 'string' ? route.query.account_id : '';

  if (oauthStatus) {
    if (oauthStatus === 'ok') {
      ui.pushToast(t('oauthBindSuccess'));
    } else {
      ui.pushToast(oauthError ? `${t('oauthBindFailed')}: ${oauthError}` : t('oauthBindFailed'), 'error');
    }
    await router.replace({ name: 'accounts' });
  }

  try {
    await Promise.all([accountsStore.loadProviders(), accountsStore.loadAccounts(true)]);
    if (callbackAccId) accountsStore.selectAccount(callbackAccId);
  } catch (err) {
    ui.pushToast(err instanceof Error ? err.message : t('probeFailed'), 'error');
  }
});
</script>

<template>
  <section class="mail-view">
    <header class="mail-view__head">
      <button type="button" class="app-menu-btn" :title="t('menu')" @click="ui.drawerOpen = true">☰</button>
      <h1 class="mail-view__title">{{ t('accounts') }}</h1>
      <button type="button" class="btn btn--primary" @click="openAddModal">
        ＋ {{ t('addAccount') }}
      </button>
      <button type="button" class="btn" :disabled="accountsStore.loading" @click="handleRefresh">
        {{ t('refresh') }}
      </button>
    </header>

    <div ref="bodyScrollRef" class="mail-view__body mail-view__body--ptr mn-surface">
      <div ref="bodyContentRef" class="mail-view__body-inner">
        <div v-if="!accountsStore.accounts.length && !accountsStore.loading" class="empty-card">
          <p>{{ t('noAccountsYet') }}</p>
          <button type="button" class="btn btn--primary" @click="openAddModal">
            ＋ {{ t('addAccount') }}
          </button>
        </div>

        <div v-else class="account-list">
          <article
            v-for="acc in accountsStore.accounts"
            :key="acc.id"
            class="account-card"
            :class="{
              'is-active': acc.id === accountsStore.activeAccount?.id,
              'is-error': acc.status === 'auth_error',
              'is-disabled': acc.status === 'disabled',
            }"
          >
            <div class="account-card__top">
              <span class="account-status" :data-status="acc.status">
                <span class="account-status__dot" />
                <span>{{ statusLabel(acc.status) }}</span>
              </span>
              <span class="account-provider-pill">{{ acc.provider }}</span>
            </div>

            <h2 class="account-card__name">{{ acc.account_name }}</h2>
            <p class="account-card__email">{{ acc.email_address }}</p>
            <p v-if="acc.imap_host" class="account-card__meta">
              IMAP {{ acc.imap_host }}:{{ acc.imap_port }} · SMTP {{ acc.smtp_host }}:{{ acc.smtp_port }}
            </p>

            <p v-if="acc.last_error" class="account-card__err">{{ acc.last_error }}</p>

            <div v-if="probeMap[acc.id]" class="probe-box probe-box--inline">
              <span class="probe-line" :class="probeMap[acc.id].imap_ok ? 'is-ok' : 'is-err'">
                IMAP {{ probeMap[acc.id].imap_ok ? '✓' : '✕' }}
              </span>
              <span class="probe-line" :class="probeMap[acc.id].smtp_ok ? 'is-ok' : 'is-err'">
                SMTP {{ probeMap[acc.id].smtp_ok ? '✓' : '✕' }}
              </span>
              <span class="probe-ms">{{ probeMap[acc.id].duration_ms }}ms</span>
            </div>

            <div class="account-card__actions">
              <button type="button" class="btn btn--primary" @click="openMailbox(acc)">
                {{ t('openMailbox') }}
              </button>
              <button
                type="button"
                class="btn"
                :disabled="busyId === acc.id"
                @click="handleTest(acc, false)"
              >
                {{ busyId === acc.id ? t('testing') : t('testConnection') }}
              </button>
              <button
                type="button"
                class="btn"
                :disabled="busyId === acc.id"
                @click="handleTest(acc, true)"
              >
                {{ t('reconnect') }}
              </button>
              <button
                v-if="acc.auth_type === 'oauth2' && acc.status === 'auth_error'"
                type="button"
                class="btn"
                :disabled="busyId === acc.id"
                @click="handleReauthorizeOAuth(acc)"
              >
                {{ t('oauthReauthBtn') }}
              </button>
              <button type="button" class="btn" @click="openEditModal(acc)">
                {{ t('editAccount') }}
              </button>
              <button type="button" class="btn btn--danger" @click="deletingAccount = acc">
                {{ t('deleteAccount') }}
              </button>
            </div>
          </article>
        </div>
      </div>
    </div>

    <AccountFormModal :open="formOpen" :editing="editingAccount" @close="formOpen = false" />

    <ConfirmDialog
      :open="Boolean(deletingAccount)"
      :title="t('deleteAccountConfirmTitle')"
      :body="t('deleteAccountConfirmBody')"
      :confirm-label="t('deleteAccount')"
      :danger="true"
      :busy="deleteBusy"
      @cancel="deletingAccount = null"
      @confirm="confirmDelete"
    />
  </section>
</template>
