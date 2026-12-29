import {
  CandidateProvider,
  LocalCandidateProvider,
  MglIME,
  RemoteCandidateProvider,
  createCustomAdapter,
  measureCaretRect,
} from 'mgl-web-ime';
import type { EditorCoreInstance } from 'mongolian-editor';
import 'mgl-web-ime/styles/ime.css';

export type ImeMode = 'mongol' | 'latin' | 'system';

const IME_MODE_KEY = 'mgl.mail.imeMode';
const DEFAULT_IME_BASE_URL = 'https://ime.amjil.net';
const IME_TIMEOUT_MS = 2000;
const IME_FAILURE_LIMIT = 3;
const IME_RETRY_AFTER_MS = 30_000;
const NATIVE_INPUT_SEL = 'input, textarea, select, [contenteditable="true"]';
const MODAL_INTERACTIVE_SEL = 'button, a, label';
const MODAL_BACKDROP_SEL = '.mail-modal-backdrop, .compose-backdrop, .confirm-dialog-backdrop';
const IME_CHROME_SEL = 'mgl-keyboard, mgl-candidates, mgl-emoji-picker';
const PREV_INPUTMODE_ATTR = 'data-mgl-prev-inputmode';

function resolveImeBaseUrl(): string | null {
  const raw = String(import.meta.env.VITE_IME_BASE_URL ?? '').trim().replace(/\/+$/, '');
  if (raw === 'off') return null;
  if (!raw) return DEFAULT_IME_BASE_URL;
  // HTTPS pages cannot call a plain-HTTP IME endpoint.
  if (location.protocol === 'https:' && raw.startsWith('http://')) return DEFAULT_IME_BASE_URL;
  return raw;
}

class FallbackProvider extends CandidateProvider {
  private local = new LocalCandidateProvider();
  private remote: RemoteCandidateProvider;
  private failures = 0;
  private retryAt = 0;
  skipNextWords = false;

  constructor(baseUrl: string) {
    super();
    this.remote = new RemoteCandidateProvider({ baseUrl, timeoutMs: IME_TIMEOUT_MS });
    window.addEventListener('online', () => this.reset());
  }

  private reset(): void {
    this.failures = 0;
    this.retryAt = 0;
  }

  private remoteAvailable(): boolean {
    if (navigator.onLine === false) return false;
    if (this.failures < IME_FAILURE_LIMIT) return true;
    if (Date.now() < this.retryAt) return false;
    this.reset();
    return true;
  }

  async getCandidates(input: string, ctx?: Record<string, unknown>): Promise<string[]> {
    if (!this.remoteAvailable()) return this.local.getCandidates(input, ctx);
    const started = performance.now();
    const words = await this.remote.getCandidates(input, ctx);
    if (words.length) {
      this.reset();
      return words;
    }
    // Empty results also come from unknown words and requests superseded by the
    // next keystroke, so only a full timeout counts against the remote service.
    if (performance.now() - started >= IME_TIMEOUT_MS - 50) {
      this.failures += 1;
      if (this.failures >= IME_FAILURE_LIMIT) this.retryAt = Date.now() + IME_RETRY_AFTER_MS;
    }
    return this.local.getCandidates(input, ctx);
  }

  async getNextWords(word: string): Promise<string[]> {
    if (this.skipNextWords || !this.remoteAvailable()) return [];
    return (await this.remote.getNextWords?.(word)) ?? [];
  }
}

let sharedProvider: CandidateProvider | null = null;
const instances = new Map<MglIME, HTMLElement>();
let currentMode: ImeMode = readStoredImeMode();
const modeListeners = new Set<(m: ImeMode) => void>();
let lastImeUiPointerAt = 0;
let lastOwnerPointer: { owner: HTMLElement; at: number } | null = null;
let keyboardTrackerBound = false;
let cancelDeferredDismiss: (() => void) | null = null;

function readStoredImeMode(): ImeMode {
  try {
    const v = localStorage.getItem(IME_MODE_KEY);
    if (v === 'mongol' || v === 'latin' || v === 'system') return v;
  } catch {
    /* ignore */
  }
  return 'mongol';
}

export function getImeProvider(): CandidateProvider {
  if (!sharedProvider) {
    const base = resolveImeBaseUrl();
    sharedProvider = base ? new FallbackProvider(base) : new LocalCandidateProvider();
  }
  return sharedProvider;
}

export function preferVirtualIme(): boolean {
  if (/Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent)) return true;
  if (matchMedia('(hover: none) and (pointer: coarse)').matches) return true;
  return ('ontouchstart' in window || navigator.maxTouchPoints > 0) && matchMedia('(max-width: 960px)').matches;
}

function shouldSuppressNativeKeyboard(): boolean {
  return preferVirtualIme() && currentMode !== 'system';
}

function hideNativeVirtualKeyboard(): void {
  const vk = (navigator as Navigator & { virtualKeyboard?: { hide?: () => void } }).virtualKeyboard;
  try {
    vk?.hide?.();
  } catch {
    /* ignore */
  }
}

function rememberInputMode(el: HTMLElement): void {
  if (!el.hasAttribute(PREV_INPUTMODE_ATTR)) {
    el.setAttribute(PREV_INPUTMODE_ATTR, el.getAttribute('inputmode') ?? '');
  }
}

function syncElementNativeKeyboard(el: HTMLElement, suppress: boolean): void {
  if (suppress) {
    rememberInputMode(el);
    if (el.getAttribute('inputmode') !== 'none') {
      el.setAttribute('inputmode', 'none');
    }
    if (el.getAttribute('virtualkeyboardpolicy') !== 'manual') {
      el.setAttribute('virtualkeyboardpolicy', 'manual');
    }
    return;
  }

  if (!el.hasAttribute(PREV_INPUTMODE_ATTR)) return;
  const prev = el.getAttribute(PREV_INPUTMODE_ATTR) || '';
  el.removeAttribute(PREV_INPUTMODE_ATTR);
  if (prev) el.setAttribute('inputmode', prev);
  else el.removeAttribute('inputmode');

  if (el.getAttribute('virtualkeyboardpolicy') === 'manual') {
    el.removeAttribute('virtualkeyboardpolicy');
  }
}

/** 同步输入框及所有 contenteditable 子块的原生键盘抑制属性，避免 Android Chrome 弹出系统键盘。 */
function syncImeNativeKeyboard(ime: MglIME, suppress: boolean): void {
  const target = ime.targetEl;
  if (!target) return;
  if (!suppress) {
    syncElementNativeKeyboard(target, false);
    target.querySelectorAll<HTMLElement>(`[${PREV_INPUTMODE_ATTR}]`).forEach((el) => {
      syncElementNativeKeyboard(el, false);
    });
    return;
  }
  if (target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement || target.isContentEditable) {
    syncElementNativeKeyboard(target, true);
  }
  target.querySelectorAll<HTMLElement>('[contenteditable="true"]').forEach((ce) => {
    syncElementNativeKeyboard(ce, true);
  });
}

export function getImeMode(): ImeMode {
  return currentMode;
}

export function syncImeKeyboardHeight(): void {
  const root = document.documentElement;
  const kb = document.querySelector<HTMLElement>('mgl-keyboard[visible]');
  const h = kb ? Math.ceil(kb.getBoundingClientRect().height || kb.offsetHeight || 0) : 0;
  root.style.setProperty('--app-ime-kb', `${h}px`);
}

function scheduleImeKeyboardSync(): void {
  syncImeKeyboardHeight();
  window.requestAnimationFrame(syncImeKeyboardHeight);
}

function isImeChromeElement(node: EventTarget | null): boolean {
  if (!(node instanceof Element)) return false;
  if (node.closest(IME_CHROME_SEL)) return true;
  for (const ime of instances.keys()) {
    if (ime.keyboardEl?.contains(node) || ime.candidatesEl?.contains(node)) return true;
  }
  return false;
}

function isInsideImeChrome(target: EventTarget | null, path?: EventTarget[]): boolean {
  if (path?.length) {
    for (const node of path) {
      if (isImeChromeElement(node)) return true;
    }
  }
  return isImeChromeElement(target);
}

function isNodeInsideOwner(target: EventTarget | null, owner: HTMLElement, path?: EventTarget[]): boolean {
  if (path?.length && path.includes(owner)) return true;
  return target instanceof Node && (target === owner || owner.contains(target));
}

/** Whether `node` is the editable surface the IME writes into (excludes editor toolbar controls). */
function isImeTarget(ime: MglIME, node: EventTarget | null): boolean {
  const target = ime.targetEl;
  if (!target || !(node instanceof HTMLElement) || !target.contains(node)) return false;
  return node === target || node.isContentEditable;
}

function clearVisible(el: HTMLElement): void {
  el.removeAttribute('visible');
  (el as HTMLElement & { visible?: boolean }).visible = false;
}

function hideImeInstance(ime: MglIME): void {
  ime.core?.dismissComposition?.();
  ime.core?.setState?.({
    keyboardVisible: false,
    candidateVisible: false,
    candidates: [],
    composition: '',
    composing: false,
    preview: '',
    previewLen: 0,
  });
  ime.hideCandidates?.();
  ime.hideKeyboard();
  if (ime.keyboardEl) clearVisible(ime.keyboardEl);
  if (ime.candidatesEl) clearVisible(ime.candidatesEl);
  scheduleImeKeyboardSync();
}

function showImeInstance(ime: MglIME): void {
  if (currentMode === 'system' || ime.keyboardMode !== 'virtual' || !ime.getState().enabled) return;
  syncImeNativeKeyboard(ime, true);
  hideNativeVirtualKeyboard();
  if (ime.keyboardEl?.hasAttribute('visible')) return;
  ime.showKeyboard();
  scheduleImeKeyboardSync();
}

function hasVisibleKeyboard(): boolean {
  return Boolean(document.querySelector('mgl-keyboard[visible], mgl-candidates[visible]'));
}

function applyMode(ime: MglIME, mode: ImeMode): void {
  const mobile = preferVirtualIme();
  if (mode === 'system') {
    ime.disable();
    if (mobile) ime.setKeyboardMode('system');
    syncImeNativeKeyboard(ime, false);
    hideImeInstance(ime);
  } else {
    const wasVisible = Boolean(ime.keyboardEl?.hasAttribute('visible'));
    ime.enable();
    if (ime.getState().mode !== mode) ime.setMode(mode);
    if (mobile) ime.setKeyboardMode('virtual');
    syncImeNativeKeyboard(ime, mobile);
    // setKeyboardMode('virtual') always opens the keyboard; keep only the active instance open.
    if (ime.keyboardMode === 'virtual' && !wasVisible && !isImeTarget(ime, document.activeElement)) {
      hideImeInstance(ime);
    }
  }
}

export function setImeMode(mode: ImeMode): void {
  currentMode = mode;
  try {
    localStorage.setItem(IME_MODE_KEY, mode);
  } catch {
    /* ignore */
  }
  instances.forEach((_, ime) => applyMode(ime, mode));
  modeListeners.forEach((fn) => fn(mode));
}

export function cycleImeMode(): ImeMode {
  const next: ImeMode = currentMode === 'mongol' ? 'latin' : currentMode === 'latin' ? 'system' : 'mongol';
  setImeMode(next);
  return next;
}

export function onImeModeChange(fn: (m: ImeMode) => void): () => void {
  modeListeners.add(fn);
  return () => modeListeners.delete(fn);
}

export function isImeComposing(): boolean {
  for (const ime of instances.keys()) {
    const st = ime.getState();
    if (st.enabled && (st.composition || st.composing)) return true;
  }
  return false;
}

function registerIme(
  ime: MglIME,
  owner: HTMLElement,
  onDestroy?: () => void,
): { ime: MglIME; destroy: () => void } {
  instances.set(ime, owner);
  // MglIME opens the virtual keyboard on construction; only show it for a focused owner.
  if (ime.keyboardMode === 'virtual' && !isImeTarget(ime, document.activeElement)) hideImeInstance(ime);
  applyMode(ime, currentMode);

  ime.on('mgl-ime-mode-change', (detail) => {
    if (currentMode === 'system') return;
    const m = detail?.mode;
    if ((m === 'mongol' || m === 'latin') && m !== currentMode) {
      setImeMode(m);
    } else {
      syncImeNativeKeyboard(ime, shouldSuppressNativeKeyboard());
    }
  });

  // Drop late candidate responses that arrive after the virtual keyboard was dismissed.
  ime.on('state', () => {
    if (ime.keyboardMode === 'virtual' && ime.candidatesEl?.hasAttribute('visible') && !ime.keyboardEl?.hasAttribute('visible')) {
      clearVisible(ime.candidatesEl);
    }
  });

  return {
    ime,
    destroy() {
      onDestroy?.();
      hideImeInstance(ime);
      instances.delete(ime);
      // ime.destroy() strips inputmode from the target, so restore afterwards.
      if (ime.targetEl) rememberInputMode(ime.targetEl);
      ime.destroy();
      syncImeNativeKeyboard(ime, false);
      scheduleImeKeyboardSync();
    },
  };
}

export function attachFieldIme(el: HTMLElement): { ime: MglIME; destroy: () => void } {
  const mobile = preferVirtualIme();
  // MglIME overwrites inputmode on construction; capture the original value first.
  if (mobile) rememberInputMode(el);
  const ime = new MglIME({
    target: el,
    profile: mobile ? 'mobile' : 'auto',
    keyboard: mobile ? (currentMode === 'system' ? 'system' : 'virtual') : 'auto',
    mode: currentMode === 'latin' ? 'latin' : 'mongol',
    provider: getImeProvider(),
    mount: document.body,
  });

  // The virtual Enter key does not emit a DOM keydown; forward it for single-line inputs.
  if (el instanceof HTMLInputElement) {
    ime.keyboardEl?.addEventListener('mgl-keyboard-event', (e) => {
      const detail = (e as CustomEvent<{ type?: string; command?: string }>).detail;
      if (detail?.type !== 'command' || detail.command !== 'enter' || !ime.getState().enabled) return;
      el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true, cancelable: true }));
    });
  }

  return registerIme(ime, el);
}

function blurActiveOwner(): void {
  const active = document.activeElement;
  if (!(active instanceof HTMLElement)) return;
  for (const owner of instances.values()) {
    if (active === owner || owner.contains(active)) {
      active.blur();
      break;
    }
  }
}

function dismissAndBlur(): void {
  dismissOwnedIme();
  blurActiveOwner();
}

/**
 * Keep the keyboard layout frozen until the current press has produced its click,
 * so a centred modal does not move away from under the pointer.
 */
function deferDismissUntilClick(): void {
  const pending = Array.from(instances.keys()).filter(
    (ime) => ime.keyboardEl?.hasAttribute('visible') || ime.candidatesEl?.hasAttribute('visible'),
  );
  let timer = 0;
  const cleanup = () => {
    window.clearTimeout(timer);
    window.removeEventListener('pointerup', onPointerUp, true);
    window.removeEventListener('pointercancel', onPointerUp, true);
    window.removeEventListener('click', onClick, true);
    cancelDeferredDismiss = null;
  };
  const finish = () => {
    cleanup();
    const active = document.activeElement;
    for (const ime of pending) {
      const owner = instances.get(ime);
      if (!owner) continue;
      hideImeInstance(ime);
      if (active instanceof HTMLElement && isNodeInsideOwner(active, owner)) active.blur();
    }
    scheduleImeKeyboardSync();
  };
  const onPointerUp = () => {
    window.clearTimeout(timer);
    timer = window.setTimeout(finish, 400);
  };
  const onClick = () => {
    window.clearTimeout(timer);
    timer = window.setTimeout(finish, 0);
  };
  window.addEventListener('pointerup', onPointerUp, true);
  window.addEventListener('pointercancel', onPointerUp, true);
  window.addEventListener('click', onClick, true);
  cancelDeferredDismiss = cleanup;
}

function eventPath(e: Event): EventTarget[] {
  return typeof e.composedPath === 'function' ? e.composedPath() : [];
}

/** 同步内置虚拟键盘高度，并在点击外部、切换输入框或失焦时自动收起虚拟键盘。 */
export function trackImeKeyboard(): void {
  if (keyboardTrackerBound) return;
  keyboardTrackerBound = true;

  document.addEventListener('mgl-ime-keyboard-show', scheduleImeKeyboardSync);
  document.addEventListener('mgl-ime-keyboard-hide', scheduleImeKeyboardSync);
  window.visualViewport?.addEventListener('resize', scheduleImeKeyboardSync);

  // 1. 点击虚拟键盘和目标输入框以外区域时收起键盘；点进归属区域前先确保抑制系统键盘
  document.addEventListener(
    'pointerdown',
    (e: PointerEvent) => {
      cancelDeferredDismiss?.();
      lastOwnerPointer = null;
      const path = eventPath(e);
      if (isInsideImeChrome(e.target, path)) {
        lastImeUiPointerAt = Date.now();
        return;
      }

      for (const [ime, owner] of instances) {
        if (isNodeInsideOwner(e.target, owner, path)) {
          if (shouldSuppressNativeKeyboard()) {
            syncImeNativeKeyboard(ime, true);
          }
          const target = ime.targetEl;
          if (target && target !== owner && !(e.target instanceof Node && target.contains(e.target))) {
            lastOwnerPointer = { owner, at: Date.now() };
          }
          return;
        }
      }
      if (!hasVisibleKeyboard()) return;

      const targetEl = e.target instanceof Element ? e.target : null;
      const labelControl = targetEl?.closest('label')?.control ?? null;
      if (labelControl) {
        for (const [ime, owner] of instances) {
          if (isNodeInsideOwner(labelControl, owner)) {
            if (shouldSuppressNativeKeyboard()) {
              syncImeNativeKeyboard(ime, true);
            }
            lastOwnerPointer = { owner, at: Date.now() };
            return;
          }
        }
      }

      // 点击到其他原生输入框时交给 focusin 收起，避免居中弹窗提前位移导致点偏
      const nativeInput = targetEl?.closest<HTMLInputElement>(NATIVE_INPUT_SEL);
      if (nativeInput && !nativeInput.disabled) return;

      // 点击弹窗内按钮时延后到点击完成后再收起，防止按钮下移漏点
      if (targetEl?.closest(MODAL_INTERACTIVE_SEL) && targetEl.closest(MODAL_BACKDROP_SEL)) {
        deferDismissUntilClick();
        return;
      }

      dismissAndBlur();
    },
    true,
  );

  // Reopen a dismissed keyboard when its already-focused owner is tapped again.
  document.addEventListener('click', (e: MouseEvent) => {
    const path = eventPath(e);
    instances.forEach((owner, ime) => {
      if (!isNodeInsideOwner(e.target, owner, path)) return;
      if (isImeTarget(ime, document.activeElement)) showImeInstance(ime);
    });
  });

  // 2. 焦点切入非归属元素时关闭旧键盘；切入归属编辑区时同步抑制系统键盘并打开内置键盘
  document.addEventListener(
    'focusin',
    (e: FocusEvent) => {
      const path = eventPath(e);
      if (isInsideImeChrome(e.target, path)) return;
      const targetEl = e.target instanceof Element ? e.target : null;
      if (cancelDeferredDismiss) {
        if (!targetEl?.matches(NATIVE_INPUT_SEL)) return;
        cancelDeferredDismiss();
      }
      instances.forEach((owner, ime) => {
        if (!isNodeInsideOwner(e.target, owner, path)) {
          hideImeInstance(ime);
        } else if (isImeTarget(ime, e.target)) {
          if (shouldSuppressNativeKeyboard()) {
            if (e.target instanceof HTMLElement) syncElementNativeKeyboard(e.target, true);
            syncImeNativeKeyboard(ime, true);
            hideNativeVirtualKeyboard();
          }
          showImeInstance(ime);
        }
      });
    },
    true,
  );

  // 3. 输入框失去焦点（如点击系统返回或脚本 blur）后兜底关闭虚拟键盘
  document.addEventListener(
    'focusout',
    (e: FocusEvent) => {
      const path = eventPath(e);
      const affected: Array<[MglIME, HTMLElement]> = [];
      instances.forEach((owner, ime) => {
        if (isNodeInsideOwner(e.target, owner, path)) {
          affected.push([ime, owner]);
        }
      });
      if (!affected.length) return;

      window.setTimeout(() => {
        if (cancelDeferredDismiss || Date.now() - lastImeUiPointerAt < 350) return;
        const active = document.activeElement;
        if (isInsideImeChrome(active)) return;
        for (const [ime, owner] of affected) {
          if (!instances.has(ime) || isNodeInsideOwner(active, owner)) continue;
          // Pressing a non-focusable spot inside the editor host (e.g. toolbar gaps) keeps the keyboard.
          const pressedOwner = lastOwnerPointer?.owner === owner && Date.now() - lastOwnerPointer.at < 600;
          if (pressedOwner && (!active || active === document.body)) continue;
          hideImeInstance(ime);
        }
      }, 120);
    },
    true,
  );

  document.addEventListener('keydown', (e: KeyboardEvent) => {
    if (e.key === 'Escape' && hasVisibleKeyboard()) {
      dismissOwnedIme();
    }
  });
}

export async function commitPendingIme(): Promise<void> {
  const provider = sharedProvider instanceof FallbackProvider ? sharedProvider : null;
  if (provider) provider.skipNextWords = true;
  try {
    for (const ime of instances.keys()) {
      const st = ime.getState();
      if (!st.enabled) continue;
      // Only an unfinished composition is committed; next-word and mobile
      // suggestions are optional and must not be inserted on send.
      if (st.composition) {
        await ime.core?.commitCurrent?.({ addSpaceAfter: false });
      }
      ime.core?.dismissComposition?.();
    }
  } finally {
    if (provider) provider.skipNextWords = false;
  }
}

export function dismissOwnedIme(): void {
  instances.forEach((_, ime) => hideImeInstance(ime));
  // 兜底清除可能残留的孤立虚拟键盘节点属性
  document.querySelectorAll<HTMLElement>('mgl-keyboard[visible], mgl-candidates[visible]').forEach(clearVisible);
  scheduleImeKeyboardSync();
}

const EDITABLE_PART_SEL = '.toggle-title, .toggle-body, .block-content[contenteditable="true"]';
const SKIP_MARKER_SEL = '.list-marker, .callout-icon, .toggle-arrow, input';

function isSkipped(node: Node): boolean {
  return node.nodeType === 1 && Boolean((node as Element).matches?.(SKIP_MARKER_SEL));
}

function serializeText(node: Node | null): string {
  if (!node) return '';
  if (node.nodeType === 3) return (node as Text).data;
  if (node.nodeName === 'BR') return '\n';
  if (isSkipped(node)) return '';
  let out = '';
  for (const child of Array.from(node.childNodes)) out += serializeText(child);
  return out;
}

function serializedLen(node: Node | null): number {
  return serializeText(node).length;
}

function caretIndexIn(root: HTMLElement, container: Node, offset: number): number {
  const range = document.createRange();
  try {
    range.setStart(root, 0);
    range.setEnd(container, offset);
  } catch {
    return serializedLen(root);
  }
  return serializedLen(range.cloneContents());
}

function pointFromIndex(root: HTMLElement, index: number): { node: Node; offset: number } {
  let left = Math.max(0, index);
  const visit = (node: Node): { node: Node; offset: number } | null => {
    if (node.nodeType === 3) {
      const tNode = node as Text;
      if (left <= tNode.data.length) return { node: tNode, offset: left };
      left -= tNode.data.length;
      return null;
    }
    if (node.nodeName === 'BR') {
      if (left <= 0 && node.parentNode) {
        return {
          node: node.parentNode,
          offset: Array.prototype.indexOf.call(node.parentNode.childNodes, node),
        };
      }
      left -= 1;
      return null;
    }
    if (isSkipped(node)) return null;
    if (node.nodeType === 1) {
      for (const child of Array.from(node.childNodes)) {
        const hit = visit(child);
        if (hit) return hit;
      }
    }
    return null;
  };
  return visit(root) ?? { node: root, offset: root.childNodes.length };
}

/** Bind mgl-web-ime to mongolian-editor's dynamic contenteditable blocks. */
export function attachEditorIme(
  host: HTMLElement,
  editor: EditorCoreInstance,
): { ime: MglIME; destroy: () => void } {
  const getRoot = (): HTMLElement => host.querySelector<HTMLElement>('.editor-content') || host;
  let lastPart: HTMLElement | null = null;
  let imeRef: MglIME | null = null;

  const syncEditorBlocks = () => {
    if (imeRef) syncImeNativeKeyboard(imeRef, shouldSuppressNativeKeyboard());
  };

  const activePart = (): HTMLElement | null => {
    const root = getRoot();
    const sel = window.getSelection();
    if (sel && sel.rangeCount > 0) {
      const n = sel.anchorNode;
      const el = n?.nodeType === 1 ? (n as Element) : n?.parentElement;
      const found = el?.closest?.<HTMLElement>(EDITABLE_PART_SEL) ?? null;
      if (found && root.contains(found)) {
        lastPart = found;
        return found;
      }
    }
    if (lastPart && root.contains(lastPart)) return lastPart;
    return root.querySelector<HTMLElement>(EDITABLE_PART_SEL);
  };

  const focusPart = (el: HTMLElement | null) => {
    if (!el) return;
    const ce = el.closest<HTMLElement>('[contenteditable="true"]') || el;
    if (shouldSuppressNativeKeyboard()) {
      syncElementNativeKeyboard(ce, true);
      hideNativeVirtualKeyboard();
    }
    if (document.activeElement !== ce) ce.focus({ preventScroll: true });
  };

  const adapter = createCustomAdapter({
    getElement: () => activePart(),
    focus: () => focusPart(activePart()),
    blur: () => activePart()?.blur(),
    getText: () => serializeText(activePart()),
    getSelection: () => {
      const el = activePart();
      const sel = window.getSelection();
      if (!el || !sel || !sel.rangeCount) {
        const len = serializedLen(el);
        return { start: len, end: len };
      }
      const range = sel.getRangeAt(0);
      if (el !== range.commonAncestorContainer && !el.contains(range.commonAncestorContainer)) {
        const len = serializedLen(el);
        return { start: len, end: len };
      }
      const start = caretIndexIn(el, range.startContainer, range.startOffset);
      const end = range.collapsed ? start : caretIndexIn(el, range.endContainer, range.endOffset);
      return { start, end };
    },
    setSelection: ({ start, end }: { start: number; end?: number }) => {
      const el = activePart();
      if (!el) return;
      const from = pointFromIndex(el, start);
      const to = pointFromIndex(el, end ?? start);
      const range = document.createRange();
      range.setStart(from.node, from.offset);
      range.setEnd(to.node, to.offset);
      const sel = window.getSelection();
      sel?.removeAllRanges();
      sel?.addRange(range);
    },
    insertText: (text: string) => {
      focusPart(activePart());
      if (text === '\n' || text === '\r\n') {
        if (editor.insertBreak()) {
          syncEditorBlocks();
          return;
        }
        document.execCommand('insertLineBreak');
        return;
      }
      document.execCommand('insertText', false, text);
    },
    deleteBackward: () => {
      focusPart(activePart());
      if (editor.deleteAtBoundary()) {
        syncEditorBlocks();
        return;
      }
      document.execCommand('delete');
    },
    deleteForward: () => {
      focusPart(activePart());
      document.execCommand('forwardDelete');
    },
    replaceSelection: (text: string) => {
      focusPart(activePart());
      if (!text) document.execCommand('delete');
      else document.execCommand('insertText', false, text);
    },
    getCaretRect: () => {
      const el = activePart();
      const sel = window.getSelection();
      const range = sel?.rangeCount ? sel.getRangeAt(0) : null;
      const inside = Boolean(range && el && (el === range.commonAncestorContainer || el.contains(range.commonAncestorContainer)));
      if (!inside || !range) return measureCaretRect(null, el);
      const caret = range.cloneRange();
      caret.collapse(true);
      return measureCaretRect(caret, el);
    },
  });

  const mobile = preferVirtualIme();
  const root = getRoot();
  if (mobile) rememberInputMode(root);
  const ime = new MglIME({
    target: root,
    adapter,
    profile: mobile ? 'mobile' : 'auto',
    keyboard: mobile ? (currentMode === 'system' ? 'system' : 'virtual') : 'auto',
    mode: currentMode === 'latin' ? 'latin' : 'mongol',
    provider: getImeProvider(),
    mount: document.body,
  });

  imeRef = ime;

  // 监听 mongolian-editor 动态新建/重置块，实时补齐 inputmode="none" 与 virtualkeyboardpolicy="manual"
  const observer = new MutationObserver(() => {
    if (shouldSuppressNativeKeyboard()) {
      syncImeNativeKeyboard(ime, true);
    }
  });
  observer.observe(root, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['contenteditable'],
  });

  return registerIme(ime, host, () => observer.disconnect());
}
