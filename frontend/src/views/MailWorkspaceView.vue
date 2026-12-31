<script setup lang="ts">
import { attachPullRightRefresh, type MnPullRefreshApi } from 'mgl-common-ui';
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import type { FolderInfo } from '@/api/mail';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import MailReader from '@/components/MailReader.vue';
import { t, type MessageKey } from '@/i18n';
import { attachFieldIme, dismissOwnedIme } from '@/ime';
import { useAccountsStore } from '@/stores/accounts';
import { useComposeStore } from '@/stores/compose';
import {
  isMessageStarred,
  isMessageUnread,
  useMailStore,
  type MailFilterMode,
} from '@/stores/mail';
import { useUiStore } from '@/stores/ui';

const router = useRouter();
const accountsStore = useAccountsStore();
const mail = useMailStore();
const compose = useComposeStore();
const ui = useUiStore();

const selectMode = ref(false);
const batchMoveOpen = ref(false);
const batchExpungeOpen = ref(false);
const foldersDrawerOpen = ref(false);
const readerExpanded = ref(false);
const searchInputRef = ref<HTMLInputElement | null>(null);
const listScrollRef = ref<HTMLElement | null>(null);
const listContentRef = ref<HTMLElement | null>(null);
let searchImeHandle: { destroy: () => void } | null = null;
let ptrHandle: MnPullRefreshApi | null = null;

async function handlePullRefresh(): Promise<void> {
  if (!navigator.onLine) {
    ui.pushToast(t('offlineCachedOnly'));
    return;
  }
  if (mail.serverSearchActive) {
    await mail.runServerSearch();
    return;
  }
  await mail.syncActiveFolder({ silent: false });
}

const ROLE_LABELS: Record<FolderInfo['role'], MessageKey | null> = {
  inbox: 'folderInbox',
  sent: 'folderSent',
  drafts: 'folderDrafts',
  trash: 'folderTrash',
  spam: 'folderSpam',
  archive: 'folderArchive',
  custom: null,
};

const FILTERS: { value: MailFilterMode; key: MessageKey }[] = [
  { value: 'all', key: 'filterAll' },
  { value: 'unread', key: 'filterUnread' },
  { value: 'starred', key: 'filterStarred' },
];

function folderLabel(f: FolderInfo): string {
  const key = ROLE_LABELS[f.role];
  return key ? t(key) : f.display_name;
}

function shortTime(ms: number): string {
  if (!ms) return '';
  const d = new Date(ms);
  const now = new Date();
  if (d.toDateString() === now.toDateString()) {
    return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  }
  return `${d.getMonth() + 1}-${String(d.getDate()).padStart(2, '0')}`;
}

const isTrashFolder = computed(() => mail.activeFolder?.role === 'trash');

const moveTargets = computed(() =>
  mail.folders.filter((f) => f.selectable && f.raw_name !== mail.activeFolderName),
);

function toggleSelectMode(): void {
  selectMode.value = !selectMode.value;
  batchMoveOpen.value = false;
  if (!selectMode.value) mail.clearSelectedUids();
}

function pickFolder(rawName: string): void {
  foldersDrawerOpen.value = false;
  void mail.selectFolder(rawName);
}

function pickAccount(id: string): void {
  foldersDrawerOpen.value = false;
  accountsStore.selectAccount(id);
}

async function handleBatch(
  action: 'read' | 'unread' | 'star' | 'unstar' | 'trash' | 'expunge',
): Promise<void> {
  if (!mail.selectedUids.length) return;
  batchMoveOpen.value = false;
  if (action === 'expunge') {
    batchExpungeOpen.value = true;
    return;
  }
  await mail.runBatchAction(action, [...mail.selectedUids]);
  if (action === 'trash') selectMode.value = false;
}

async function handleBatchMove(targetFolder: string): Promise<void> {
  batchMoveOpen.value = false;
  if (!mail.selectedUids.length) return;
  await mail.runBatchAction('move', [...mail.selectedUids], targetFolder);
  selectMode.value = false;
}

async function confirmBatchExpunge(): Promise<void> {
  batchExpungeOpen.value = false;
  await mail.runBatchAction('expunge', [...mail.selectedUids]);
  selectMode.value = false;
}

function handleComposeNew(): void {
  foldersDrawerOpen.value = false;
  compose.openNew(accountsStore.activeAccount?.id);
}

function handleComposeAction(mode: 'reply' | 'replyAll' | 'forward'): void {
  if (!mail.selectedMessage) return;
  compose.openFromMessage(mode, mail.selectedMessage, mail.activeBody);
}

function onSearchKeyDown(e: KeyboardEvent): void {
  if (e.key === 'Enter') {
    e.preventDefault();
    dismissOwnedIme();
    (e.target as HTMLElement | null)?.blur();
    void mail.runServerSearch();
  }
}

watch(
  () => mail.selectedMessageKey,
  (key) => {
    if (!key) readerExpanded.value = false;
  },
);

watch(
  () => mail.searchQuery,
  (val) => {
    if (!val.trim() && mail.serverSearchActive) {
      mail.clearServerSearch();
    }
  },
);

watch(
  () => accountsStore.activeAccount?.id,
  (id) => {
    if (id && id !== mail.activeAccountId) {
      void mail.openAccount(id);
    }
  },
);

watch(searchInputRef, async (el) => {
  searchImeHandle?.destroy();
  searchImeHandle = null;
  if (!el) return;
  await nextTick();
  if (searchInputRef.value === el) {
    searchImeHandle = attachFieldIme(el);
  }
});

watch(
  [listScrollRef, listContentRef, () => ui.locale] as const,
  ([scrollEl, contentEl]) => {
    ptrHandle?.destroy();
    ptrHandle = null;
    if (!scrollEl || !contentEl) return;
    ptrHandle = attachPullRightRefresh(scrollEl, {
      content: contentEl,
      enabled: () =>
        Boolean(accountsStore.activeAccount) &&
        !mail.syncing &&
        !mail.serverSearchLoading &&
        !foldersDrawerOpen.value &&
        !ui.drawerOpen,
      labels: {
        pull: t('ptrPull'),
        release: t('ptrRelease'),
        refreshing: t('ptrRefreshing'),
      },
      onRefresh: handlePullRefresh,
    });
  },
  { flush: 'post' },
);

onMounted(async () => {
  if (!accountsStore.loaded) {
    try {
      await accountsStore.loadAccounts();
    } catch {
      /* offline cached fallback */
    }
  }
  if (accountsStore.activeAccount?.id) {
    await mail.openAccount(accountsStore.activeAccount.id);
  }
  mail.startAutoSync();
  void compose.refreshDrafts();
});

onBeforeUnmount(() => {
  mail.stopAutoSync();
  ptrHandle?.destroy();
  ptrHandle = null;
  searchImeHandle?.destroy();
  searchImeHandle = null;
});
</script>

<template>
  <section
    class="mail-workspace"
    :class="{
      'has-open-mail': Boolean(mail.selectedMessage),
      'is-reader-expanded': readerExpanded,
      'is-folders-open': foldersDrawerOpen,
    }"
  >
    <!-- Column 1: vertical account switcher, folders, and actions (drawer on mobile) -->
    <aside class="mail-folders">
      <button type="button" class="app-menu-btn" :title="t('menu')" @click="ui.drawerOpen = true">☰</button>

      <button type="button" class="btn btn--primary" @click="handleComposeNew">
        ✎ {{ t('compose') }}
      </button>

      <button
        v-if="compose.drafts.length"
        type="button"
        class="btn"
        @click="foldersDrawerOpen = false; compose.loadDraft(compose.drafts[0])"
      >
        {{ t('drafts') }} ({{ compose.drafts.length }})
      </button>

      <button
        type="button"
        class="btn"
        :disabled="mail.syncing || !accountsStore.activeAccount"
        @click="mail.syncActiveFolder()"
      >
        {{ mail.syncing ? t('syncing') : t('syncNow') }}
      </button>

      <div v-if="accountsStore.accounts.length > 1" class="mail-folders__group">
        <button
          v-for="acc in accountsStore.accounts"
          :key="acc.id"
          type="button"
          class="chip"
          :class="{ 'is-active': acc.id === accountsStore.activeAccount?.id }"
          @click="pickAccount(acc.id)"
        >
          {{ acc.account_name }}
        </button>
      </div>

      <div v-if="accountsStore.activeAccount" class="mail-folders__list">
        <button
          v-for="f in mail.folders"
          :key="f.raw_name"
          type="button"
          class="folder-item"
          :class="{ 'is-active': f.raw_name === mail.activeFolderName }"
          @click="pickFolder(f.raw_name)"
        >
          <span class="folder-item__name">{{ folderLabel(f) }}</span>
          <span v-if="f.unread > 0" class="folder-item__badge">{{ f.unread }}</span>
        </button>
      </div>
    </aside>

    <div class="mail-folders-backdrop" @click="foldersDrawerOpen = false" />

    <!-- Empty-account guidance -->
    <div v-if="!accountsStore.accounts.length && !accountsStore.loading" class="mail-view__body mn-surface">
      <div class="empty-card">
        <p>{{ t('noAccountsYet') }}</p>
        <button type="button" class="btn btn--primary" @click="router.push({ name: 'accounts' })">
          ＋ {{ t('addAccountCta') }}
        </button>
      </div>
    </div>

    <!-- Columns 2 + 3: message list + safe dual-view reader -->
    <template v-else>
      <section class="mail-list-pane">
        <!-- List chrome: mobile drawer triggers + search + server search + filter + select -->
        <div class="mail-list-pane__bar">
          <button
            type="button"
            class="app-menu-btn mobile-only-btn"
            :title="t('menu')"
            @click="ui.drawerOpen = true"
          >
            ☰
          </button>

          <button
            type="button"
            class="btn mobile-only-btn"
            :title="t('folders')"
            @click="foldersDrawerOpen = true"
          >
            {{ mail.activeFolder ? folderLabel(mail.activeFolder) : t('folders') }}
          </button>

          <button
            type="button"
            class="btn btn--primary mobile-only-btn"
            :title="t('compose')"
            @click="handleComposeNew"
          >
            ✎
          </button>

          <input
            ref="searchInputRef"
            v-model="mail.searchQuery"
            type="text"
            class="mn-input mail-search-input"
            :placeholder="t('searchPlaceholder')"
            lang="mn-Mong"
            spellcheck="false"
            autocomplete="off"
            @keydown="onSearchKeyDown"
          />

          <button
            type="button"
            class="btn"
            :class="{ 'is-active': mail.serverSearchActive }"
            :disabled="mail.serverSearchLoading"
            :title="t('searchServer')"
            @click="mail.runServerSearch()"
          >
            {{ mail.serverSearchLoading ? t('searchingServer') : '⌕' }}
          </button>

          <button
            v-if="mail.serverSearchActive"
            type="button"
            class="btn"
            @click="mail.searchQuery = ''; mail.clearServerSearch()"
          >
            {{ t('clearSearch') }}
          </button>

          <div class="mail-filter-chips">
            <button
              v-for="flt in FILTERS"
              :key="flt.value"
              type="button"
              class="chip"
              :class="{ 'is-active': mail.filterMode === flt.value }"
              @click="mail.filterMode = flt.value"
            >
              {{ t(flt.key) }}
            </button>
          </div>

          <button
            type="button"
            class="btn mail-select-btn"
            :class="{ 'is-active': selectMode }"
            @click="toggleSelectMode"
          >
            {{ selectMode ? t('clearSelection') : t('selectMode') }}
          </button>
        </div>

        <!-- Batch action bar: Select All + Flags + Batch Move + Delete -->
        <div v-if="selectMode" class="mail-batch-bar">
          <button
            type="button"
            class="btn"
            :class="{ 'is-active': mail.allFilteredSelected }"
            @click="mail.toggleSelectAllFiltered()"
          >
            {{ t('selectAll') }}
          </button>
          <span v-if="mail.selectedUids.length" class="mail-batch-bar__count">
            {{ mail.selectedUids.length }}
          </span>
          <template v-if="mail.selectedUids.length">
            <button type="button" class="btn" @click="handleBatch('read')">{{ t('markRead') }}</button>
            <button type="button" class="btn" @click="handleBatch('unread')">{{ t('markUnread') }}</button>
            <button type="button" class="btn" @click="handleBatch('star')">{{ t('star') }}</button>
            <button type="button" class="btn" @click="handleBatch('unstar')">{{ t('unstar') }}</button>

            <div class="batch-move-wrap">
              <button type="button" class="btn" @click="batchMoveOpen = !batchMoveOpen">
                {{ t('moveTo') }} ▾
              </button>
              <div v-if="batchMoveOpen" class="batch-move-menu">
                <button
                  v-for="f in moveTargets"
                  :key="f.raw_name"
                  type="button"
                  class="reader-move-item"
                  @click="handleBatchMove(f.raw_name)"
                >
                  {{ folderLabel(f) }}
                </button>
              </div>
            </div>

            <button
              type="button"
              class="btn btn--danger"
              @click="handleBatch(isTrashFolder ? 'expunge' : 'trash')"
            >
              {{ isTrashFolder ? t('deleteForever') : t('moveToTrash') }}
            </button>
          </template>
        </div>

        <!-- Vertical message cards -->
        <div ref="listScrollRef" class="mail-list-scroll mn-surface">
          <div ref="listContentRef" class="mail-list-inner">
            <div v-if="mail.serverSearchActive" class="mail-search-tag">
              {{ t('serverSearchActive') }} ({{ mail.serverSearchTotal }})
            </div>

            <div v-if="!mail.filteredMessages.length" class="mail-list-empty">
              {{ mail.syncing || mail.serverSearchLoading ? t('syncing') : t('noMessages') }}
            </div>

            <div v-else class="mail-cards">
              <article
                v-for="m in mail.filteredMessages"
                :key="m.id"
                class="mail-card"
                :class="{
                  'is-unread': isMessageUnread(m.flags),
                  'is-selected': m.id === mail.selectedMessageKey || mail.selectedUids.includes(m.uid),
                }"
                @click="selectMode ? mail.toggleUidSelected(m.uid) : mail.openMessage(m)"
              >
                <div class="mail-card__head">
                  <input
                    v-if="selectMode"
                    type="checkbox"
                    class="mail-card__chk"
                    :checked="mail.selectedUids.includes(m.uid)"
                    @click.stop="mail.toggleUidSelected(m.uid)"
                  />
                  <span v-else-if="isMessageUnread(m.flags)" class="mail-card__dot" aria-hidden="true" />
                  <span class="mail-card__from">{{ m.from || m.fromEmail }}</span>
                  <span class="mail-card__date">{{ shortTime(m.date) }}</span>
                </div>

                <div class="mail-card__subject">{{ m.subject || t('noSubject') }}</div>
                <div v-if="m.snippet" class="mail-card__snippet">{{ m.snippet }}</div>

                <div class="mail-card__foot">
                  <button
                    type="button"
                    class="mail-card__star"
                    :class="{ 'is-on': isMessageStarred(m.flags) }"
                    data-mn-ptr-ignore
                    @click.stop="mail.runBatchAction(isMessageStarred(m.flags) ? 'unstar' : 'star', [m.uid])"
                  >
                    {{ isMessageStarred(m.flags) ? '★' : '☆' }}
                  </button>
                  <span v-if="m.hasAttachments" class="mail-card__att" aria-hidden="true">📎</span>
                </div>
              </article>

              <button
                v-if="mail.hasMore && !mail.searchQuery && !mail.serverSearchActive && mail.filterMode === 'all'"
                type="button"
                class="btn mail-load-more"
                :disabled="mail.loadingMore"
                @click="mail.loadOlderMessages()"
              >
                {{ mail.loadingMore ? t('loading') : t('loadMore') }}
              </button>
            </div>
          </div>
        </div>
      </section>

      <MailReader
        class="mail-reader-pane"
        :expanded="readerExpanded"
        @back="mail.closeMessage()"
        @compose-action="handleComposeAction"
        @toggle-expand="readerExpanded = !readerExpanded"
      />
    </template>

    <ConfirmDialog
      :open="batchExpungeOpen"
      :title="t('confirmExpungeTitle')"
      :body="t('confirmExpungeBody')"
      :confirm-label="t('deleteForever')"
      :danger="true"
      @cancel="batchExpungeOpen = false"
      @confirm="confirmBatchExpunge"
    />
  </section>
</template>
