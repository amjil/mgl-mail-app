<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { createEditorCore, type EditorBlockNode, type EditorCoreInstance } from 'mongolian-editor';
import { t } from '@/i18n';
import { attachEditorIme, isImeComposing } from '@/ime';

const props = defineProps<{
  modelValue: EditorBlockNode[];
  seedVersion: number;
}>();

const emit = defineEmits<{
  'update:modelValue': [blocks: EditorBlockNode[]];
}>();

const hostRef = ref<HTMLElement | null>(null);
const fileInputRef = ref<HTMLInputElement | null>(null);

let editor: EditorCoreInstance | null = null;
let imeHandle: { destroy: () => void } | null = null;
let pendingImageUrl: string | null = null;
let pendingBookmark: { url: string; title: string; desc: string } | null = null;
let savedSelectionRange: Range | null = null;

// Built-in vertical mini dialog (replaces window.prompt).
const dialogKind = ref<'link' | 'bookmark' | null>(null);
const dialogUrl = ref('https://');
const dialogTitle = ref('');
const dialogDesc = ref('');

function readFileAsDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ''));
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}

async function insertImageFile(file: File): Promise<void> {
  if (!editor || !file.type.startsWith('image/')) return;
  if (file.type === 'image/svg+xml') return;
  const dataUrl = await readFileAsDataUrl(file);
  pendingImageUrl = dataUrl;
  editor.insertBlock('image');
  emit('update:modelValue', editor.getJson());
}

function handleFileInputChange(e: Event): void {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (file) void insertImageFile(file);
}

function openInlineDialog(kind: 'link' | 'bookmark'): void {
  const sel = window.getSelection();
  savedSelectionRange = sel && sel.rangeCount > 0 ? sel.getRangeAt(0).cloneRange() : null;
  dialogKind.value = kind;
  dialogUrl.value = 'https://';
  dialogTitle.value = '';
  dialogDesc.value = '';
}

function closeInlineDialog(): void {
  dialogKind.value = null;
  savedSelectionRange = null;
}

function confirmInlineDialog(): void {
  const rawUrl = dialogUrl.value.trim();
  if (!rawUrl || !/^(?:https?:|mailto:|tel:)/i.test(rawUrl)) {
    closeInlineDialog();
    return;
  }
  const kind = dialogKind.value;
  const title = dialogTitle.value.trim() || rawUrl;
  const desc = dialogDesc.value.trim();
  const range = savedSelectionRange;
  closeInlineDialog();

  if (!editor) return;
  if (kind === 'link') {
    if (range) {
      const sel = window.getSelection();
      sel?.removeAllRanges();
      sel?.addRange(range);
    }
    document.execCommand('createLink', false, rawUrl);
    emit('update:modelValue', editor.getJson());
  } else if (kind === 'bookmark') {
    pendingBookmark = { url: rawUrl, title, desc };
    editor.insertBlock('bookmark');
    emit('update:modelValue', editor.getJson());
  }
}

function onToolbarCaptureClick(e: Event): void {
  const btn = (e.target as HTMLElement | null)?.closest?.('button');
  if (!btn) return;
  if (btn.dataset.block === 'image') {
    e.preventDefault();
    e.stopImmediatePropagation();
    fileInputRef.value?.click();
  } else if (btn.dataset.action === 'link') {
    e.preventDefault();
    e.stopImmediatePropagation();
    openInlineDialog('link');
  } else if (btn.dataset.block === 'bookmark') {
    e.preventDefault();
    e.stopImmediatePropagation();
    openInlineDialog('bookmark');
  }
}

function onPasteCapture(e: ClipboardEvent): void {
  const files = Array.from(e.clipboardData?.files || []);
  let img = files.find((f) => f.type.startsWith('image/'));
  if (!img && e.clipboardData?.items) {
    const item = Array.from(e.clipboardData.items).find((i) => i.type.startsWith('image/'));
    if (item) img = item.getAsFile() || undefined;
  }
  if (!img) return;
  e.preventDefault();
  e.stopImmediatePropagation();
  void insertImageFile(img);
}

function onDrop(e: DragEvent): void {
  const img = Array.from(e.dataTransfer?.files || []).find((f) => f.type.startsWith('image/'));
  if (!img) return;
  e.preventDefault();
  void insertImageFile(img);
}

function onWheelHorizontal(e: WheelEvent): void {
  const scroller = hostRef.value?.querySelector<HTMLElement>('.editor-content');
  if (!scroller || e.ctrlKey || e.shiftKey) return;
  if (Math.abs(e.deltaX) >= Math.abs(e.deltaY) || !e.deltaY) return;
  const delta = e.deltaMode === 1 ? e.deltaY * 24 : e.deltaY;
  scroller.scrollLeft += delta;
  e.preventDefault();
}

onMounted(() => {
  const host = hostRef.value;
  if (!host) return;

  editor = createEditorCore(host, {
    mode: 'richtext',
    history: true,
    trackBlockIds: true,
    showPrintButton: false,
    initialHtml: '<br>',
    isComposing: () => isImeComposing(),
    onRequestImage: () => {
      const next = pendingImageUrl;
      pendingImageUrl = null;
      return next;
    },
    onRequestBookmark: () => {
      const next = pendingBookmark;
      pendingBookmark = null;
      return next;
    },
    onChange: (nextBlocks: EditorBlockNode[]) => {
      emit('update:modelValue', nextBlocks);
    },
  });

  if (!editor) return;

  if (props.modelValue?.length) {
    editor.setBlocks(props.modelValue, { resetHistory: true });
  }

  imeHandle = attachEditorIme(host, editor);

  const toolbar = host.querySelector('.toolbar');
  toolbar?.addEventListener('click', onToolbarCaptureClick, true);
  host.addEventListener('paste', onPasteCapture, true);
  host.addEventListener('drop', onDrop);
  host.addEventListener('dragover', (e) => {
    if (e.dataTransfer?.types?.includes('Files')) e.preventDefault();
  });
  host.querySelector('.editor-content')?.addEventListener('wheel', onWheelHorizontal as EventListener, {
    passive: false,
  });
});

watch(
  () => props.seedVersion,
  () => {
    if (!editor) return;
    editor.setBlocks(
      props.modelValue?.length ? props.modelValue : [{ type: 'paragraph', html: '<br>', text: '', children: [] }],
      { resetHistory: true },
    );
  },
);

onBeforeUnmount(() => {
  const host = hostRef.value;
  host?.querySelector('.toolbar')?.removeEventListener('click', onToolbarCaptureClick, true);
  host?.removeEventListener('paste', onPasteCapture, true);
  host?.removeEventListener('drop', onDrop);
  host?.querySelector('.editor-content')?.removeEventListener('wheel', onWheelHorizontal as EventListener);
  imeHandle?.destroy();
  imeHandle = null;
  editor?.destroy();
  editor = null;
});
</script>

<template>
  <div class="composer-editor-wrap">
    <div ref="hostRef" class="composer-editor-host" />
    <input
      ref="fileInputRef"
      type="file"
      accept="image/png,image/jpeg,image/gif,image/webp,image/avif"
      hidden
      @change="handleFileInputChange"
    />

    <div v-if="dialogKind" class="composer-subdialog-backdrop" @click.self="closeInlineDialog">
      <form class="mail-confirm-card" @submit.prevent="confirmInlineDialog">
        <h3 class="mail-confirm-card__title">
          {{ dialogKind === 'link' ? t('insertLink') : t('insertBookmark') }}
        </h3>
        <label class="account-field">
          <span class="settings-label">{{ t('urlLabel') }}</span>
          <input v-model="dialogUrl" type="url" class="mn-input mn-input-latin account-input" required />
        </label>
        <template v-if="dialogKind === 'bookmark'">
          <label class="account-field">
            <span class="settings-label">{{ t('titleLabel') }}</span>
            <input v-model="dialogTitle" type="text" class="mn-input account-input" />
          </label>
          <label class="account-field">
            <span class="settings-label">{{ t('descLabel') }}</span>
            <input v-model="dialogDesc" type="text" class="mn-input account-input" />
          </label>
        </template>
        <div class="mail-confirm-card__actions">
          <button type="button" class="btn" @click="closeInlineDialog">{{ t('cancel') }}</button>
          <button type="submit" class="btn btn--primary">{{ t('confirm') }}</button>
        </div>
      </form>
    </div>
  </div>
</template>
