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

function resolveImeBaseUrl(): string | null {
  const raw = String(import.meta.env.VITE_IME_BASE_URL ?? '').trim().replace(/\/+$/, '');
  if (!raw || raw === 'off') return null;
  if (location.protocol === 'https:' && raw.startsWith('http://')) return null;
  return raw;
}

class FallbackProvider extends CandidateProvider {
  private local = new LocalCandidateProvider();
  private remote: RemoteCandidateProvider;
  private failures = 0;

  constructor(baseUrl: string) {
    super();
    this.remote = new RemoteCandidateProvider({ baseUrl, timeoutMs: 800 });
    window.addEventListener('online', () => { this.failures = 0; });
  }

  async getCandidates(input: string, ctx?: Record<string, unknown>): Promise<string[]> {
    if (this.failures >= 3 || !navigator.onLine) {
      return this.local.getCandidates(input, ctx);
    }
    const words = await this.remote.getCandidates(input, ctx);
    if (words.length) {
      this.failures = 0;
      return words;
    }
    this.failures += 1;
    return this.local.getCandidates(input, ctx);
  }
}

let sharedProvider: CandidateProvider | null = null;
const instances = new Set<MglIME>();
let currentMode: ImeMode = readStoredImeMode();
const modeListeners = new Set<(m: ImeMode) => void>();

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
  return ('ontouchstart' in window || navigator.maxTouchPoints > 0) && matchMedia('(max-width: 960px)').matches;
}

export function getImeMode(): ImeMode {
  return currentMode;
}

function applyMode(ime: MglIME, mode: ImeMode): void {
  const mobile = preferVirtualIme();
  if (mode === 'system') {
    ime.disable();
    if (mobile) ime.setKeyboardMode('system');
    ime.hideKeyboard();
  } else {
    ime.enable();
    if (ime.getState().mode !== mode) ime.setMode(mode);
    if (mobile) ime.setKeyboardMode('virtual');
  }
}

export function setImeMode(mode: ImeMode): void {
  currentMode = mode;
  try {
    localStorage.setItem(IME_MODE_KEY, mode);
  } catch {
    /* ignore */
  }
  instances.forEach((ime) => applyMode(ime, mode));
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
  for (const ime of instances) {
    const st = ime.getState();
    if (st.enabled && (st.composition || st.composing)) return true;
  }
  return false;
}

export function attachFieldIme(el: HTMLElement): { ime: MglIME; destroy: () => void } {
  const mobile = preferVirtualIme();
  const ime = new MglIME({
    target: el,
    profile: mobile ? 'mobile' : 'auto',
    keyboard: mobile ? (currentMode === 'system' ? 'system' : 'virtual') : 'auto',
    mode: currentMode === 'latin' ? 'latin' : 'mongol',
    provider: getImeProvider(),
    mount: document.body,
  });
  instances.add(ime);
  applyMode(ime, currentMode);

  ime.on('mgl-ime-mode-change', (detail) => {
    if (currentMode === 'system') return;
    const m = detail?.mode;
    if ((m === 'mongol' || m === 'latin') && m !== currentMode) setImeMode(m);
  });

  return {
    ime,
    destroy() {
      instances.delete(ime);
      ime.destroy();
    },
  };
}

/** Sync the built-in virtual keyboard height into --app-ime-kb so content is not covered. */
export function trackImeKeyboard(): void {
  const root = document.documentElement;
  const sync = () => {
    const kb = document.querySelector<HTMLElement>('mgl-keyboard[visible]');
    const h = kb ? Math.ceil(kb.getBoundingClientRect().height || kb.offsetHeight || 0) : 0;
    root.style.setProperty('--app-ime-kb', `${h}px`);
  };
  document.addEventListener('mgl-ime-keyboard-show', sync);
  document.addEventListener('mgl-ime-keyboard-hide', sync);
  window.visualViewport?.addEventListener('resize', sync);
}

export async function commitPendingIme(): Promise<void> {
  for (const ime of instances) {
    const st = ime.getState();
    if (st.enabled && (st.composition || (st.candidates?.length ?? 0) > 0)) {
      await ime.core?.commitCurrent?.({ addSpaceAfter: false });
    }
  }
}

export function dismissOwnedIme(): void {
  instances.forEach((ime) => {
    ime.core?.setState?.({ keyboardVisible: false, candidateVisible: false, candidates: [], composition: '' });
    ime.hideCandidates?.();
    ime.hideKeyboard();
  });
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
        if (editor.insertBreak()) return;
        document.execCommand('insertLineBreak');
        return;
      }
      document.execCommand('insertText', false, text);
    },
    deleteBackward: () => {
      focusPart(activePart());
      if (editor.deleteAtBoundary()) return;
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
  const ime = new MglIME({
    target: getRoot(),
    adapter,
    profile: mobile ? 'mobile' : 'auto',
    keyboard: mobile ? (currentMode === 'system' ? 'system' : 'virtual') : 'auto',
    mode: currentMode === 'latin' ? 'latin' : 'mongol',
    provider: getImeProvider(),
    mount: document.body,
  });

  instances.add(ime);
  applyMode(ime, currentMode);
  ime.on('mgl-ime-mode-change', (detail) => {
    if (currentMode === 'system') return;
    const m = detail?.mode;
    if ((m === 'mongol' || m === 'latin') && m !== currentMode) setImeMode(m);
  });

  return {
    ime,
    destroy() {
      instances.delete(ime);
      ime.destroy();
    },
  };
}
