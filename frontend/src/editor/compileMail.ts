import DOMPurify from 'dompurify';
import type { EditorBlockNode } from 'mongolian-editor';
import type { InlineUploadFile } from '@/api/send';
import type { CachedMessage, CachedMessageBody } from '@/db';
import { containsMongolian } from '@/utils/search';

const DATA_IMAGE_RE = /^data:(image\/(?:png|jpe?g|gif|webp|avif|bmp));base64,([A-Za-z0-9+/=\s]+)$/i;

export interface CompiledMail {
  htmlBody: string;
  textBody: string;
  inlineFiles: InlineUploadFile[];
  usedVertical: boolean;
}

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function sanitizeInlineHtml(raw: string): string {
  return DOMPurify.sanitize(raw, {
    ALLOWED_TAGS: ['b', 'strong', 'i', 'em', 'u', 's', 'del', 'code', 'a', 'br', 'span'],
    ALLOWED_ATTR: ['href', 'target', 'rel'],
  });
}

function htmlToPlain(rawHtml: string): string {
  const tpl = document.createElement('template');
  tpl.innerHTML = rawHtml.replace(/<br\s*\/?>/gi, '\n');
  return (tpl.content.textContent || '').replace(/\u200b/g, '').trim();
}

function dataUrlToInlineFile(dataUrl: string, seq: number): InlineUploadFile | null {
  const m = dataUrl.trim().match(DATA_IMAGE_RE);
  if (!m) return null;
  const mime = m[1].toLowerCase();
  const b64 = m[2].replace(/\s+/g, '');
  const binary = atob(b64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
  const ext = mime.split('/')[1]?.replace('jpeg', 'jpg') || 'png';
  const rand = Math.random().toString(36).slice(2, 8);
  return {
    cid: `inline-${seq}-${rand}@mgl-mail`,
    filename: `image-${seq}.${ext}`,
    blob: new Blob([bytes], { type: mime }),
  };
}

/** Compile a mongolian-editor block tree into compatible HTML, plain text, and cid inline images. */
export function compileBlocksToMail(
  nodes: EditorBlockNode[],
  opts: { vertical?: boolean } = {},
): CompiledMail {
  const inlineFiles: InlineUploadFile[] = [];
  const plainLines: string[] = [];
  let imgSeq = 0;

  const renderNodes = (list: EditorBlockNode[], depth: number): string => {
    const parts: string[] = [];
    const indentPad = depth > 0 ? 'padding-inline-start:1.5em;border-inline-start:2px solid #d5e2f0;' : '';

    for (const node of list || []) {
      const type = node.type || 'paragraph';
      const innerHtml = sanitizeInlineHtml(node.html || '');
      const text = node.text?.trim() || htmlToPlain(innerHtml);
      const padPrefix = '  '.repeat(depth);
      const data = (node.data || {}) as Record<string, unknown>;

      let blockHtml = '';

      if (type === 'divider') {
        blockHtml = '<hr style="border:0;border-top:1px solid #cbd5e1;margin:14px 0;" />';
        plainLines.push(`${padPrefix}---`);
      } else if (type === 'image') {
        const rawUrl = String(data.url || node.url || '').trim();
        const w = Number(data.width ?? node.width) || 0;
        const h = Number(data.height ?? node.height) || 0;
        if (rawUrl) {
          let src = rawUrl;
          if (DATA_IMAGE_RE.test(rawUrl)) {
            imgSeq += 1;
            const extracted = dataUrlToInlineFile(rawUrl, imgSeq);
            if (extracted) {
              inlineFiles.push(extracted);
              src = `cid:${extracted.cid}`;
            }
          }
          const sizeStyle = [
            w > 0 ? `width:${Math.round(w)}px` : 'max-width:100%',
            h > 0 ? `height:${Math.round(h)}px` : 'height:auto',
          ].join(';');
          blockHtml = `<p style="margin:10px 0;"><img src="${escapeHtml(src)}" alt="" style="display:block;border-radius:6px;${sizeStyle};" /></p>`;
          plainLines.push(`${padPrefix}[Image]`);
        }
      } else if (type === 'bookmark') {
        const url = String(data.url || node.url || '').trim();
        const title = String(data.title || node.title || url);
        const desc = String(data.desc || node.desc || '');
        if (url) {
          blockHtml =
            `<div style="margin:10px 0;padding:10px 12px;border:1px solid #cbd5e1;border-radius:8px;background:#f8fafc;">` +
            `<a href="${escapeHtml(url)}" target="_blank" rel="noopener noreferrer" style="color:#256fb8;font-weight:600;text-decoration:none;">${escapeHtml(title)}</a>` +
            (desc ? `<div style="margin-top:4px;font-size:13px;color:#64748b;">${escapeHtml(desc)}</div>` : '') +
            `<div style="margin-top:4px;font-size:12px;color:#64748b;word-break:break-all;">${escapeHtml(url)}</div></div>`;
          plainLines.push(`${padPrefix}${title} (${url})`);
        }
      } else if (type === 'heading-1' || type === 'heading-2' || type === 'heading-3') {
        const tag = type === 'heading-1' ? 'h1' : type === 'heading-2' ? 'h2' : 'h3';
        const fs = type === 'heading-1' ? '24px' : type === 'heading-2' ? '20px' : '17px';
        blockHtml = `<${tag} style="margin:12px 0 8px;font-size:${fs};font-weight:700;line-height:1.4;">${innerHtml || '<br>'}</${tag}>`;
        if (text) plainLines.push(`${padPrefix}${text}`);
      } else if (type === 'blockquote') {
        blockHtml = `<blockquote style="margin:10px 0;padding:6px 12px;border-inline-start:3px solid #256fb8;background:#f1f6fc;color:#475569;">${innerHtml || '<br>'}</blockquote>`;
        if (text) plainLines.push(`${padPrefix}> ${text.replace(/\n/g, `\n${padPrefix}> `)}`);
      } else if (type === 'callout') {
        blockHtml = `<div style="margin:10px 0;padding:10px 12px;border:1px solid #93c5fd;border-radius:8px;background:#eff6ff;">💡 ${innerHtml || '<br>'}</div>`;
        if (text) plainLines.push(`${padPrefix}[Note] ${text}`);
      } else if (type === 'list-item') {
        blockHtml = `<p style="margin:6px 0;">• ${innerHtml || '<br>'}</p>`;
        if (text) plainLines.push(`${padPrefix}• ${text}`);
      } else if (type === 'ordered-list-item') {
        const num = String((node as unknown as Record<string, unknown>).number || '1');
        blockHtml = `<p style="margin:6px 0;">${escapeHtml(num)}. ${innerHtml || '<br>'}</p>`;
        if (text) plainLines.push(`${padPrefix}${num}. ${text}`);
      } else if (type === 'task') {
        const box = node.checked ? '☑' : '☐';
        blockHtml = `<p style="margin:6px 0;">${box} ${innerHtml || '<br>'}</p>`;
        if (text) plainLines.push(`${padPrefix}${node.checked ? '[x]' : '[ ]'} ${text}`);
      } else if (type === 'toggle') {
        const bodyHtml = sanitizeInlineHtml(String(data.bodyHtml || ''));
        blockHtml = `<div style="margin:8px 0;"><div style="font-weight:600;">▾ ${innerHtml || '<br>'}</div>${bodyHtml ? `<div style="margin-top:4px;">${bodyHtml}</div>` : ''}</div>`;
        if (text) plainLines.push(`${padPrefix}${text}`);
        const bodyPlain = htmlToPlain(bodyHtml);
        if (bodyPlain) plainLines.push(`${padPrefix}  ${bodyPlain}`);
      } else {
        blockHtml = `<p style="margin:8px 0;line-height:1.8;">${innerHtml || '<br>'}</p>`;
        if (text) plainLines.push(`${padPrefix}${text}`);
      }

      if (node.children?.length) {
        const kidsHtml = renderNodes(node.children, depth + 1);
        blockHtml += `<div style="margin:4px 0 8px;${indentPad}">${kidsHtml}</div>`;
      }
      parts.push(blockHtml);
    }

    return parts.join('\n');
  };

  const innerBody = renderNodes(nodes, 0);
  const textBody = plainLines.join('\n').trim();
  const usedVertical = opts.vertical ?? containsMongolian(textBody);

  const wrapperStyle = usedVertical
    ? 'writing-mode:vertical-lr;-webkit-writing-mode:vertical-lr;text-orientation:mixed;font-family:"Oyun Qagan Tig","Noto Sans Mongolian","Mongolian Baiti",serif;font-size:18px;line-height:1.85;color:#142233;'
    : 'font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","Noto Sans",sans-serif;font-size:15px;line-height:1.65;color:#142233;';

  const htmlBody = `<div style="${wrapperStyle}">${innerBody}</div>`;

  return {
    htmlBody,
    textBody,
    inlineFiles,
    usedVertical,
  };
}

/** Build initial editor blocks for reply / reply-all / forward (empty first paragraph + divider + quote). */
export function buildQuoteBlocks(
  mode: 'reply' | 'replyAll' | 'forward',
  msg: CachedMessage,
  body: CachedMessageBody | null,
): EditorBlockNode[] {
  const dateStr = msg.date ? new Date(msg.date).toLocaleString() : '';
  const headerLine =
    mode === 'forward'
      ? `---------- Forwarded ----------\nFrom: ${msg.from || msg.fromEmail || ''}\nDate: ${dateStr}\nSubject: ${msg.subject || ''}\nTo: ${msg.to.join(', ')}`
      : `On ${dateStr}, ${msg.from || msg.fromEmail || ''} wrote:`;

  let quotedText = (body?.textBody || '').trim();
  if (!quotedText && body?.htmlBody) {
    quotedText = htmlToPlain(body.htmlBody);
  }
  if (quotedText.length > 4000) {
    quotedText = `${quotedText.slice(0, 4000)}…`;
  }

  const combined = `${headerLine}\n\n${quotedText}`.trim();
  return [
    { type: 'paragraph', html: '<br>', text: '', children: [] },
    { type: 'divider', html: '', text: '', children: [] },
    {
      type: 'blockquote',
      html: escapeHtml(combined).replace(/\n/g, '<br>'),
      text: combined,
      children: [],
    },
  ];
}
