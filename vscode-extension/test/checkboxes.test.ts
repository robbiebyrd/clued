import { describe, expect, it } from 'vitest';
import { scanCheckboxes } from '../src/preview/checkboxes';

// The same content as TestCheckboxesInOrder in mind-palace/markdown: the
// panel's indexes must be the ones mind-palace set-checkbox uses.
const doc = '# T\n\n## Steps\n\n- [ ] **Step 1: A**\n  * [x] B\n+ [~] C\n\n```\n- [ ] fenced\n```\n\n1. [ ] D\n\n## Acceptance Criteria\n\n- [ ] VERIFY: go test ./...\n';

describe('scanCheckboxes', () => {
  it('scanCheckboxes matches the Go scan', () => {
    expect(scanCheckboxes(doc)).toEqual([
      { index: 1, line: 4, state: 'open', text: '**Step 1: A**' },
      { index: 2, line: 5, state: 'done', text: 'B' },
      { index: 3, line: 6, state: 'not_applicable', text: 'C' },
      { index: 4, line: 16, state: 'open', text: 'VERIFY: go test ./...' },
    ]);
  });

  it('CRLF content gives the same texts', () => {
    expect(scanCheckboxes(doc.replace(/\n/g, '\r\n')).map((c) => c.text)).toEqual(['**Step 1: A**', 'B', 'C', 'VERIFY: go test ./...']);
  });

  it('a line separator inside a text is part of the text, as in Go', () => {
    expect(scanCheckboxes('- [ ] a\u2028b\n- [ ] c\n').map((c) => [c.index, c.text])).toEqual([
      [1, 'a\u2028b'],
      [2, 'c'],
    ]);
  });

  it('a longer fence is closed only by a fence as long, without an info string', () => {
    const s = '````md\n```\n- [ ] inside\n```js\n````\n- [ ] after\n~~~\n- [ ] tilde\n~~~\n';
    expect(scanCheckboxes(s)).toEqual([{ index: 1, line: 5, state: 'open', text: 'after' }]);
  });
});
