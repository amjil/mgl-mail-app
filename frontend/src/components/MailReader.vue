<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import type { AttachmentMeta } from '@/api/mail';
import ConfirmDialog from '@/components/ConfirmDialog.vue';
import { t } from '@/i18n';
import { isMessageStarred, isMessageUnread, useMailStore } from '@/stores/mail';
import { useUiStore } from '@/stores/ui';
import { buildSandboxSrcDoc, sanitizeMailHtml } from '@/utils/mailHtml';
import { containsMongolian } from '@/utils/search';

const emit = defineEmits<{
  back: [];
  composeAction: [mode: 'reply' | 'replyAll' | 'forward'];
}>();

const mail = useMailStore();
const ui = useUiStore();

const allowRemoteImages = ref(false);
const viewMode = ref<'vertical' | 'horizontal'>('vertical');
const cidUrls = ref<Record<string, string>>({});
const moveMenuOpen = ref(false);
const expungeConfirmOpen = ref(false);
const dangerousDownloadTarget = ref<AttachmentMeta | null>(null);
const downloadingPartId = ref('');

function revokeCidUrls(): void {
  Object.values(cidUrls.value).forEach((u) => URL.revokeObjectURL(u));
  cidUrls.value = {};
}

const msg = computed(() => mail.selectedMessage);
const body = computed(() => mail.activeBody);

const hasHtmlBody = computed(() => Boolean(body.value?.htmlBody?.trim()));

const sanitized = computed(() => {
  if (!hasHtmlBody.value || !body.value?.htmlBody) return null;
  return sanitizeMailHtml(body.value.htmlBody, {
    allowRemoteImages: allowRemoteImages.value,
    cidUrlMap: cidUrls.value,
  });
});

const isDarkTheme = computed(() => document.documentElement.dataset.theme === 'dark');

const iframeSrcDoc = computed(() => {
  if (!sanitized.value) return '';
  return buildSandboxSrcDoc(sanitized.value.html, {
    dark: isDarkTheme.value,
    vertical: viewMode.value === 'vertical',
    fontScale: ui.fontScale,
    origin: location.origin,
  });
});

const isTrashFolder = computed(() => mail.activeFolder?.role === 'trash');

const moveTargets = computed(() =>
  mail.folders.filter((f) => f.selectable && f.raw_name !== mail.activeFolderName),
);

function formatSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function formatDateTime(ms: number): string {
  if (!ms) return '';
  const d = new Date(ms);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleString();
}

async function hydrateInlineCids(): Promise<void> {
  const curMsg = msg.value;
  if (!curMsg || !mail.activeInlineAttachments.length) return;
  const refs = new Set(sanitized.value?.cidRefs || []);
  const targets = mail.activeInlineAttachments.filter(
    (a) => a.content_id && (!refs.size || refs.has(a.content_id)),
  );
  for (const att of targets) {
    if (!att.content_id || cidUrls.value[att.content_id]) continue;
    try {
      const { blob } = await mail.getAttachmentBlob(curMsg, att);
      if (msg.value?.id !== curMsg.id) return;
      const objUrl = URL.createObjectURL(blob);
      cidUrls.value = { ...cidUrls.value, [att.content_id]: objUrl };
    } catch {
      /* Keep the placeholder when offline or a single image fails. */
    }
  }
}

watch(
  () => [msg.value?.id, body.value?.cachedAt] as const,
  () => {
    revokeCidUrls();
    allowRemoteImages.value = false;
    moveMenuOpen.value = false;

    if (hasHtmlBody.value) {
      viewMode.value = sanitized.value?.preferVertical ? 'vertical' : 'horizontal';
      void hydrateInlineCids();
    } else {
      const txt = body.value?.textBody || '';
      viewMode.value = containsMongolian(txt) || ui.locale === 'mn' ? 'vertical' : 'horizontal';
    }
  },
);

onBeforeUnmount(revokeCidUrls);

function triggerBlobDownload(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename || 'attachment';
  a.rel = 'noopener noreferrer';
  document.body.append(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1500);
}

async function performDownload(att: AttachmentMeta): Promise<void> {
  if (!msg.value) return;
  downloadingPartId.value = att.part_id;
  try {
    const { blob } = await mail.getAttachmentBlob(msg.value, att);
    triggerBlobDownload(blob, att.filename);
  } catch (err) {
    ui.pushToast(err instanceof Error ? err.message : 'Download failed', 'error');
  } finally {
    downloadingPartId.value = '';
  }
}

function handleAttachmentClick(att: AttachmentMeta): void {
  if (att.dangerous) {
    dangerousDownloadTarget.value = att;
    return;
  }
  void performDownload(att);
}

async function confirmDangerousDownload(): Promise<void> {
  const target = dangerousDownloadTarget.value;
  dangerousDownloadTarget.value = null;
  if (target) await performDownload(target);
}

async function handleToggleStar(): Promise<void> {
  if (!msg.value) return;
  const starred = isMessageStarred(msg.value.flags);
  await mail.runBatchAction(starred ? 'unstar' : 'star', [msg.value.uid]);
}

async function handleToggleRead(): Promise<void> {
  if (!msg.value) return;
  const unread = isMessageUnread(msg.value.flags);
  await mail.runBatchAction(unread ? 'read' : 'unread', [msg.value.uid]);
}

async function handleMoveTo(folderRaw: string): Promise<void> {
  moveMenuOpen.value = false;
  if (!msg.value) return;
  await mail.runBatchAction('move', [msg.value.uid], folderRaw);
}

async function handleDeleteClick(): Promise<void> {
  if (!msg.value) return;
  if (isTrashFolder.value) {
    expungeConfirmOpen.value = true;
    return;
  }
  await mail.runBatchAction('trash', [msg.value.uid]);
}

async function confirmExpunge(): Promise<void> {
  expungeConfirmOpen.value = false;
  if (!msg.value) return;
  await mail.runBatchAction('expunge', [msg.value.uid]);
}
</script>

<template>
  <section class="mail-reader">
    <div v-if="!msg" class="mail-reader__empty">
      <p>{{ t('selectMessageHint') }}</p>
    </div>

    <template v-else>
      <!-- Top action bar -->
      <header class="mail-reader__bar">
        <button type="button" class="btn reader-back-btn" @click="emit('back')">← {{ t('back') }}</button>

        <button type="button" class="btn" @click="emit('composeAction', 'reply')">
          {{ t('reply') }}
        </button>
        <button type="button" class="btn" @click="emit('composeAction', 'replyAll')">
          {{ t('replyAll') }}
        </button>
        <button type="button" class="btn" @click="emit('composeAction', 'forward')">
          {{ t('forward') }}
        </button>

        <button type="button" class="btn" @click="handleToggleStar">
          {{ isMessageStarred(msg.flags) ? `★ ${t('unstar')}` : `☆ ${t('star')}` }}
        </button>

        <button type="button" class="btn" @click="handleToggleRead">
          {{ isMessageUnread(msg.flags) ? t('markRead') : t('markUnread') }}
        </button>

        <div class="reader-move-wrap">
          <button type="button" class="btn" @click="moveMenuOpen = !moveMenuOpen">
            {{ t('moveTo') }} ▾
          </button>
          <div v-if="moveMenuOpen" class="reader-move-menu">
            <button
              v-for="f in moveTargets"
              :key="f.raw_name"
              type="button"
              class="reader-move-item"
              @click="handleMoveTo(f.raw_name)"
            >
              {{ f.display_name }}
            </button>
          </div>
        </div>

        <button type="button" class="btn btn--danger" @click="handleDeleteClick">
          {{ isTrashFolder ? t('deleteForever') : t('moveToTrash') }}
        </button>

        <button
          type="button"
          class="btn reader-mode-btn"
          @click="viewMode = viewMode === 'vertical' ? 'horizontal' : 'vertical'"
        >
          {{ viewMode === 'vertical' ? t('viewHorizontal') : t('viewVertical') }}
        </button>
      </header>

      <!-- Message header metadata -->
      <div class="mail-reader__meta">
        <h2 class="mail-reader__subject">{{ msg.subject || t('noSubject') }}</h2>
        <div class="mail-reader__meta-row">
          <span class="mail-reader__meta-lbl">{{ t('fromLabel') }}:</span>
          <span>{{ msg.from }}</span>
          <span v-if="msg.fromEmail && !msg.from.includes(msg.fromEmail)" class="mail-reader__meta-dim">
            &lt;{{ msg.fromEmail }}&gt;
          </span>
        </div>
        <div v-if="msg.to.length" class="mail-reader__meta-row">
          <span class="mail-reader__meta-lbl">{{ t('toLabel') }}:</span>
          <span>{{ msg.to.join(', ') }}</span>
        </div>
        <div v-if="msg.cc?.length" class="mail-reader__meta-row">
          <span class="mail-reader__meta-lbl">{{ t('ccLabel') }}:</span>
          <span>{{ msg.cc.join(', ') }}</span>
        </div>
        <div class="mail-reader__meta-dim">{{ formatDateTime(msg.date) }}</div>
      </div>

      <!-- Remote image block banner -->
      <div
        v-if="sanitized && sanitized.blockedRemoteImages > 0 && !allowRemoteImages"
        class="reader-remote-banner"
      >
        <span>{{ t('remoteImagesBlocked') }} ({{ sanitized.blockedRemoteImages }})</span>
        <button type="button" class="btn btn--primary reader-remote-btn" @click="allowRemoteImages = true">
          {{ t('loadRemoteImages') }}
        </button>
      </div>

      <!-- Body: loading / sandboxed HTML iframe / native plain text -->
      <div class="mail-reader__content">
        <div v-if="mail.loadingBody && !body" class="mail-reader__empty">
          <p>{{ t('loading') }}</p>
        </div>

        <iframe
          v-else-if="hasHtmlBody"
          class="mail-reader__iframe"
          :srcdoc="iframeSrcDoc"
          sandbox="allow-popups allow-popups-to-escape-sandbox"
          referrerpolicy="no-referrer"
          title="Email content"
        />

        <div
          v-else
          class="mail-reader__plain"
          :class="viewMode === 'vertical' ? 'is-vertical mn-surface' : 'is-horizontal'"
        >
          {{ body?.textBody || t('noMessages') }}
        </div>
      </div>

      <!-- Attachment list (on-demand streamed download) -->
      <div v-if="mail.activeAttachments.length" class="mail-reader__attachments">
        <span class="mail-reader__att-title">{{ t('attachments') }} ({{ mail.activeAttachments.length }})</span>
        <div class="mail-reader__att-list">
          <button
            v-for="att in mail.activeAttachments"
            :key="att.part_id"
            type="button"
            class="att-pill"
            :class="{ 'is-dangerous': att.dangerous }"
            :disabled="downloadingPartId === att.part_id"
            @click="handleAttachmentClick(att)"
          >
            <span v-if="att.dangerous" class="att-pill__warn" aria-hidden="true">⚠</span>
            <span class="att-pill__name">{{ att.filename }}</span>
            <span class="att-pill__size">{{ formatSize(att.size) }}</span>
          </button>
        </div>
      </div>
    </template>

    <ConfirmDialog
      :open="expungeConfirmOpen"
      :title="t('confirmExpungeTitle')"
      :body="t('confirmExpungeBody')"
      :confirm-label="t('deleteForever')"
      :danger="true"
      @cancel="expungeConfirmOpen = false"
      @confirm="confirmExpunge"
    />

    <ConfirmDialog
      :open="Boolean(dangerousDownloadTarget)"
      :title="t('dangerousFileTitle')"
      :body="t('dangerousFileBody')"
      :confirm-label="t('download')"
      :danger="true"
      @cancel="dangerousDownloadTarget = null"
      @confirm="confirmDangerousDownload"
    />
  </section>
</template>
