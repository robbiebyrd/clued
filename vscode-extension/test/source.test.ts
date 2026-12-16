import { describe, expect, it } from 'vitest';
import { stripFrontMatter } from '../src/preview/source';

describe('stripFrontMatter', () => {
  it('drops the YAML block and the blank lines after it', () => {
    expect(stripFrontMatter('---\nid: a\ntitle: T\n---\n\n# T\n\nBody')).toBe('# T\n\nBody');
    expect(stripFrontMatter('---\r\nid: a\r\n---\r\n\r\n# T\r\n')).toBe('# T\r\n');
  });

  it('leaves a file without front matter alone', () => {
    expect(stripFrontMatter('# T\n\nBody')).toBe('# T\n\nBody');
  });

  it('leaves an unclosed block alone, and a later --- rule in the body', () => {
    expect(stripFrontMatter('---\nid: a\n# T')).toBe('---\nid: a\n# T');
    expect(stripFrontMatter('---\na: 1\n---\nx\n\n---\n\ny')).toBe('x\n\n---\n\ny');
  });
});
