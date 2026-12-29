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

export function sanitizeMailHtml(
  rawHtml: string,
  opts: {
    allowRemoteImages?: boolean;
    cidUrlMap?: Record<string, string>;
  } = {},
): SanitizedMailHtml {
  const { allowRemoteImages = false, cidUrlMap = {} } = opts;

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

  // Strip inline CSS that could track via background images or escape layout bounds.
  tpl.content.querySelectorAll<HTMLElement>('[style]').forEach((el) => {
    const rawStyle = el.getAttribute('style') || '';
    const safeStyle = rawStyle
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
      .join('; ');
    if (safeStyle) el.setAttribute('style', safeStyle);
    else el.removeAttribute('style');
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
