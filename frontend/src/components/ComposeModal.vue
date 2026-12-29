<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue';
import type { EditorBlockNode } from 'mongolian-editor';
import MailComposerEditor from '@/components/MailComposerEditor.vue';
import { t } from '@/i18n';
import { attachFieldIme, dismissOwnedIme } from '@/ime';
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

watch(
  () => compose.open,
  async (isOpen) => {
    detachSubjectIme();
    if (!isOpen) {
      dismissOwnedIme();
      showDraftsPanel.value = false;
      return;
    }
    showCcBcc.value = compose.cc.length > 0 || compose.bcc.length > 0;
    await compose.refreshDrafts();
    await nextTick();
    if (subjectInputRef.value) {
      subjectIme = attachFieldIme(subjectInputRef.value);
    }
  },
);

onBeforeUnmount(detachSubjectIme);
</script>

<template>
  <Teleport to="body">
    <div v-if="compose.open" class="compose-backdrop" @click.self="!compose.sending && compose.closeModal()">
      <section class="compose-modal" role="dialog" aria-modal="true" :aria-label="t('compose')">
        <!-- Top toolbar -->
        <header class="compose-modal__bar">
          <button
            type="button"
            class="btn btn--primary"
            :disabled="compose.sending || compose.sendStatus === 'unknown'"
            @click="handleSendClick(false)"
          >
            {{ compose.sending ? t('sending') : `➤ ${t('send')}` }}
          </button>

          <button
            type="button"
            class="btn"
            @click="compose.verticalMail = !compose.verticalMail; compose.scheduleDraftSave()"
          >
            {{ compose.verticalMail ? t('sendVertical') : t('sendHorizontal') }}
          </button>

          <button type="button" class="btn" @click="attachInputRef?.click()">
            📎 {{ t('addAttachment') }}
          </button>
          <input ref="attachInputRef" type="file" multiple hidden @change="handleAttachPick" />

          <button
            type="button"
            class="btn"
            :class="{ 'is-active': showDraftsPanel }"
            @click="showDraftsPanel = !showDraftsPanel"
          >
            {{ t('drafts') }} ({{ compose.drafts.length }})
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
            class="btn"
            :disabled="compose.sending"
            @click="compose.closeModal()"
          >
            ✕
          </button>
        </header>

        <!-- Unknown delivery: block automatic resend -->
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

        <!-- Local drafts drawer -->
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
            <span class="draft-chip__to">{{ d.to[0] || '' }}</span>
          </button>
        </div>

        <!-- Header fields -->
        <div class="compose-headers">
          <div v-if="accountsStore.accounts.length > 1" class="compose-row">
            <span class="compose-row__lbl">{{ t('fromLabel') }}</span>
            <select v-model="compose.accountId" class="compose-select" @change="compose.scheduleDraftSave()">
              <option v-for="acc in accountsStore.accounts" :key="acc.id" :value="acc.id">
                {{ acc.account_name }} ({{ acc.email_address }})
              </option>
            </select>
          </div>

          <!-- To -->
          <div class="compose-row">
            <span class="compose-row__lbl">{{ t('toLabel') }}</span>
            <div class="recipient-chips">
              <span v-for="(addr, idx) in compose.to" :key="addr" class="rcpt-chip">
                {{ addr }}
                <button type="button" class="rcpt-chip__x" @click="removeRecipient('to', idx)">×</button>
              </span>
              <input
                v-model="toInput"
                type="email"
                class="rcpt-input"
                :placeholder="t('recipientPlaceholder')"
                @keydown="onRecipientKeydown($event, 'to')"
                @blur="commitRecipient('to')"
              />
            </div>
            <button type="button" class="btn compose-cc-toggle" @click="showCcBcc = !showCcBcc">
              CC/BCC
            </button>
          </div>

          <!-- CC & BCC -->
          <template v-if="showCcBcc">
            <div class="compose-row">
              <span class="compose-row__lbl">{{ t('ccLabel') }}</span>
              <div class="recipient-chips">
                <span v-for="(addr, idx) in compose.cc" :key="addr" class="rcpt-chip">
                  {{ addr }}
                  <button type="button" class="rcpt-chip__x" @click="removeRecipient('cc', idx)">×</button>
                </span>
                <input
                  v-model="ccInput"
                  type="email"
                  class="rcpt-input"
                  :placeholder="t('recipientPlaceholder')"
                  @keydown="onRecipientKeydown($event, 'cc')"
                  @blur="commitRecipient('cc')"
                />
              </div>
            </div>

            <div class="compose-row">
              <span class="compose-row__lbl">{{ t('bccLabel') }}</span>
              <div class="recipient-chips">
                <span v-for="(addr, idx) in compose.bcc" :key="addr" class="rcpt-chip">
                  {{ addr }}
                  <button type="button" class="rcpt-chip__x" @click="removeRecipient('bcc', idx)">×</button>
                </span>
                <input
                  v-model="bccInput"
                  type="email"
                  class="rcpt-input"
                  :placeholder="t('recipientPlaceholder')"
                  @keydown="onRecipientKeydown($event, 'bcc')"
                  @blur="commitRecipient('bcc')"
                />
              </div>
            </div>
          </template>

          <!-- Subject (Mongolian IME) -->
          <div class="compose-row">
            <span class="compose-row__lbl">{{ t('titleLabel') }}</span>
            <input
              ref="subjectInputRef"
              v-model="compose.subject"
              type="text"
              class="compose-subject-input"
              :placeholder="t('subjectPlaceholder')"
              lang="mn-Mong"
              spellcheck="false"
              @input="compose.scheduleDraftSave()"
            />
          </div>
        </div>

        <!-- Vertical mongolian-editor body -->
        <div class="compose-body">
          <MailComposerEditor
            :model-value="compose.blocks"
            :seed-version="compose.editorSeedVersion"
            @update:model-value="handleBlocksUpdate"
          />
        </div>

        <!-- Pending attachments -->
        <div v-if="compose.attachments.length" class="compose-attachments">
          <span v-for="(file, idx) in compose.attachments" :key="`${file.name}-${idx}`" class="rcpt-chip">
            📎 {{ file.name }} ({{ formatBytes(file.size) }})
            <button type="button" class="rcpt-chip__x" @click="compose.removeAttachment(idx)">×</button>
          </span>
        </div>
      </section>
    </div>
  </Teleport>
</template>
