import Dexie, { type Table } from 'dexie';

export interface CachedAccount {
  id: string;
  accountName: string;
  emailAddress: string;
  provider: string;
  status: string;
  updatedAt: number;
}

export interface CachedFolder {
  key: string; // `${accountId}:${rawName}`
  accountId: string;
  rawName: string;
  displayName: string;
  role: string;
  total: number;
  unread: number;
  uidValidity: number;
}

export interface CachedMessage {
  id: string; // `${accountId}:${folderName}:${uidValidity}:${uid}`
  accountId: string;
  folderName: string;
  uidValidity: number;
  uid: number;
  messageId?: string;
  subject: string;
  from: string;
  fromEmail?: string;
  to: string[];
  cc?: string[];
  date: number;
  size: number;
  snippet?: string;
  flags: string[];
  hasAttachments: boolean;
  cachedAt: number;
}

export interface CachedMessageBody {
  messageKey: string;
  accountId: string;
  folderName?: string;
  inReplyTo?: string[];
  replyTo?: string[];
  textBody?: string;
  htmlBody?: string;
  byteSize: number;
  cachedAt: number;
  lastAccessedAt: number;
}

export interface CachedAttachment {
  id: string; // `${messageKey}:${partId}`
  messageKey: string;
  accountId: string;
  partId: string;
  filename: string;
  contentType: string;
  size: number;
  contentId?: string;
  isInline: boolean;
  dangerous: boolean;
  blob?: Blob;
  byteSize: number;
  lastAccessedAt: number;
}

export interface LocalDraft {
  id: string;
  accountId: string;
  to: string[];
  cc: string[];
  bcc: string[];
  subject: string;
  blocksJson: string;
  inReplyTo?: string;
  references?: string[];
  verticalMail?: boolean;
  sendStatus?: 'draft' | 'failed' | 'unknown';
  lastError?: string;
  updatedAt: number;
}

export interface LocalSyncState {
  key: string; // `${accountId}:${folderName}`
  accountId: string;
  folderName: string;
  uidValidity: number;
  lastUid: number;
  highestModseq: string;
  lastSyncedAt: number;
}

export class MailDatabase extends Dexie {
  accounts!: Table<CachedAccount, string>;
  folders!: Table<CachedFolder, string>;
  messages!: Table<CachedMessage, string>;
  message_bodies!: Table<CachedMessageBody, string>;
  attachments!: Table<CachedAttachment, string>;
  drafts!: Table<LocalDraft, string>;
  sync_states!: Table<LocalSyncState, string>;

  constructor(userId: string) {
    super(`mgl_mail_db_${userId}`);
    this.version(1).stores({
      accounts: 'id, emailAddress',
      folders: 'key, accountId, role',
      messages: 'id, accountId, [accountId+folderName+date], [accountId+folderName+uid], messageId',
      message_bodies: 'messageKey, accountId, lastAccessedAt',
      attachments: 'id, messageKey, accountId, lastAccessedAt',
      drafts: 'id, accountId, updatedAt',
      sync_states: 'key, accountId',
    });
  }
}

let activeDB: MailDatabase | null = null;
let activeUserId = '';

export function openUserMailDB(userId: string): MailDatabase {
  if (activeDB && activeUserId === userId) return activeDB;
  closeUserMailDB();
  activeDB = new MailDatabase(userId);
  activeUserId = userId;
  return activeDB;
}

export function getMailDB(): MailDatabase {
  if (!activeDB) throw new Error('Mail database is not open');
  return activeDB;
}

export function closeUserMailDB(): void {
  if (activeDB) {
    activeDB.close();
    activeDB = null;
    activeUserId = '';
  }
}

const MAX_BODY_CACHE_BYTES = 150 * 1024 * 1024;
const MAX_ATTACHMENT_CACHE_BYTES = 100 * 1024 * 1024;

/** Evict body and attachment blobs over the soft cache cap. Headers and drafts are kept. */
export async function enforceCacheLimits(): Promise<void> {
  if (!activeDB) return;
  const bodies = await activeDB.message_bodies.orderBy('lastAccessedAt').toArray();
  let totalBody = bodies.reduce((sum, b) => sum + (b.byteSize || 0), 0);
  const dropBodyKeys: string[] = [];
  for (const b of bodies) {
    if (totalBody <= MAX_BODY_CACHE_BYTES) break;
    dropBodyKeys.push(b.messageKey);
    totalBody -= b.byteSize || 0;
  }
  if (dropBodyKeys.length) await activeDB.message_bodies.bulkDelete(dropBodyKeys);

  const atts = await activeDB.attachments.orderBy('lastAccessedAt').toArray();
  let totalAtt = atts.reduce((sum, a) => sum + (a.blob ? a.byteSize || 0 : 0), 0);
  for (const a of atts) {
    if (totalAtt <= MAX_ATTACHMENT_CACHE_BYTES) break;
    if (!a.blob) continue;
    await activeDB.attachments.update(a.id, { blob: undefined, byteSize: 0 });
    totalAtt -= a.byteSize || 0;
  }
}

/** Clear cached folders, messages, bodies, and attachments. Unsent local drafts are kept. */
export async function clearMailCache(): Promise<void> {
  if (!activeDB) return;
  await activeDB.transaction(
    'rw',
    [activeDB.folders, activeDB.messages, activeDB.message_bodies, activeDB.attachments, activeDB.sync_states],
    async () => {
      await activeDB!.folders.clear();
      await activeDB!.messages.clear();
      await activeDB!.message_bodies.clear();
      await activeDB!.attachments.clear();
      await activeDB!.sync_states.clear();
    },
  );
}

/** When the server UIDVALIDITY changes, drop local headers, bodies, and attachments for one folder. */
export async function clearFolderCache(accountId: string, folderName: string): Promise<void> {
  if (!activeDB || !accountId || !folderName) return;
  await activeDB.transaction(
    'rw',
    [activeDB.messages, activeDB.message_bodies, activeDB.attachments, activeDB.sync_states],
    async () => {
      const msgs = await activeDB!.messages
        .where('[accountId+folderName+uid]')
        .between([accountId, folderName, 0], [accountId, folderName, Number.MAX_SAFE_INTEGER])
        .toArray();
      const keys = msgs.map((m) => m.id);
      if (keys.length) {
        await activeDB!.messages.bulkDelete(keys);
        await activeDB!.message_bodies.bulkDelete(keys);
        await activeDB!.attachments.where('messageKey').anyOf(keys).delete();
      }
      await activeDB!.sync_states.delete(`${accountId}:${folderName}`);
    },
  );
}

/** Delete all local cached data and drafts belonging to a removed mailbox account. */
export async function clearAccountCache(accountId: string): Promise<void> {
  if (!activeDB || !accountId) return;
  await activeDB.transaction(
    'rw',
    [
      activeDB.accounts,
      activeDB.folders,
      activeDB.messages,
      activeDB.message_bodies,
      activeDB.attachments,
      activeDB.drafts,
      activeDB.sync_states,
    ],
    async () => {
      await activeDB!.accounts.delete(accountId);
      await activeDB!.folders.where('accountId').equals(accountId).delete();
      await activeDB!.messages.where('accountId').equals(accountId).delete();
      await activeDB!.message_bodies.where('accountId').equals(accountId).delete();
      await activeDB!.attachments.where('accountId').equals(accountId).delete();
      await activeDB!.drafts.where('accountId').equals(accountId).delete();
      await activeDB!.sync_states.where('accountId').equals(accountId).delete();
    },
  );
}
