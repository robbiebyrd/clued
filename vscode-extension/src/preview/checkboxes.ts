// The checkboxes of a document's Markdown, numbered the way mind-palace
// numbers them (markdown.Checkboxes): `mind-palace <kind> set-checkbox <id> <index>`
// takes the index this scan gives, so the two must agree line for line.

export type CheckboxState = 'open' | 'done' | 'not_applicable';

export interface CheckboxLine {
  /** 1-based, in document order. */
  index: number;
  /** 0-based line of the Markdown. */
  line: number;
  state: CheckboxState;
  /** What follows the marker, trimmed. */
  text: string;
}

// Go's `^(\s*[-*+]\s+)\[([ xX~])\](\s+)(.*)$`; RE2's \s is [\t\n\f\r ], and
// its `.` takes every character but \n, where JavaScript's stops at \r,
// U+2028 and U+2029: `[^]` keeps them in the text as Go does.
const item = /^([\t\f\r ]*[-*+][\t\f\r ]+)\[([ xX~])\]([\t\f\r ]+)([^]*)$/;
const fence = /^ {0,3}(`{3,}|~{3,})([^]*)$/;

const stateOf = (mark: string): CheckboxState => (mark === 'x' || mark === 'X' ? 'done' : mark === '~' ? 'not_applicable' : 'open');

/** Every `- [ ]`, `- [x]` and `- [~]` line outside fenced code blocks. */
export function scanCheckboxes(markdown: string): CheckboxLine[] {
  const out: CheckboxLine[] = [];
  let fenceChar = '';
  let fenceLen = 0;
  markdown.split('\n').forEach((raw, line) => {
    // JavaScript's `.` stops at \r where Go's does not; the text is trimmed either way.
    const text = raw.endsWith('\r') ? raw.slice(0, -1) : raw;
    const f = fence.exec(text);
    if (fenceLen === 0) {
      if (f) {
        fenceChar = f[1]![0]!;
        fenceLen = f[1]!.length;
        return;
      }
    } else {
      if (f && f[1]![0] === fenceChar && f[1]!.length >= fenceLen && f[2]!.trim() === '') fenceLen = 0;
      return;
    }
    const m = item.exec(text);
    if (m) out.push({ index: out.length + 1, line, state: stateOf(m[2]!), text: m[4]!.trim() });
  });
  return out;
}
