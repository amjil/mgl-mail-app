<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import type { FolderInfo } from '@/api/mail';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import MailReader from '@/components/MailReader.vue';
import { t, type MessageKey } from '@/i18n';
import { attachFieldIme } from '@/ime';
import { useAccountsStore } from '@/stores/accounts';
import { useComposeStore } from '@/stores/compose';
import { isMessageStarred, isMessageUnread, useMailStore } from '@/stores/mail';
import { useUiStore } from '@/stores/ui';

const router = useRouter();
const accountsStore = useAccountsStore();
const mail = useMailStore();
const compose = useComposeStore();
const ui = useUiStore();

const selectMode = ref(false);
const batchExpungeOpen = ref(false);
const searchInputRef = ref<HTMLInputElement | null>(null);
let searchImeHandle: { destroy: () => void } | null = null;

const ROLE_LABELS: Record<FolderInfo['role'], MessageKey | null> = {
  inbox: 'folderInbox',
  sent: 'folderSent',
  drafts: 'folderDrafts',
  trash: 'folderTrash',
  spam: 'folderSpam',
  archive: 'folderArchive',
  custom: null,
};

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

function toggleSelectMode(): void {
  selectMode.value = !selectMode.value;
  if (!selectMode.value) mail.clearSelectedUids();
}

async function handleBatch(action: 'read' | 'unread' | 'star' | 'trash' | 'expunge'): Promise<void> {
  if (!mail.selectedUids.length) return;
  if (action === 'expunge') {
    batchExpungeOpen.value = true;
    return;
  }
  await mail.runBatchAction(action, [...mail.selectedUids]);
  if (action === 'trash') selectMode.value = false;
}

async function confirmBatchExpunge(): Promise<void> {
  batchExpungeOpen.value = false;
  await mail.runBatchAction('expunge', [...mail.selectedUids]);
  selectMode.value = false;
}

function handleComposeNew(): void {
  compose.openNew(accountsStore.activeAccount?.id);
}

function handleComposeAction(mode: 'reply' | 'replyAll' | 'forward'): void {
  if (!mail.selectedMessage) return;
  compose.openFromMessage(mode, mail.selectedMessage, mail.activeBody);
}

watch(
  () => accountsStore.activeAccount?.id,
  (id) => {
    if (id && id !== mail.activeAccountId) {
      void mail.openAccount(id);
    }
  },
);

watch(
  searchInputRef,
  async (el) => {
    searchImeHandle?.destroy();
    searchImeHandle = null;
    if (!el) return;
    await nextTick();
    if (searchInputRef.value === el) {
      searchImeHandle = attachFieldIme(el);
    }
  },
);

onMounted(async () => {
  if (!accountsStore.loaded) {
    try {
      await accountsStore.loadAccounts();
    } catch {
      /* Degrade to cached/offline mail when the account list cannot be fetched. */
    }
  }
  if (accountsStore.activeAccount?.id) {
    await mail.openAccount(accountsStore.activeAccount.id);
  }
  void compose.refreshDrafts();
});

onBeforeUnmount(() => {
  searchImeHandle?.destroy();
  searchImeHandle = null;
});
</script>

<template>
  <section class="mail-workspace" :class="{ 'has-open-mail': Boolean(mail.selectedMessage) }">
    <!-- Column 1: vertical account switcher, folders, and actions -->
    <aside class="mail-folders">
      <button type="button" class="app-menu-btn" :title="t('menu')" @click="ui.drawerOpen = true">☰</button>

      <button type="button" class="btn btn--primary" @click="handleComposeNew">
        ✎ {{ t('compose') }}
      </button>

      <button
        v-if="compose.drafts.length"
        type="button"
        class="btn"
        @click="compose.loadDraft(compose.drafts[0])"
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

      <!-- Multi-account switcher -->
      <div v-if="accountsStore.accounts.length > 1" class="mail-folders__group">
        <button
          v-for="acc in accountsStore.accounts"
          :key="acc.id"
          type="button"
          class="chip"
          :class="{ 'is-active': acc.id === accountsStore.activeAccount?.id }"
          @click="accountsStore.selectAccount(acc.id)"
        >
          {{ acc.account_name }}
        </button>
      </div>

      <!-- Folder list -->
      <div v-if="accountsStore.activeAccount" class="mail-folders__list">
        <button
          v-for="f in mail.folders"
          :key="f.raw_name"
          type="button"
          class="folder-item"
          :class="{ 'is-active': f.raw_name === mail.activeFolderName }"
          @click="mail.selectFolder(f.raw_name)"
        >
          <span class="folder-item__name">{{ folderLabel(f) }}</span>
          <span v-if="f.unread > 0" class="folder-item__badge">{{ f.unread }}</span>
        </button>
      </div>
    </aside>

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
        <!-- List chrome: local search + selection toggle -->
        <div class="mail-list-pane__bar">
          <input
            ref="searchInputRef"
            v-model="mail.searchQuery"
            type="text"
            class="mn-input mail-search-input"
            :placeholder="t('searchPlaceholder')"
            lang="mn-Mong"
            spellcheck="false"
            autocomplete="off"
          />
          <button
            type="button"
            class="btn mail-select-btn"
            :class="{ 'is-active': selectMode }"
            @click="toggleSelectMode"
          >
            {{ selectMode ? t('clearSelection') : t('selectMode') }}
          </button>
        </div>

        <!-- Batch action bar -->
        <div v-if="selectMode && mail.selectedUids.length" class="mail-batch-bar">
          <span class="mail-batch-bar__count">{{ mail.selectedUids.length }}</span>
          <button type="button" class="btn" @click="handleBatch('read')">{{ t('markRead') }}</button>
          <button type="button" class="btn" @click="handleBatch('unread')">{{ t('markUnread') }}</button>
          <button type="button" class="btn" @click="handleBatch('star')">{{ t('star') }}</button>
          <button
            type="button"
            class="btn btn--danger"
            @click="handleBatch(isTrashFolder ? 'expunge' : 'trash')"
          >
            {{ isTrashFolder ? t('deleteForever') : t('moveToTrash') }}
          </button>
        </div>

        <!-- Vertical message cards (scroll left → right) -->
        <div class="mail-list-scroll mn-surface">
          <div v-if="!mail.filteredMessages.length" class="mail-list-empty">
            {{ mail.syncing ? t('syncing') : t('noMessages') }}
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
                  @click.stop="mail.runBatchAction(isMessageStarred(m.flags) ? 'unstar' : 'star', [m.uid])"
                >
                  {{ isMessageStarred(m.flags) ? '★' : '☆' }}
                </button>
                <span v-if="m.hasAttachments" class="mail-card__att" aria-hidden="true">📎</span>
              </div>
            </article>

            <button
              v-if="mail.hasMore && !mail.searchQuery"
              type="button"
              class="btn mail-load-more"
              :disabled="mail.loadingMore"
              @click="mail.loadOlderMessages()"
            >
              {{ mail.loadingMore ? t('loading') : t('loadMore') }}
            </button>
          </div>
        </div>
      </section>

      <!-- Column 3: safe dual-view reader -->
      <MailReader
        class="mail-reader-pane"
        @back="mail.closeMessage()"
        @compose-action="handleComposeAction"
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
