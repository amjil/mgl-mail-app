import { defineStore } from 'pinia';
import { ref } from 'vue';
import type { EditorBlockNode } from 'mongolian-editor';
import { sendMailApi, type SendStatus } from '@/api/send';
import { getMailDB, type CachedMessage, type CachedMessageBody, type LocalDraft } from '@/db';
import { buildQuoteBlocks, compileBlocksToMail } from '@/editor/compileMail';
import { t } from '@/i18n';
import { commitPendingIme } from '@/ime';
import { useAccountsStore } from './accounts';
import { useUiStore } from './ui';

const MAX_SINGLE_FILE = 25 * 1024 * 1024;
const MAX_TOTAL_FILES = 30 * 1024 * 1024;

function newDraftId(): string {
  return typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `draft-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

function emptyParagraph(): EditorBlockNode[] {
  return [{ type: 'paragraph', html: '<br>', text: '', children: [] }];
}

function extractBareEmail(raw: string): string {
  const m = raw.match(/<([^>]+)>/);
  return (m ? m[1] : raw).trim().toLowerCase();
}

export const useComposeStore = defineStore('compose', () => {
  const open = ref(false);
  const draftId = ref('');
  const accountId = ref('');
  const to = ref<string[]>([]);
  const cc = ref<string[]>([]);
  const bcc = ref<string[]>([]);
  const subject = ref('');
  const blocks = ref<EditorBlockNode[]>(emptyParagraph());
  const inReplyTo = ref('');
  const references = ref<string[]>([]);
  const verticalMail = ref(true);
  const attachments = ref<File[]>([]);

  const sending = ref(false);
  const sendStatus = ref<'draft' | SendStatus>('draft');
  const lastError = ref('');
  const lastSavedAt = ref(0);
  const drafts = ref<LocalDraft[]>([]);
  const editorSeedVersion = ref(0);

  let saveTimer = 0;

  async function refreshDrafts(): Promise<void> {
    try {
      const rows = await getMailDB().drafts.orderBy('updatedAt').reverse().toArray();
      drafts.value = rows;
    } catch {
      drafts.value = [];
    }
  }

  function clearSaveTimer(): void {
    if (saveTimer) {
      window.clearTimeout(saveTimer);
      saveTimer = 0;
    }
  }

  function scheduleDraftSave(): void {
    clearSaveTimer();
    saveTimer = window.setTimeout(() => {
      void saveCurrentDraft();
    }, 900);
  }

  async function saveCurrentDraft(): Promise<void> {
    clearSaveTimer();
    if (!draftId.value || !open.value) return;
    const now = Date.now();
    const row: LocalDraft = {
      id: draftId.value,
      accountId: accountId.value,
      to: [...to.value],
      cc: [...cc.value],
      bcc: [...bcc.value],
      subject: subject.value,
      blocksJson: JSON.stringify(blocks.value),
      inReplyTo: inReplyTo.value || undefined,
      references: references.value.length ? [...references.value] : undefined,
      verticalMail: verticalMail.value,
      sendStatus: sendStatus.value === 'submitted' ? 'draft' : sendStatus.value,
      lastError: lastError.value || undefined,
      updatedAt: now,
    };
    try {
      await getMailDB().drafts.put(row);
      lastSavedAt.value = now;
      await refreshDrafts();
    } catch {
      /* ignore */
    }
  }

  function openNew(preferredAccountId?: string): void {
    const accountsStore = useAccountsStore();
    draftId.value = newDraftId();
    accountId.value = preferredAccountId || accountsStore.activeAccount?.id || '';
    to.value = [];
    cc.value = [];
    bcc.value = [];
    subject.value = '';
    blocks.value = emptyParagraph();
    inReplyTo.value = '';
    references.value = [];
    verticalMail.value = true;
    attachments.value = [];
    sendStatus.value = 'draft';
    lastError.value = '';
    lastSavedAt.value = 0;
    editorSeedVersion.value += 1;
    open.value = true;
  }

  function openFromMessage(
    mode: 'reply' | 'replyAll' | 'forward',
    msg: CachedMessage,
    body: CachedMessageBody | null,
  ): void {
    const accountsStore = useAccountsStore();
    const selfAcc = accountsStore.accounts.find((a) => a.id === msg.accountId) ?? accountsStore.activeAccount;
    const selfEmail = (selfAcc?.email_address || '').toLowerCase();

    draftId.value = newDraftId();
    accountId.value = msg.accountId || selfAcc?.id || '';
    bcc.value = [];
    attachments.value = [];
    sendStatus.value = 'draft';
    lastError.value = '';
    lastSavedAt.value = 0;

    const origSubject = (msg.subject || '').trim();
    if (mode === 'forward') {
      subject.value = /^fwd?:/i.test(origSubject) ? origSubject : `Fwd: ${origSubject}`;
      to.value = [];
      cc.value = [];
      inReplyTo.value = '';
      references.value = [];
    } else {
      subject.value = /^re:/i.test(origSubject) ? origSubject : `Re: ${origSubject}`;
      const replyTarget = body?.replyTo?.[0] || msg.fromEmail || msg.from || '';
      to.value = replyTarget ? [replyTarget] : [];

      if (mode === 'replyAll') {
        const seen = new Set<string>([selfEmail, extractBareEmail(replyTarget)]);
        const extras = [...(msg.to || []), ...(msg.cc || [])].filter((addr) => {
          const bare = extractBareEmail(addr);
          if (!bare || seen.has(bare)) return false;
          seen.add(bare);
          return true;
        });
        cc.value = extras;
      } else {
        cc.value = [];
      }

      inReplyTo.value = msg.messageId || '';
      const refs = [...(body?.inReplyTo || [])];
      if (msg.messageId && !refs.includes(msg.messageId)) refs.push(msg.messageId);
      references.value = refs;
    }

    blocks.value = buildQuoteBlocks(mode, msg, body);
    verticalMail.value = true;
    editorSeedVersion.value += 1;
    open.value = true;
    scheduleDraftSave();
  }

  function loadDraft(draft: LocalDraft): void {
    draftId.value = draft.id;
    accountId.value = draft.accountId || useAccountsStore().activeAccount?.id || '';
    to.value = [...(draft.to || [])];
    cc.value = [...(draft.cc || [])];
    bcc.value = [...(draft.bcc || [])];
    subject.value = draft.subject || '';
    try {
      const parsed = JSON.parse(draft.blocksJson) as EditorBlockNode[];
      blocks.value = Array.isArray(parsed) && parsed.length ? parsed : emptyParagraph();
    } catch {
      blocks.value = emptyParagraph();
    }
    inReplyTo.value = draft.inReplyTo || '';
    references.value = [...(draft.references || [])];
    verticalMail.value = draft.verticalMail ?? true;
    attachments.value = [];
    sendStatus.value = draft.sendStatus || 'draft';
    lastError.value = draft.lastError || '';
    lastSavedAt.value = draft.updatedAt;
    editorSeedVersion.value += 1;
    open.value = true;
  }

  async function deleteDraft(id: string): Promise<void> {
    try {
      await getMailDB().drafts.delete(id);
      await refreshDrafts();
    } catch {
      /* ignore */
    }
    if (draftId.value === id) {
      open.value = false;
      draftId.value = '';
    }
  }

  function addAttachments(files: FileList | File[]): void {
    const ui = useUiStore();
    let total = attachments.value.reduce((s, f) => s + f.size, 0);
    const next = [...attachments.value];

    for (const file of Array.from(files)) {
      if (file.size > MAX_SINGLE_FILE || total + file.size > MAX_TOTAL_FILES) {
        ui.pushToast(t('attachmentLimitErr'), 'error');
        continue;
      }
      next.push(file);
      total += file.size;
    }
    attachments.value = next;
  }

  function removeAttachment(idx: number): void {
    attachments.value = attachments.value.filter((_, i) => i !== idx);
  }

  async function closeModal(): Promise<void> {
    const hasContent =
      to.value.length > 0 ||
      cc.value.length > 0 ||
      bcc.value.length > 0 ||
      subject.value.trim().length > 0 ||
      blocks.value.some((b) => Boolean(b.text?.trim() || (b.html && b.html !== '<br>')));
    if (hasContent && sendStatus.value !== 'submitted') {
      await saveCurrentDraft();
    }
    open.value = false;
  }

  async function send(forceAfterUnknown = false): Promise<boolean> {
    const ui = useUiStore();
    if (sending.value) return false;
    if (sendStatus.value === 'unknown' && !forceAfterUnknown) {
      ui.pushToast(t('sendUnknownTitle'), 'error');
      return false;
    }

    await commitPendingIme();

    if (!accountId.value) {
      ui.pushToast(t('noAccountsYet'), 'error');
      return false;
    }
    if (!to.value.length && !cc.value.length && !bcc.value.length) {
      ui.pushToast(t('recipientRequired'), 'error');
      return false;
    }

    const compiled = compileBlocksToMail(blocks.value, { vertical: verticalMail.value });
    if (!compiled.textBody && !compiled.inlineFiles.length && !attachments.value.length) {
      ui.pushToast(t('sendFailed'), 'error');
      return false;
    }

    sending.value = true;
    lastError.value = '';
    try {
      const res = await sendMailApi(accountId.value, {
        to: to.value,
        cc: cc.value,
        bcc: bcc.value,
        in_reply_to: inReplyTo.value || undefined,
        references: references.value.length ? references.value : undefined,
        subject: subject.value.trim(),
        text_body: compiled.textBody,
        html_body: compiled.htmlBody,
        inline_files: compiled.inlineFiles,
        attachments: attachments.value,
      });

      sendStatus.value = res.status;
      if (res.status === 'submitted') {
        if (draftId.value) {
          await getMailDB().drafts.delete(draftId.value).catch(() => {});
          await refreshDrafts();
        }
        if (res.append_error) {
          ui.pushToast(t('sentAppendWarn'));
        } else {
          ui.pushToast(t('sendSubmitted'));
        }
        open.value = false;
        return true;
      }

      lastError.value = res.error || '';
      await saveCurrentDraft();
      if (res.status === 'unknown') {
        ui.pushToast(t('sendUnknownTitle'), 'error', 5500);
      } else {
        ui.pushToast(lastError.value || t('sendFailed'), 'error');
      }
      return false;
    } finally {
      sending.value = false;
    }
  }

  function reset(): void {
    clearSaveTimer();
    open.value = false;
    draftId.value = '';
    drafts.value = [];
    attachments.value = [];
    sendStatus.value = 'draft';
    lastError.value = '';
  }

  return {
    open,
    draftId,
    accountId,
    to,
    cc,
    bcc,
    subject,
    blocks,
    verticalMail,
    attachments,
    sending,
    sendStatus,
    lastError,
    lastSavedAt,
    drafts,
    editorSeedVersion,
    refreshDrafts,
    scheduleDraftSave,
    saveCurrentDraft,
    openNew,
    openFromMessage,
    loadDraft,
    deleteDraft,
    addAttachments,
    removeAttachment,
    closeModal,
    send,
    reset,
  };
});
