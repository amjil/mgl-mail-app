const SKIP_MGL_MARKS = /[\u180B-\u180E\u200B-\u200D\uFEFF]/gu;

/** Normalize Traditional Mongolian and Latin text (ignore FVS/MVS/ZWSP, lowercase Latin). */
export function foldText(input: string | undefined | null): string {
  return String(input ?? '')
    .replace(SKIP_MGL_MARKS, '')
    .toLowerCase()
    .trim();
}

export function containsMongolian(input: string | undefined | null): boolean {
  return /[\u1800-\u18AF]/.test(String(input ?? ''));
}

export function matchesQuery(haystacks: Array<string | undefined | null>, rawQuery: string): boolean {
  const q = foldText(rawQuery);
  if (!q) return true;
  const tokens = q.split(/\s+/).filter(Boolean);
  if (!tokens.length) return true;
  const combined = haystacks.map((s) => foldText(s)).join('\n');
  return tokens.every((tok) => combined.includes(tok));
}
