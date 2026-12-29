<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue';
import type { EditorBlockNode } from 'mongolian-editor';
import MailComposerEditor from '@/components/MailComposerEditor.vue';
import { t } from '@/i18n';
import { attachFieldIme, dismissOwnedIme, isImeComposing } from '@/ime';
import { useAccountsStore } from '@/stores/accounts';
import { useComposeStore } from '@/stores/compose';

const compose = useComposeStore();
const accountsStore = useAccountsStore();

const toInput = ref('');
const ccInput = ref('');
const bccInput = ref('');
const showCcBcc = ref(false);
const showDraftsPanel = ref(false);

const subjectInputRef = ref<HTMLInputElement | null>(null);
const attachInputRef = ref<HTMLInputElement | null>(null);
let subjectIme: { destroy: () => void } | null = null;

function commitRecipient(target: 'to' | 'cc' | 'bcc'): void {
  const src = target === 'to' ? toInput : target === 'cc' ? ccInput : bccInput;
  const list = target === 'to' ? compose.to : target === 'cc' ? compose.cc : compose.bcc;
  const parts = src.value
    .split(/[,;\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  for (const addr of parts) {
    if (!addr.includes('@')) continue;
    if (!list.includes(addr)) list.push(addr);
  }
  src.value = '';
  compose.scheduleDraftSave();
}

function onRecipientKeydown(e: KeyboardEvent, target: 'to' | 'cc' | 'bcc'): void {
  const src = target === 'to' ? toInput : target === 'cc' ? ccInput : bccInput;
  const list = target === 'to' ? compose.to : target === 'cc' ? compose.cc : compose.bcc;
  if (e.key === 'Enter' || e.key === ',' || e.key === ';') {
    e.preventDefault();
    commitRecipient(target);
  } else if (e.key === 'Backspace' && !src.value && list.length) {
    list.pop();
    compose.scheduleDraftSave();
  }
}

function removeRecipient(target: 'to' | 'cc' | 'bcc', idx: number): void {
  const list = target === 'to' ? compose.to : target === 'cc' ? compose.cc : compose.bcc;
  list.splice(idx, 1);
  compose.scheduleDraftSave();
}

function handleBlocksUpdate(next: EditorBlockNode[]): void {
  compose.blocks = next;
  compose.scheduleDraftSave();
}

function handleAttachPick(e: Event): void {
  const input = e.target as HTMLInputElement;
  if (input.files?.length) {
    compose.addAttachments(input.files);
  }
  input.value = '';
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

async function handleSendClick(forceResend = false): Promise<void> {
  commitRecipient('to');
  commitRecipient('cc');
  commitRecipient('bcc');
  await compose.send(forceResend);
}

function detachSubjectIme(): void {
  subjectIme?.destroy();
  subjectIme = null;
}

function onComposeKeyDown(e: KeyboardEvent): void {
  if (!compose.open || compose.sending) return;
  if (e.key === 'Escape' && !isImeComposing()) {
    e.preventDefault();
    void compose.closeModal();
  } else if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && compose.sendStatus !== 'unknown') {
    e.preventDefault();
    void handleSendClick(false);
  }
}

watch(
  () => compose.open,
  async (isOpen) => {
    detachSubjectIme();
    if (!isOpen) {
      window.removeEventListener('keydown', onComposeKeyDown);
      dismissOwnedIme();
      showDraftsPanel.value = false;
      return;
    }
    window.addEventListener('keydown', onComposeKeyDown);
    showCcBcc.value = compose.cc.length > 0 || compose.bcc.length > 0;
    await compose.refreshDrafts();
    await nextTick();
    if (subjectInputRef.value) {
      subjectIme = attachFieldIme(subjectInputRef.value);
    }
  },
);

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onComposeKeyDown);
  detachSubjectIme();
});
</script>

<template>
  <Teleport to="body">
    <div v-if="compose.open" class="compose-backdrop" @click.self="!compose.sending && compose.closeModal()">
      <section class="compose-modal" role="dialog" aria-modal="true" :aria-label="t('compose')">
        <!-- Column 1: Vertical Action Rail -->
        <header class="compose-modal__bar">
          <button
            type="button"
            class="btn btn--primary"
            :disabled="compose.sending || compose.sendStatus === 'unknown'"
            @click="handleSendClick(false)"
          >
            <span class="compose-glyph" aria-hidden="true">➤</span>
            <span>{{ compose.sending ? t('sending') : t('send') }}</span>
          </button>

          <button
            type="button"
            class="btn"
            @click="compose.verticalMail = !compose.verticalMail; compose.scheduleDraftSave()"
          >
            {{ compose.verticalMail ? t('sendVertical') : t('sendHorizontal') }}
          </button>

          <button type="button" class="btn" @click="attachInputRef?.click()">
            <span class="compose-glyph" aria-hidden="true">📎</span>
            <span>{{ t('addAttachment') }}</span>
          </button>
          <input ref="attachInputRef" type="file" multiple hidden @change="handleAttachPick" />

          <button
            type="button"
            class="btn"
            :class="{ 'is-active': showDraftsPanel }"
            @click="showDraftsPanel = !showDraftsPanel"
          >
            <span>{{ t('drafts') }}</span>
            <span class="compose-count">{{ compose.drafts.length }}</span>
          </button>

          <span v-if="compose.lastSavedAt" class="compose-saved-hint">{{ t('draftSaved') }}</span>

          <div class="compose-bar-spacer" />

          <button
            v-if="compose.draftId"
            type="button"
            class="btn btn--danger"
            :disabled="compose.sending"
            @click="compose.deleteDraft(compose.draftId)"
          >
            {{ t('discardDraft') }}
          </button>

          <button
            type="button"
            class="btn compose-close-btn"
            :disabled="compose.sending"
            :title="t('cancel')"
            @click="compose.closeModal()"
          >
            ✕
          </button>
        </header>

        <!-- Optional Column: Unknown delivery warning -->
        <div v-if="compose.sendStatus === 'unknown'" class="compose-unknown-banner" role="alert">
          <div class="compose-unknown-banner__text">
            <strong>{{ t('sendUnknownTitle') }}</strong>
            <span>{{ t('sendUnknownBody') }}</span>
          </div>
          <button
            type="button"
            class="btn btn--danger"
            :disabled="compose.sending"
            @click="handleSendClick(true)"
          >
            {{ t('confirmResend') }}
          </button>
        </div>

        <!-- Optional Column: Local drafts list -->
        <div v-if="showDraftsPanel" class="compose-drafts-bar">
          <span v-if="!compose.drafts.length" class="compose-saved-hint">{{ t('noDrafts') }}</span>
          <button
            v-for="d in compose.drafts"
            :key="d.id"
            type="button"
            class="draft-chip"
            :class="{ 'is-active': d.id === compose.draftId }"
            @click="compose.loadDraft(d); showDraftsPanel = false"
          >
            <span>{{ d.subject || t('noSubject') }}</span>
            <span v-if="d.to[0]" class="draft-chip__to">{{ d.to[0] }}</span>
          </button>
        </div>

        <!-- Column 2: Vertical Header Rail (From / To / CC / BCC / Attachments) -->
        <div class="compose-headers">
          <div v-if="accountsStore.accounts.length > 1" class="compose-col">
            <span class="compose-col__lbl">{{ t('fromLabel') }}</span>
            <select v-model="compose.accountId" class="compose-select" @change="compose.scheduleDraftSave()">
              <option v-for="acc in accountsStore.accounts" :key="acc.id" :value="acc.id">
                {{ acc.account_name }} ({{ acc.email_address }})
              </option>
            </select>
          </div>

          <!-- To -->
          <div class="compose-col">
            <span class="compose-col__lbl">{{ t('toLabel') }}</span>
            <div class="recipient-chips">
              <span v-for="(addr, idx) in compose.to" :key="addr" class="rcpt-chip">
                <span class="rcpt-chip__txt">{{ addr }}</span>
                <button type="button" class="rcpt-chip__x" @click="removeRecipient('to', idx)">×</button>
              </span>
              <input
                v-model="toInput"
                type="email"
                class="mn-input mn-input-latin rcpt-input"
                :placeholder="t('recipientPlaceholder')"
                @keydown="onRecipientKeydown($event, 'to')"
                @blur="commitRecipient('to')"
              />
            </div>
            <button
              type="button"
              class="chip compose-cc-toggle"
              :class="{ 'is-active': showCcBcc }"
              @click="showCcBcc = !showCcBcc"
            >
              CC/BCC
            </button>
          </div>

          <!-- CC & BCC -->
          <template v-if="showCcBcc">
            <div class="compose-col">
              <span class="compose-col__lbl">{{ t('ccLabel') }}</span>
              <div class="recipient-chips">
                <span v-for="(addr, idx) in compose.cc" :key="addr" class="rcpt-chip">
                  <span class="rcpt-chip__txt">{{ addr }}</span>
                  <button type="button" class="rcpt-chip__x" @click="removeRecipient('cc', idx)">×</button>
                </span>
                <input
                  v-model="ccInput"
                  type="email"
                  class="mn-input mn-input-latin rcpt-input"
                  :placeholder="t('recipientPlaceholder')"
                  @keydown="onRecipientKeydown($event, 'cc')"
                  @blur="commitRecipient('cc')"
                />
              </div>
            </div>

            <div class="compose-col">
              <span class="compose-col__lbl">{{ t('bccLabel') }}</span>
              <div class="recipient-chips">
                <span v-for="(addr, idx) in compose.bcc" :key="addr" class="rcpt-chip">
                  <span class="rcpt-chip__txt">{{ addr }}</span>
                  <button type="button" class="rcpt-chip__x" @click="removeRecipient('bcc', idx)">×</button>
                </span>
                <input
                  v-model="bccInput"
                  type="email"
                  class="mn-input mn-input-latin rcpt-input"
                  :placeholder="t('recipientPlaceholder')"
                  @keydown="onRecipientKeydown($event, 'bcc')"
                  @blur="commitRecipient('bcc')"
                />
              </div>
            </div>
          </template>

          <!-- Pending attachments -->
          <div v-if="compose.attachments.length" class="compose-col compose-attachments">
            <span class="compose-col__lbl">{{ t('attachments') }}</span>
            <div class="recipient-chips">
              <span v-for="(file, idx) in compose.attachments" :key="`${file.name}-${idx}`" class="rcpt-chip">
                <span class="compose-glyph" aria-hidden="true">📎</span>
                <span class="rcpt-chip__txt">{{ file.name }} ({{ formatBytes(file.size) }})</span>
                <button type="button" class="rcpt-chip__x" @click="compose.removeAttachment(idx)">×</button>
              </span>
            </div>
          </div>
        </div>

        <!-- Column 3: Vertical Subject Rail -->
        <div class="compose-subject-rail">
          <label class="compose-subject-lbl" for="compose-subject-field">{{ t('titleLabel') }}</label>
          <input
            id="compose-subject-field"
            ref="subjectInputRef"
            v-model="compose.subject"
            type="text"
            class="mn-input compose-subject-input"
            :placeholder="t('subjectPlaceholder')"
            lang="mn-Mong"
            spellcheck="false"
            @input="compose.scheduleDraftSave()"
          />
        </div>

        <!-- Column 4: Vertical mongolian-editor Body -->
        <div class="compose-body">
          <MailComposerEditor
            :model-value="compose.blocks"
            :seed-version="compose.editorSeedVersion"
            @update:model-value="handleBlocksUpdate"
          />
        </div>
      </section>
    </div>
  </Teleport>
</template>
