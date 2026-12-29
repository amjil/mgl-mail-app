import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import {
  batchMailActionApi,
  downloadAttachmentBlobApi,
  fetchFoldersApi,
  fetchMessageBodyApi,
  fetchMessagesPageApi,
  formatAddress,
  formatAddressDisplay,
  searchMessagesApi,
  syncFolderApi,
  type AttachmentMeta,
  type BatchActionType,
  type FolderInfo,
  type MessageHeader,
} from '@/api/mail';
import { ApiError } from '@/api/client';
import { onWSEvent } from '@/api/ws';
import {
  clearFolderCache,
  enforceCacheLimits,
  getMailDB,
  type CachedAttachment,
  type CachedFolder,
  type CachedMessage,
  type CachedMessageBody,
} from '@/db';
import { t } from '@/i18n';
import { matchesQuery } from '@/utils/search';
import { useUiStore } from './ui';

export type MailFilterMode = 'all' | 'unread' | 'starred';

const AUTO_SYNC_INTERVAL_MS = 90_000;
const VISIBILITY_SYNC_MIN_GAP_MS = 30_000;

export function buildMessageKey(
  accountId: string,
  folderName: string,
  uidValidity: number,
  uid: number,
): string {
  return `${accountId}:${folderName}:${uidValidity}:${uid}`;
}

export function isMessageUnread(flags: string[]): boolean {
  return !flags.some((f) => f.toLowerCase() === '\\seen');
}

export function isMessageStarred(flags: string[]): boolean {
  return flags.some((f) => f.toLowerCase() === '\\flagged');
}

function headerToCached(accountId: string, h: MessageHeader, now: number): CachedMessage {
  return {
    id: buildMessageKey(accountId, h.folder_name, h.uid_validity, h.uid),
    accountId,
    folderName: h.folder_name,
    uidValidity: h.uid_validity,
    uid: h.uid,
    messageId: h.message_id,
    subject: h.subject || '',
    from: formatAddressDisplay(h.from) || h.from?.[0]?.address || '',
    fromEmail: h.from?.[0]?.address || '',
    to: (h.to || []).map(formatAddress).filter(Boolean),
    cc: (h.cc || []).map(formatAddress).filter(Boolean),
    date: h.date,
    size: h.size,
    flags: h.flags || [],
    hasAttachments: Boolean(h.has_attachments),
    cachedAt: now,
  };
}

export const useMailStore = defineStore('mail', () => {
  const activeAccountId = ref('');
  const folders = ref<FolderInfo[]>([]);
  const activeFolderName = ref('INBOX');
  const activeUIDValidity = ref(0);

  const messages = ref<CachedMessage[]>([]);
  const bodySnippetMap = ref<Record<string, string>>({});
  const searchQuery = ref('');
  const filterMode = ref<MailFilterMode>('all');

  const serverSearchActive = ref(false);
  const serverSearchLoading = ref(false);
  const serverSearchTotal = ref(0);
  const serverSearchResults = ref<CachedMessage[]>([]);

  const selectedMessageKey = ref('');
  const activeBody = ref<CachedMessageBody | null>(null);
  const activeAttachments = ref<AttachmentMeta[]>([]);
  const activeInlineAttachments = ref<AttachmentMeta[]>([]);

  const selectedUids = ref<number[]>([]);
  const syncing = ref(false);
  const loadingFolders = ref(false);
  const loadingBody = ref(false);
  const loadingMore = ref(false);
  const hasMore = ref(true);

  let wsBound = false;
  let folderLoadSeq = 0;
  let bodyLoadSeq = 0;
  let autoSyncTimer = 0;
  let lastSyncedAt = 0;
  let visibilityBound = false;

  const activeFolder = computed(
    () => folders.value.find((f) => f.raw_name === activeFolderName.value) ?? null,
  );

  const selectedMessage = computed(
    () =>
      messages.value.find((m) => m.id === selectedMessageKey.value) ??
      serverSearchResults.value.find((m) => m.id === selectedMessageKey.value) ??
      null,
  );

  function passesFilter(m: CachedMessage): boolean {
    if (filterMode.value === 'unread') return isMessageUnread(m.flags);
    if (filterMode.value === 'starred') return isMessageStarred(m.flags);
    return true;
  }

  const filteredMessages = computed(() => {
    if (serverSearchActive.value) {
      return serverSearchResults.value.filter(passesFilter);
    }
    const base = messages.value.filter(passesFilter);
    const q = searchQuery.value.trim();
    if (!q) return base;
    return base.filter((m) =>
      matchesQuery(
        [m.subject, m.from, m.fromEmail, m.to.join(' '), m.snippet, bodySnippetMap.value[m.id]],
        q,
      ),
    );
  });

  const allFilteredSelected = computed(() => {
    if (!filteredMessages.value.length) return false;
    const set = new Set(selectedUids.value);
    return filteredMessages.value.every((m) => set.has(m.uid));
  });

  function bindWSEvents(): void {
    if (wsBound) return;
    wsBound = true;
    onWSEvent((env) => {
      if (!env.account_id || env.account_id !== activeAccountId.value) return;
      const folder = typeof env.payload?.folder === 'string' ? env.payload.folder : '';
      if (env.type === 'mail.sync.started' && folder === activeFolderName.value) {
        syncing.value = true;
      } else if (env.type === 'mail.sync.completed' || env.type === 'mail.sync.failed') {
        if (folder === activeFolderName.value) syncing.value = false;
      } else if (env.type === 'mail.message.new' && folder === activeFolderName.value) {
        if (!syncing.value) void syncActiveFolder({ silent: true });
      }
    });
  }

  function onVisibilityChange(): void {
    if (document.visibilityState !== 'visible') return;
    if (!navigator.onLine || !activeAccountId.value || syncing.value) return;
    if (Date.now() - lastSyncedAt >= VISIBILITY_SYNC_MIN_GAP_MS) {
      void syncActiveFolder({ silent: true });
    }
  }

  function startAutoSync(): void {
    stopAutoSync();
    autoSyncTimer = window.setInterval(() => {
      if (document.visibilityState !== 'visible' || !navigator.onLine) return;
      if (!activeAccountId.value || syncing.value) return;
      void syncActiveFolder({ silent: true });
    }, AUTO_SYNC_INTERVAL_MS);
    if (!visibilityBound) {
      visibilityBound = true;
      document.addEventListener('visibilitychange', onVisibilityChange);
    }
  }

  function stopAutoSync(): void {
    if (autoSyncTimer) {
      window.clearInterval(autoSyncTimer);
      autoSyncTimer = 0;
    }
    if (visibilityBound) {
      visibilityBound = false;
      document.removeEventListener('visibilitychange', onVisibilityChange);
    }
  }

  async function readCachedFolders(accountId: string): Promise<FolderInfo[]> {
    try {
      const rows = await getMailDB().folders.where('accountId').equals(accountId).toArray();
      return rows.map((r) => ({
        raw_name: r.rawName,
        display_name: r.displayName,
        role: (r.role as FolderInfo['role']) || 'custom',
        selectable: true,
        total: r.total,
        unread: r.unread,
        uid_validity: r.uidValidity,
      }));
    } catch {
      return [];
    }
  }

  async function writeCachedFolders(accountId: string, list: FolderInfo[]): Promise<void> {
    try {
      const db = getMailDB();
      const rows: CachedFolder[] = list.map((f) => ({
        key: `${accountId}:${f.raw_name}`,
        accountId,
        rawName: f.raw_name,
        displayName: f.display_name,
        role: f.role,
        total: f.total,
        unread: f.unread,
        uidValidity: f.uid_validity || 0,
      }));
      await db.transaction('rw', db.folders, async () => {
        await db.folders.where('accountId').equals(accountId).delete();
        if (rows.length) await db.folders.bulkPut(rows);
      });
    } catch {
      /* ignore */
    }
  }

  async function readCachedMessages(accountId: string, folderName: string): Promise<CachedMessage[]> {
    try {
      const db = getMailDB();
      const rows = await db.messages
        .where('[accountId+folderName+date]')
        .between([accountId, folderName, 0], [accountId, folderName, Number.MAX_SAFE_INTEGER])
        .reverse()
        .toArray();
      const bodies = await db.message_bodies.where('accountId').equals(accountId).toArray();
      const map: Record<string, string> = {};
      for (const b of bodies) {
        if (b.textBody) map[b.messageKey] = b.textBody.slice(0, 6000);
      }
      bodySnippetMap.value = map;
      return rows;
    } catch {
      return [];
    }
  }

  async function openAccount(accountId: string): Promise<void> {
    bindWSEvents();
    if (!accountId) {
      reset();
      return;
    }
    const changed = activeAccountId.value !== accountId;
    activeAccountId.value = accountId;
    if (changed) {
      selectedMessageKey.value = '';
      activeBody.value = null;
      activeAttachments.value = [];
      activeInlineAttachments.value = [];
      selectedUids.value = [];
      searchQuery.value = '';
      filterMode.value = 'all';
      clearServerSearch();
    }

    const cachedFolders = await readCachedFolders(accountId);
    if (cachedFolders.length) folders.value = cachedFolders;

    loadingFolders.value = true;
    try {
      const remote = await fetchFoldersApi(accountId);
      if (activeAccountId.value !== accountId) return;
      folders.value = remote.filter((f) => f.selectable);
      await writeCachedFolders(accountId, folders.value);
    } catch {
      if (!folders.value.length) {
        folders.value = [
          { raw_name: 'INBOX', display_name: 'INBOX', role: 'inbox', selectable: true, total: 0, unread: 0 },
        ];
      }
      if (!navigator.onLine) {
        useUiStore().pushToast(t('offlineCachedOnly'));
      }
    } finally {
      loadingFolders.value = false;
    }

    const inbox = folders.value.find((f) => f.role === 'inbox') ?? folders.value[0];
    const targetFolder = folders.value.some((f) => f.raw_name === activeFolderName.value)
      ? activeFolderName.value
      : (inbox?.raw_name || 'INBOX');
    await selectFolder(targetFolder);
  }

  async function selectFolder(folderName: string): Promise<void> {
    const accId = activeAccountId.value;
    if (!accId) return;
    const seq = ++folderLoadSeq;

    activeFolderName.value = folderName;
    selectedMessageKey.value = '';
    activeBody.value = null;
    activeAttachments.value = [];
    activeInlineAttachments.value = [];
    selectedUids.value = [];
    clearServerSearch();
    hasMore.value = true;

    const cached = await readCachedMessages(accId, folderName);
    if (seq !== folderLoadSeq) return;
    messages.value = cached;
    activeUIDValidity.value = cached[0]?.uidValidity || activeFolder.value?.uid_validity || 0;

    if (navigator.onLine) {
      await syncActiveFolder({ expectedSeq: seq, silent: false });
    }
  }

  async function syncActiveFolder(
    opts: { expectedSeq?: number; silent?: boolean } = {},
  ): Promise<void> {
    const expectedSeq = opts.expectedSeq ?? folderLoadSeq;
    const silent = Boolean(opts.silent);
    const accId = activeAccountId.value;
    const folder = activeFolderName.value;
    if (!accId || !folder || syncing.value) return;

    syncing.value = true;
    const ui = useUiStore();
    try {
      const minCachedUid = messages.value.reduce((min, m) => (min === 0 || m.uid < min ? m.uid : min), 0);
      const forceInitial = messages.value.length === 0;

      const res = await syncFolderApi(accId, folder, {
        limit: 100,
        minCachedUid: forceInitial ? 0 : minCachedUid,
        forceInitial,
      });
      if (expectedSeq !== folderLoadSeq || activeAccountId.value !== accId || activeFolderName.value !== folder) {
        return;
      }

      lastSyncedAt = Date.now();
      const db = getMailDB();
      if (res.uid_validity_changed) {
        await clearFolderCache(accId, folder);
        if (!silent) ui.pushToast(t('uidValidityReset'));
      } else if (res.reconciled && res.reconcile_from_uid) {
        // Drop messages deleted or moved away in other clients.
        const alive = new Set<number>(res.existing_uids || []);
        for (const nm of res.new_messages) alive.add(nm.uid);
        const staleKeys = messages.value
          .filter((m) => m.uid >= res.reconcile_from_uid! && !alive.has(m.uid))
          .map((m) => m.id);
        if (staleKeys.length) {
          await db.transaction('rw', [db.messages, db.message_bodies, db.attachments], async () => {
            await db.messages.bulkDelete(staleKeys);
            await db.message_bodies.bulkDelete(staleKeys);
            await db.attachments.where('messageKey').anyOf(staleKeys).delete();
          });
          if (selectedMessage.value && staleKeys.includes(selectedMessage.value.id)) {
            closeMessage();
          }
        }
      }

      activeUIDValidity.value = res.uid_validity;
      const now = Date.now();

      await db.transaction('rw', [db.messages, db.sync_states], async () => {
        if (res.new_messages.length) {
          await db.messages.bulkPut(res.new_messages.map((h) => headerToCached(accId, h, now)));
        }
        for (const upd of res.flag_updates) {
          const key = buildMessageKey(accId, folder, res.uid_validity, upd.uid);
          await db.messages.update(key, { flags: upd.flags });
        }
        await db.sync_states.put({
          key: `${accId}:${folder}`,
          accountId: accId,
          folderName: folder,
          uidValidity: res.uid_validity,
          lastUid: res.last_uid,
          highestModseq: String(res.highest_modseq || 0),
          lastSyncedAt: now,
        });
      });

      messages.value = await readCachedMessages(accId, folder);
      hasMore.value = messages.value.length < res.total_messages;

      const curFolder = folders.value.find((f) => f.raw_name === folder);
      if (curFolder) {
        curFolder.total = res.total_messages;
        curFolder.uid_validity = res.uid_validity;
        curFolder.unread = messages.value.filter((m) => isMessageUnread(m.flags)).length;
      }
    } catch (err) {
      if (!silent && navigator.onLine) {
        ui.pushToast(err instanceof Error ? err.message : 'Sync failed', 'error');
      }
    } finally {
      syncing.value = false;
    }
  }

  async function runServerSearch(): Promise<void> {
    const accId = activeAccountId.value;
    const folder = activeFolderName.value;
    const q = searchQuery.value.trim();
    const unread = filterMode.value === 'unread';
    const starred = filterMode.value === 'starred';
    if (!accId || !folder || (!q && !unread && !starred)) {
      clearServerSearch();
      return;
    }

    serverSearchLoading.value = true;
    try {
      const res = await searchMessagesApi(accId, {
        folder,
        q,
        unread,
        starred,
        limit: 50,
      });
      const now = Date.now();
      serverSearchResults.value = res.messages.map((h) => headerToCached(accId, h, now));
      serverSearchTotal.value = res.total_matched;
      serverSearchActive.value = true;
      selectedUids.value = [];
    } catch (err) {
      useUiStore().pushToast(err instanceof Error ? err.message : 'Search failed', 'error');
    } finally {
      serverSearchLoading.value = false;
    }
  }

  function clearServerSearch(): void {
    serverSearchActive.value = false;
    serverSearchTotal.value = 0;
    serverSearchResults.value = [];
  }

  async function loadOlderMessages(): Promise<void> {
    const accId = activeAccountId.value;
    const folder = activeFolderName.value;
    if (!accId || !folder || loadingMore.value || !hasMore.value) return;

    const oldest = messages.value.reduce((min, m) => (min === 0 || m.uid < min ? m.uid : min), 0);
    if (!oldest) {
      hasMore.value = false;
      return;
    }

    loadingMore.value = true;
    try {
      const page = await fetchMessagesPageApi(accId, {
        folder,
        uidValidity: activeUIDValidity.value,
        beforeUid: oldest,
        limit: 50,
      });
      if (page.uid_validity_changed) {
        await clearFolderCache(accId, folder);
      }
      const db = getMailDB();
      const now = Date.now();
      if (page.messages.length) {
        await db.messages.bulkPut(page.messages.map((h) => headerToCached(accId, h, now)));
      }
      hasMore.value = page.has_more;
      messages.value = await readCachedMessages(accId, folder);
    } catch (err) {
      useUiStore().pushToast(err instanceof Error ? err.message : 'Load failed', 'error');
    } finally {
      loadingMore.value = false;
    }
  }

  async function openMessage(msg: CachedMessage): Promise<void> {
    const seq = ++bodyLoadSeq;
    selectedMessageKey.value = msg.id;
    activeBody.value = null;
    activeAttachments.value = [];
    activeInlineAttachments.value = [];

    const db = getMailDB();
    const now = Date.now();

    const cachedBody = await db.message_bodies.get(msg.id);
    const cachedAtts = await db.attachments.where('messageKey').equals(msg.id).toArray();
    if (seq !== bodyLoadSeq) return;

    if (cachedBody) {
      activeBody.value = cachedBody;
      activeAttachments.value = cachedAtts.filter((a) => !a.isInline).map(cachedAttToMeta);
      activeInlineAttachments.value = cachedAtts.filter((a) => a.isInline).map(cachedAttToMeta);
      void db.message_bodies.update(msg.id, { lastAccessedAt: now });
      if (isMessageUnread(msg.flags) && navigator.onLine) {
        void runBatchAction('read', [msg.uid]);
      }
      return;
    }

    loadingBody.value = true;
    try {
      const res = await fetchMessageBodyApi(msg.accountId, msg.uid, msg.folderName, msg.uidValidity);
      if (seq !== bodyLoadSeq) return;

      const bodyRow: CachedMessageBody = {
        messageKey: msg.id,
        accountId: msg.accountId,
        folderName: msg.folderName,
        inReplyTo: res.in_reply_to,
        replyTo: (res.reply_to || []).map(formatAddress),
        textBody: res.text_body,
        htmlBody: res.html_body,
        byteSize: new Blob([res.text_body || '', res.html_body || '']).size,
        cachedAt: now,
        lastAccessedAt: now,
      };

      const allAtts = [...(res.attachments || []), ...(res.inline_attachments || [])];
      const attRows: CachedAttachment[] = allAtts.map((a) => ({
        id: `${msg.id}:${a.part_id}`,
        messageKey: msg.id,
        accountId: msg.accountId,
        partId: a.part_id,
        filename: a.filename,
        contentType: a.content_type,
        size: a.size,
        contentId: a.content_id,
        isInline: a.is_inline,
        dangerous: a.dangerous,
        byteSize: 0,
        lastAccessedAt: now,
      }));

      await db.transaction('rw', [db.messages, db.message_bodies, db.attachments], async () => {
        await db.message_bodies.put(bodyRow);
        if (res.snippet) {
          await db.messages.update(msg.id, { snippet: res.snippet, flags: res.flags });
        }
        await db.attachments.where('messageKey').equals(msg.id).delete();
        if (attRows.length) await db.attachments.bulkPut(attRows);
      });

      activeBody.value = bodyRow;
      activeAttachments.value = res.attachments || [];
      activeInlineAttachments.value = res.inline_attachments || [];
      if (res.text_body) {
        bodySnippetMap.value = { ...bodySnippetMap.value, [msg.id]: res.text_body.slice(0, 6000) };
      }
      for (const list of [messages.value, serverSearchResults.value]) {
        const hit = list.find((m) => m.id === msg.id);
        if (hit && res.snippet) hit.snippet = res.snippet;
      }

      void enforceCacheLimits();

      if (isMessageUnread(msg.flags)) {
        void runBatchAction('read', [msg.uid]);
      }
    } catch (err) {
      if (err instanceof ApiError && err.code === 'uid_validity_changed') {
        await syncActiveFolder();
      } else {
        useUiStore().pushToast(err instanceof Error ? err.message : 'Failed to load body', 'error');
      }
    } finally {
      if (seq === bodyLoadSeq) loadingBody.value = false;
    }
  }

  function closeMessage(): void {
    selectedMessageKey.value = '';
    activeBody.value = null;
    activeAttachments.value = [];
    activeInlineAttachments.value = [];
  }

  async function getAttachmentBlob(
    msg: CachedMessage,
    att: AttachmentMeta,
  ): Promise<{ blob: Blob; dangerous: boolean }> {
    const db = getMailDB();
    const attId = `${msg.id}:${att.part_id}`;
    const existing = await db.attachments.get(attId);
    if (existing?.blob) {
      void db.attachments.update(attId, { lastAccessedAt: Date.now() });
      return { blob: existing.blob, dangerous: existing.dangerous };
    }

    const res = await downloadAttachmentBlobApi(
      msg.accountId,
      msg.uid,
      att.part_id,
      msg.folderName,
      msg.uidValidity,
    );

    if (res.blob.size <= 5 * 1024 * 1024) {
      await db.attachments.put({
        id: attId,
        messageKey: msg.id,
        accountId: msg.accountId,
        partId: att.part_id,
        filename: att.filename,
        contentType: att.content_type,
        size: att.size || res.blob.size,
        contentId: att.content_id,
        isInline: att.is_inline,
        dangerous: att.dangerous || res.dangerous,
        blob: res.blob,
        byteSize: res.blob.size,
        lastAccessedAt: Date.now(),
      });
      void enforceCacheLimits();
    }
    return res;
  }

  async function runBatchAction(
    action: BatchActionType,
    uids: number[],
    targetFolder?: string,
  ): Promise<boolean> {
    const accId = activeAccountId.value;
    const folder = activeFolderName.value;
    const uv =
      activeUIDValidity.value ||
      messages.value.find((m) => uids.includes(m.uid))?.uidValidity ||
      serverSearchResults.value.find((m) => uids.includes(m.uid))?.uidValidity ||
      0;
    if (!accId || !folder || !uids.length) return false;

    try {
      await batchMailActionApi(accId, {
        folder,
        uid_validity: uv,
        uids,
        action,
        target_folder: targetFolder,
      });

      const db = getMailDB();
      const uidSet = new Set(uids);

      if (action === 'move' || action === 'trash' || action === 'expunge') {
        const dropKeys = [
          ...messages.value.filter((m) => uidSet.has(m.uid)).map((m) => m.id),
          ...serverSearchResults.value.filter((m) => uidSet.has(m.uid)).map((m) => m.id),
        ];
        if (dropKeys.length) {
          await db.transaction('rw', [db.messages, db.message_bodies, db.attachments], async () => {
            await db.messages.bulkDelete(dropKeys);
            await db.message_bodies.bulkDelete(dropKeys);
            await db.attachments.where('messageKey').anyOf(dropKeys).delete();
          });
        }
        if (selectedMessage.value && uidSet.has(selectedMessage.value.uid)) {
          closeMessage();
        }
        messages.value = messages.value.filter((m) => !uidSet.has(m.uid));
        serverSearchResults.value = serverSearchResults.value.filter((m) => !uidSet.has(m.uid));
      } else {
        const applyFlags = (list: CachedMessage[]) => {
          for (const m of list) {
            if (!uidSet.has(m.uid)) continue;
            const next = new Set(m.flags);
            if (action === 'read') next.add('\\Seen');
            if (action === 'unread') {
              for (const f of next) if (f.toLowerCase() === '\\seen') next.delete(f);
            }
            if (action === 'star') next.add('\\Flagged');
            if (action === 'unstar') {
              for (const f of next) if (f.toLowerCase() === '\\flagged') next.delete(f);
            }
            m.flags = [...next];
            void db.messages.update(m.id, { flags: m.flags });
          }
        };
        applyFlags(messages.value);
        applyFlags(serverSearchResults.value);
      }

      selectedUids.value = selectedUids.value.filter((u) => !uidSet.has(u));
      const curFolder = folders.value.find((f) => f.raw_name === folder);
      if (curFolder) {
        curFolder.unread = messages.value.filter((m) => isMessageUnread(m.flags)).length;
      }
      return true;
    } catch (err) {
      if (err instanceof ApiError && err.code === 'uid_validity_changed') {
        await syncActiveFolder();
      } else {
        useUiStore().pushToast(err instanceof Error ? err.message : 'Action failed', 'error');
      }
      return false;
    }
  }

  function toggleUidSelected(uid: number): void {
    if (selectedUids.value.includes(uid)) {
      selectedUids.value = selectedUids.value.filter((u) => u !== uid);
    } else {
      selectedUids.value = [...selectedUids.value, uid];
    }
  }

  function toggleSelectAllFiltered(): void {
    if (allFilteredSelected.value) {
      selectedUids.value = [];
    } else {
      selectedUids.value = filteredMessages.value.map((m) => m.uid);
    }
  }

  function clearSelectedUids(): void {
    selectedUids.value = [];
  }

  function reset(): void {
    stopAutoSync();
    activeAccountId.value = '';
    folders.value = [];
    activeFolderName.value = 'INBOX';
    activeUIDValidity.value = 0;
    messages.value = [];
    bodySnippetMap.value = {};
    searchQuery.value = '';
    filterMode.value = 'all';
    clearServerSearch();
    selectedUids.value = [];
    closeMessage();
  }

  return {
    activeAccountId,
    folders,
    activeFolderName,
    activeFolder,
    messages,
    filteredMessages,
    searchQuery,
    filterMode,
    serverSearchActive,
    serverSearchLoading,
    serverSearchTotal,
    selectedMessageKey,
    selectedMessage,
    activeBody,
    activeAttachments,
    activeInlineAttachments,
    selectedUids,
    allFilteredSelected,
    syncing,
    loadingFolders,
    loadingBody,
    loadingMore,
    hasMore,
    openAccount,
    selectFolder,
    syncActiveFolder,
    startAutoSync,
    stopAutoSync,
    runServerSearch,
    clearServerSearch,
    loadOlderMessages,
    openMessage,
    closeMessage,
    getAttachmentBlob,
    runBatchAction,
    toggleUidSelected,
    toggleSelectAllFiltered,
    clearSelectedUids,
    reset,
  };
});

function cachedAttToMeta(a: CachedAttachment): AttachmentMeta {
  return {
    part_id: a.partId,
    filename: a.filename,
    content_type: a.contentType,
    size: a.size,
    content_id: a.contentId,
    is_inline: a.isInline,
    dangerous: a.dangerous,
  };
}
