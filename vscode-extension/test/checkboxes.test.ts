import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { scanCheckboxes, type CheckboxLine } from '../src/preview/checkboxes';

// The cases mind-palace's markdown package runs too (TestCheckboxesSharedFixture):
// the panel's indexes must be the ones mind-palace set-checkbox uses.
const fixture = join(__dirname, '..', '..', 'mind-palace', 'markdown', 'testdata', 'checkboxes.json');
const cases = JSON.parse(readFileSync(fixture, 'utf8')) as { name: string; content: string; want: CheckboxLine[] }[];

describe('scanCheckboxes', () => {
  it('the shared fixture has its cases', () => {
    expect(cases.length).toBeGreaterThanOrEqual(10);
  });

  for (const c of cases) {
    it(`matches the Go scan: ${c.name}`, () => {
      expect(scanCheckboxes(c.content)).toEqual(c.want);
    });
  }
});
