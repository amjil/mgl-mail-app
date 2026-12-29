import { apiBase, apiRequest, ApiError, getStoredToken } from './client';

export interface FolderInfo {
  raw_name: string;
  display_name: string;
  role: 'inbox' | 'sent' | 'drafts' | 'trash' | 'spam' | 'archive' | 'custom';
  delimiter?: string;
  selectable: boolean;
  total: number;
  unread: number;
  uid_validity?: number;
}

export interface AddressInfo {
  name?: string;
  address: string;
}

export interface MessageHeader {
  uid: number;
  uid_validity: number;
  folder_name: string;
  message_id?: string;
  subject: string;
  from: AddressInfo[];
  to: AddressInfo[];
  cc?: AddressInfo[];
  date: number;
  size: number;
  flags: string[];
  has_attachments: boolean;
}

export interface FlagUpdate {
  uid: number;
  flags: string[];
}

export interface SyncResult {
  folder_name: string;
  uid_validity: number;
  uid_validity_changed: boolean;
  last_uid: number;
  highest_modseq: number;
  total_messages: number;
  reconciled: boolean;
  reconcile_from_uid?: number;
  existing_uids?: number[];
  new_messages: MessageHeader[];
  flag_updates: FlagUpdate[];
}

export interface SearchMessagesResult {
  folder_name: string;
  uid_validity: number;
  query: string;
  total_matched: number;
  messages: MessageHeader[];
}

export interface ListMessagesResult {
  folder_name: string;
  uid_validity: number;
  uid_validity_changed: boolean;
  total_messages: number;
  has_more: boolean;
  next_before_uid?: number;
  messages: MessageHeader[];
}

export interface AttachmentMeta {
  part_id: string;
  filename: string;
  content_type: string;
  size: number;
  content_id?: string;
  is_inline: boolean;
  dangerous: boolean;
}

export interface MessageBodyResult {
  uid: number;
  uid_validity: number;
  folder_name: string;
  message_id?: string;
  in_reply_to?: string[];
  subject: string;
  from: AddressInfo[];
  to: AddressInfo[];
  cc?: AddressInfo[];
  reply_to?: AddressInfo[];
  date: number;
  flags: string[];
  text_body?: string;
  html_body?: string;
  snippet?: string;
  inline_attachments: AttachmentMeta[];
  attachments: AttachmentMeta[];
}

export type BatchActionType =
  | 'read'
  | 'unread'
  | 'star'
  | 'unstar'
  | 'move'
  | 'trash'
  | 'expunge';

export interface BatchActionPayload {
  folder: string;
  uid_validity: number;
  uids: number[];
  action: BatchActionType;
  target_folder?: string;
}

export async function fetchFoldersApi(accountId: string): Promise<FolderInfo[]> {
  const res = await apiRequest<{ ok: boolean; folders: FolderInfo[] }>(
    `/api/accounts/${encodeURIComponent(accountId)}/folders`,
    { timeoutMs: 30000 },
  );
  return res.folders ?? [];
}

export async function syncFolderApi(
  accountId: string,
  folder: string,
  opts: { limit?: number; minCachedUid?: number; forceInitial?: boolean } = {},
): Promise<SyncResult> {
  const res = await apiRequest<{ ok: boolean; sync: SyncResult }>(
    `/api/accounts/${encodeURIComponent(accountId)}/sync`,
    {
      method: 'POST',
      body: {
        folder,
        limit: opts.limit ?? 100,
        min_cached_uid: opts.minCachedUid || 0,
        force_initial: Boolean(opts.forceInitial),
      },
      timeoutMs: 35000,
    },
  );
  return res.sync;
}

export async function searchMessagesApi(
  accountId: string,
  params: {
    folder: string;
    q?: string;
    unread?: boolean;
    starred?: boolean;
    limit?: number;
  },
): Promise<SearchMessagesResult> {
  const res = await apiRequest<{ ok: boolean; data: SearchMessagesResult }>(
    `/api/accounts/${encodeURIComponent(accountId)}/messages/search`,
    {
      query: {
        folder: params.folder,
        q: params.q || undefined,
        unread: params.unread ? 'true' : undefined,
        starred: params.starred ? 'true' : undefined,
        limit: params.limit ?? 50,
      },
      timeoutMs: 35000,
    },
  );
  return res.data;
}

export async function fetchMessagesPageApi(
  accountId: string,
  params: { folder: string; uidValidity?: number; beforeUid?: number; limit?: number },
): Promise<ListMessagesResult> {
  const res = await apiRequest<{ ok: boolean; data: ListMessagesResult }>(
    `/api/accounts/${encodeURIComponent(accountId)}/messages`,
    {
      query: {
        folder: params.folder,
        uid_validity: params.uidValidity || undefined,
        before_uid: params.beforeUid || undefined,
        limit: params.limit ?? 50,
      },
      timeoutMs: 30000,
    },
  );
  return res.data;
}

export async function fetchMessageBodyApi(
  accountId: string,
  uid: number,
  folder: string,
  uidValidity: number,
): Promise<MessageBodyResult> {
  const res = await apiRequest<{ ok: boolean; message: MessageBodyResult }>(
    `/api/accounts/${encodeURIComponent(accountId)}/messages/${uid}/body`,
    {
      query: { folder, uid_validity: uidValidity },
      timeoutMs: 35000,
    },
  );
  return res.message;
}

export async function batchMailActionApi(
  accountId: string,
  payload: BatchActionPayload,
): Promise<void> {
  await apiRequest<{ ok: boolean }>(
    `/api/accounts/${encodeURIComponent(accountId)}/messages/actions`,
    {
      method: 'POST',
      body: payload,
      timeoutMs: 30000,
    },
  );
}

export async function downloadAttachmentBlobApi(
  accountId: string,
  uid: number,
  partId: string,
  folder: string,
  uidValidity: number,
): Promise<{ blob: Blob; dangerous: boolean }> {
  const url = new URL(
    `${apiBase()}/api/accounts/${encodeURIComponent(accountId)}/messages/${uid}/attachments/${encodeURIComponent(partId)}`,
  );
  url.searchParams.set('folder', folder);
  if (uidValidity) url.searchParams.set('uid_validity', String(uidValidity));

  const headers: Record<string, string> = {};
  const tok = getStoredToken();
  if (tok) headers.Authorization = `Bearer ${tok}`;

  const controller = new AbortController();
  const timer = window.setTimeout(() => controller.abort(), 120_000);
  try {
    const res = await fetch(url.toString(), { headers, signal: controller.signal });
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try {
        const errBody = (await res.json()) as { error?: string };
        if (errBody.error) msg = errBody.error;
      } catch {
        /* ignore */
      }
      throw new ApiError(msg, { status: res.status });
    }
    const dangerous = res.headers.get('X-Mgl-Attachment-Dangerous') === 'true';
    const blob = await res.blob();
    return { blob, dangerous };
  } finally {
    window.clearTimeout(timer);
  }
}

export function formatAddress(a?: AddressInfo): string {
  if (!a) return '';
  return a.name ? `${a.name} <${a.address}>` : a.address;
}

export function formatAddressDisplay(list?: AddressInfo[]): string {
  if (!list?.length) return '';
  return list.map((a) => a.name || a.address).join(', ');
}
