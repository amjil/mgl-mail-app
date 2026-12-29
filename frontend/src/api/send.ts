import { apiRequest, ApiError } from './client';

export type SendStatus = 'submitted' | 'failed' | 'unknown';

export interface SendResult {
  status: SendStatus;
  message_id?: string;
  saved_to_sent: boolean;
  sent_folder?: string;
  append_error?: string;
  error?: string;
}

export interface InlineUploadFile {
  cid: string;
  filename: string;
  blob: Blob;
}

export interface SendMailInput {
  from_name?: string;
  to: string[];
  cc?: string[];
  bcc?: string[];
  reply_to?: string;
  in_reply_to?: string;
  references?: string[];
  subject: string;
  text_body: string;
  html_body: string;
  inline_files?: InlineUploadFile[];
  attachments?: File[];
}

export async function sendMailApi(accountId: string, input: SendMailInput): Promise<SendResult> {
  const inlineFiles = input.inline_files ?? [];
  const attachments = input.attachments ?? [];

  const metadata = {
    from_name: input.from_name || undefined,
    to: input.to,
    cc: input.cc?.length ? input.cc : undefined,
    bcc: input.bcc?.length ? input.bcc : undefined,
    reply_to: input.reply_to || undefined,
    in_reply_to: input.in_reply_to || undefined,
    references: input.references?.length ? input.references : undefined,
    subject: input.subject,
    text_body: input.text_body,
    html_body: input.html_body,
    inline_cids: inlineFiles.length ? inlineFiles.map((f) => f.cid) : undefined,
  };

  let body: unknown = metadata;
  if (inlineFiles.length > 0 || attachments.length > 0) {
    const fd = new FormData();
    fd.append('metadata', JSON.stringify(metadata));
    for (const inf of inlineFiles) {
      fd.append('inline_files', inf.blob, inf.filename);
    }
    for (const att of attachments) {
      fd.append('attachments', att, att.name);
    }
    body = fd;
  }

  try {
    const res = await apiRequest<{ ok: boolean; result: SendResult }>(
      `/api/accounts/${encodeURIComponent(accountId)}/send`,
      { method: 'POST', body, timeoutMs: 95_000 },
    );
    return res.result;
  } catch (err) {
    if (err instanceof ApiError) {
      const payload = err.body as { result?: SendResult } | null;
      if (payload?.result?.status) {
        return payload.result;
      }
      // Network drop or 504: SMTP DATA may already have been accepted. Mark unknown and never auto-resend.
      if (err.network || err.status === 504) {
        return {
          status: 'unknown',
          saved_to_sent: false,
          error: err.message,
        };
      }
      return {
        status: 'failed',
        saved_to_sent: false,
        error: err.message,
      };
    }
    return {
      status: 'unknown',
      saved_to_sent: false,
      error: err instanceof Error ? err.message : 'Send error',
    };
  }
}
