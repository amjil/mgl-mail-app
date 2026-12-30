declare module 'mgl-common-ui' {
  export interface MnPullRefreshLabels {
    pull?: string;
    release?: string;
    refreshing?: string;
  }
  export interface MnPullRefreshOptions {
    onRefresh: () => Promise<void> | void;
    onError?: (err: unknown) => void;
    content?: HTMLElement | null;
    enabled?: boolean | (() => boolean);
    threshold?: number;
    maxPull?: number;
    holdDistance?: number;
    labels?: MnPullRefreshLabels;
  }
  export interface MnPullRefreshApi {
    setEnabled(enabled: boolean): void;
    destroy(): void;
  }

  export function install(options?: {
    selector?: string;
    wheel?: boolean;
    keyboard?: boolean;
    drag?: boolean;
    historySwipe?: boolean;
  }): () => void;
  export function initVisualViewport(): void;
  export function portal(node: HTMLElement, options?: { className?: string }): () => void;
  export function enhanceSelect(
    select: HTMLSelectElement,
    options?: { portal?: boolean },
  ): { sync(): void; open(): void; close(): void; destroy(): void };
  export function attachPullRightRefresh(
    surface: HTMLElement,
    options: MnPullRefreshOptions,
  ): MnPullRefreshApi;
}

declare module 'mgl-common-ui/style.css';

declare module 'mgl-web-ime' {
  export class CandidateProvider {
    getCandidates(input: string, context?: Record<string, unknown>): Promise<string[]>;
    getNextWords?(word: string): Promise<string[]>;
  }
  export class LocalCandidateProvider extends CandidateProvider {}
  export class RemoteCandidateProvider extends CandidateProvider {
    constructor(options: { baseUrl: string; timeoutMs?: number });
  }
  export class MglIME {
    targetEl: HTMLElement | null;
    keyboardMode: string;
    keyboardEl?: HTMLElement;
    candidatesEl?: HTMLElement & { visible?: boolean; positionNear?(rect: DOMRect): void };
    profile?: string;
    core?: {
      provider?: CandidateProvider;
      state?: { enabled?: boolean; composition?: string; composing?: boolean; candidates?: string[] };
      setProvider?(p: CandidateProvider): void;
      setState?(patch: Record<string, unknown>): void;
      dismissComposition?(): void;
      commitCurrent?(opts?: { addSpaceAfter?: boolean }): Promise<void>;
    };
    constructor(options: Record<string, unknown>);
    enable(): void;
    disable(): void;
    setMode(mode: 'mongol' | 'latin'): void;
    setKeyboardMode(mode: 'virtual' | 'system' | 'auto'): void;
    showKeyboard(): void;
    hideKeyboard(): void;
    hideCandidates?(): void;
    getState(): { mode: string; enabled: boolean; composition?: string; composing?: boolean; candidates?: string[] };
    on(event: string, cb: (detail: Record<string, unknown>) => void): void;
    destroy(): void;
  }
  export function createCustomAdapter(spec: Record<string, unknown>): Record<string, unknown>;
  export function measureCaretRect(range: Range | null, el: HTMLElement | null): DOMRect | null;
}

declare module 'mgl-web-ime/styles/ime.css';

declare module 'mongolian-editor' {
  export interface EditorBlockNode {
    id?: string | null;
    type: string;
    html?: string;
    text?: string;
    data?: Record<string, unknown> | null;
    checked?: boolean;
    collapsed?: boolean;
    url?: string;
    title?: string;
    desc?: string;
    width?: number;
    height?: number;
    children?: EditorBlockNode[];
  }
  export interface EditorCoreInstance {
    getHtml(): string;
    setHtml(html: string, opts?: { resetHistory?: boolean }): void;
    getJson(): EditorBlockNode[];
    setJson(nodes: EditorBlockNode[], opts?: { resetHistory?: boolean }): void;
    getBlocks(): EditorBlockNode[];
    setBlocks(blocks: EditorBlockNode[], opts?: { resetHistory?: boolean }): void;
    undo(): boolean;
    redo(): boolean;
    insertBreak(): boolean;
    deleteAtBoundary(): boolean;
    insertBlock(type: string): boolean;
    setReadOnly(value: boolean): void;
    isReadOnly(): boolean;
    focus(): void;
    destroy(): void;
  }
  export function createEditorCore(
    container: string | HTMLElement,
    options?: Record<string, unknown>,
  ): EditorCoreInstance | null;
}
