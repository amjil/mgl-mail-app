import DOMPurify from 'dompurify';
import { containsMongolian } from './search';

const SAFE_LINK_RE = /^(?:https?:|mailto:|tel:)/i;
const REMOTE_IMG_RE = /^https?:\/\//i;
const PLACEHOLDER_IMG =
  'data:image/svg+xml,' +
  encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="#8ea6c2" stroke-width="1.5"><rect x="3" y="3" width="18" height="18" rx="3"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="M21 15l-5-5L5 21"/></svg>',
  );

export interface SanitizedMailHtml {
  html: string;
  blockedRemoteImages: number;
  cidRefs: string[];
  preferVertical: boolean;
}

const NAMED_COLORS: Record<string, [number, number, number]> = {
  black: [0, 0, 0],
  dimgray: [105, 105, 105],
  dimgrey: [105, 105, 105],
  gray: [128, 128, 128],
  grey: [128, 128, 128],
  darkslategray: [47, 79, 79],
  navy: [0, 0, 128],
  midnightblue: [25, 25, 112],
  white: [255, 255, 255],
  whitesmoke: [245, 245, 245],
};

function parseRgb(raw: string): [number, number, number] | null {
  const s = raw.trim().toLowerCase().replace(/\s*!\s*important$/i, '');
  if (Object.prototype.hasOwnProperty.call(NAMED_COLORS, s)) return NAMED_COLORS[s];
  const hex = s.match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i);
  if (hex) {
    const h = hex[1];
    if (h.length === 3) {
      return [
        parseInt(h[0] + h[0], 16),
        parseInt(h[1] + h[1], 16),
        parseInt(h[2] + h[2], 16),
      ];
    }
    return [
      parseInt(h.slice(0, 2), 16),
      parseInt(h.slice(2, 4), 16),
      parseInt(h.slice(4, 6), 16),
    ];
  }
  const rgb = s.match(/^rgba?\(\s*(\d+)\s*[, ]\s*(\d+)\s*[, ]\s*(\d+)/);
  if (rgb) {
    return [Number(rgb[1]), Number(rgb[2]), Number(rgb[3])];
  }
  return null;
}

function colorLuminance(raw: string): number | null {
  const rgb = parseRgb(raw);
  if (!rgb) return null;
  return (0.299 * rgb[0] + 0.587 * rgb[1] + 0.114 * rgb[2]) / 255;
}

function backgroundLuminance(el: Element): number | null {
  let lum: number | null = null;
  const style = el.getAttribute('style') || '';
  for (const decl of style.split(';')) {
    const m = decl.match(/^\s*background(?:-color)?\s*:\s*(.+)$/i);
    // Declarations carrying url() are stripped below, so they never paint.
    if (!m || m[1].toLowerCase().includes('url(')) continue;
    const tokens = m[1].replace(/!\s*important\s*$/i, '').match(/rgba?\([^)]*\)|[^\s]+/gi) || [];
    for (const token of tokens) {
      if (/^rgba\([^)]*[,/]\s*0(?:\.0*)?\s*\)$/i.test(token)) continue;
      const next = colorLuminance(token);
      if (next !== null) {
        lum = next;
        break;
      }
    }
  }
  if (lum !== null) return lum;
  const bgAttr = el.getAttribute('bgcolor');
  return bgAttr ? colorLuminance(bgAttr) : null;
}

function hasLightBackground(el: Element): boolean {
  let cur: Element | null = el;
  while (cur) {
    const lum = backgroundLuminance(cur);
    if (lum !== null) return lum >= 0.6;
    cur = cur.parentElement;
  }
  return false;
}

function darkSurfaceForLightColor(raw: string): string | null {
  const lum = colorLuminance(raw);
  if (lum === null || lum < 0.82) return null;
  // 纯白/近白纸底融入阅读器背景，浅灰卡片/次级按钮降为深蓝灰
  return lum >= 0.94 ? '#152030' : '#223247';
}

export function sanitizeMailHtml(
  rawHtml: string,
  opts: {
    allowRemoteImages?: boolean;
    cidUrlMap?: Record<string, string>;
    dark?: boolean;
  } = {},
): SanitizedMailHtml {
  const { allowRemoteImages = false, cidUrlMap = {}, dark = false } = opts;

  const clean = DOMPurify.sanitize(rawHtml, {
    USE_PROFILES: { html: true },
    FORBID_TAGS: ['script', 'style', 'iframe', 'object', 'embed', 'form', 'input', 'button', 'textarea', 'select', 'meta', 'link', 'base', 'svg', 'math'],
    FORBID_ATTR: ['srcdoc', 'formaction', 'xlink:href'],
    ALLOW_UNKNOWN_PROTOCOLS: false,
  });

  const tpl = document.createElement('template');
  tpl.innerHTML = clean;

  let blockedRemoteImages = 0;
  const cidSet = new Set<string>();

  tpl.content.querySelectorAll('a').forEach((a) => {
    const href = (a.getAttribute('href') || '').trim();
    if (!SAFE_LINK_RE.test(href)) {
      a.removeAttribute('href');
    } else {
      a.setAttribute('target', '_blank');
      a.setAttribute('rel', 'noopener noreferrer');
    }
  });

  tpl.content.querySelectorAll('img').forEach((img) => {
    img.removeAttribute('srcset');
    const src = (img.getAttribute('src') || '').trim();

    if (/^cid:/i.test(src)) {
      const cid = src.slice(4).trim().replace(/^<|>$/g, '');
      if (cid) {
        cidSet.add(cid);
        if (cidUrlMap[cid]) {
          img.setAttribute('src', cidUrlMap[cid]);
        } else {
          img.setAttribute('src', PLACEHOLDER_IMG);
          img.setAttribute('data-cid-pending', cid);
        }
      }
      return;
    }

    if (REMOTE_IMG_RE.test(src)) {
      if (!allowRemoteImages) {
        blockedRemoteImages += 1;
        img.setAttribute('data-remote-src', src);
        img.setAttribute('src', PLACEHOLDER_IMG);
        img.setAttribute('class', 'mgl-blocked-img');
      } else {
        img.setAttribute('referrerpolicy', 'no-referrer');
      }
      return;
    }

    if (!/^data:image\/(?:png|jpe?g|gif|webp|avif|bmp);base64,/i.test(src)) {
      img.removeAttribute('src');
    }
  });

  // Strip inline CSS that could track via background images, escape layout bounds,
  // or render glaring white cards / invisible dark text against a dark reader surface.
  tpl.content.querySelectorAll<HTMLElement>('[style], [color], [bgcolor]').forEach((el) => {
    if (dark && el.hasAttribute('bgcolor')) {
      const mapped = darkSurfaceForLightColor(el.getAttribute('bgcolor') || '');
      if (mapped) el.setAttribute('bgcolor', mapped);
    }

    const rawStyle = el.getAttribute('style') || '';
    let nextDecls: string[] = [];
    if (rawStyle) {
      nextDecls = rawStyle
        .split(';')
        .map((s) => s.trim())
        .filter((decl) => {
          if (!decl) return false;
          const lower = decl.toLowerCase();
          if (lower.includes('url(') || lower.includes('expression(') || lower.includes('@import')) {
            return false;
          }
          if (/^position\s*:\s*(?:fixed|absolute|sticky)/i.test(lower)) return false;
          return true;
        })
        .map((decl) => {
          if (!dark) return decl;
          const bgMatch = decl.match(/^\s*background(?:-color)?\s*:\s*(.+)$/i);
          if (!bgMatch || bgMatch[1].toLowerCase().includes('gradient(')) return decl;
          const tokens = bgMatch[1].replace(/!\s*important\s*$/i, '').match(/rgba?\([^)]*\)|[^\s]+/gi) || [];
          for (const token of tokens) {
            if (/^rgba\([^)]*[,/]\s*0(?:\.0*)?\s*\)$/i.test(token)) continue;
            const mapped = darkSurfaceForLightColor(token);
            if (mapped) return `background-color: ${mapped}`;
          }
          return decl;
        });
      if (nextDecls.length) el.setAttribute('style', nextDecls.join('; '));
      else el.removeAttribute('style');
    }

    // 在背景重映射后再检查当前是否在浅色背景上，以便同步清理黑字和深蓝链接
    const onLightBg = dark ? hasLightBackground(el) : true;

    if (dark && !onLightBg && el.hasAttribute('color')) {
      const lum = colorLuminance(el.getAttribute('color') || '');
      if (lum !== null && lum < 0.48) el.removeAttribute('color');
    }

    if (dark && !onLightBg && nextDecls.length) {
      const filtered = nextDecls.filter((decl) => {
        if (!/^color\s*:/i.test(decl)) return true;
        const val = decl.slice(decl.indexOf(':') + 1);
        const lum = colorLuminance(val);
        return lum === null || lum >= 0.48;
      });
      if (filtered.length) el.setAttribute('style', filtered.join('; '));
      else el.removeAttribute('style');
    }
  });

  const plain = tpl.content.textContent || '';
  const hasComplexTable = Boolean(tpl.content.querySelector('table table, table[width]'));
  const hasVerticalStyle = /writing-mode\s*:\s*vertical-lr/i.test(rawHtml);
  const preferVertical = hasVerticalStyle || (containsMongolian(plain) && !hasComplexTable);

  return {
    html: tpl.innerHTML,
    blockedRemoteImages,
    cidRefs: [...cidSet],
    preferVertical,
  };
}

/** Build an isolated document for <iframe sandbox="allow-popups allow-popups-to-escape-sandbox">. */
export function buildSandboxSrcDoc(
  sanitizedHtml: string,
  opts: { dark: boolean; vertical: boolean; fontScale: number; origin: string },
): string {
  const bg = opts.dark ? '#152030' : '#f8fbff';
  const text = opts.dark ? '#e8f1fb' : '#142233';
  const muted = opts.dark ? '#8ea6c2' : '#526982';
  const accent = opts.dark ? '#60b0ff' : '#256fb8';
  const border = opts.dark ? 'rgba(148, 194, 240, 0.22)' : 'rgba(34, 82, 134, 0.18)';
  const fontUrl = `${opts.origin}/fonts/OyunQaganTig.ttf`;

  const modeCss = opts.vertical
    ? `
      html, body {
        writing-mode: vertical-lr;
        -webkit-writing-mode: vertical-lr;
        text-orientation: mixed;
        height: 100%;
        overflow-x: auto;
        overflow-y: hidden;
        font-family: "Oyun Qagan Tig", "Noto Sans Mongolian", "Mongolian Baiti", serif;
        font-size: ${Math.round(19 * opts.fontScale)}px;
        line-height: 1.85;
      }
      img { max-height: 85vh; max-width: none; height: auto; }
    `
    : `
      html, body {
        writing-mode: horizontal-tb;
        font-family: "IBM Plex Sans", -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
        font-size: ${Math.round(15 * opts.fontScale)}px;
        line-height: 1.65;
        overflow-x: auto;
        overflow-y: auto;
      }
      img { max-width: 100%; height: auto; }
    `;

  return `<!doctype html>
<html>
<head>
<meta charset="utf-8" />
<meta name="referrer" content="no-referrer" />
<style>
@font-face {
  font-family: "Oyun Qagan Tig";
  src: url("${fontUrl}") format("truetype");
  font-display: swap;
}
* { box-sizing: border-box; }
html, body {
  margin: 0;
  padding: 18px 20px;
  background: ${bg};
  color: ${text};
  word-break: break-word;
}
${modeCss}
a { color: ${accent}; }
blockquote {
  margin: 0.75em 0;
  padding: 0.25em 0.85em;
  border-inline-start: 3px solid ${border};
  color: ${muted};
}
pre, code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.9em;
  white-space: pre-wrap;
}
table { max-width: 100%; border-collapse: collapse; }
.mgl-blocked-img {
  width: 28px !important;
  height: 28px !important;
  padding: 4px;
  border: 1px dashed ${border};
  border-radius: 6px;
  vertical-align: middle;
}
</style>
</head>
<body>${sanitizedHtml}</body>
</html>`;
}
