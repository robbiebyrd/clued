/**
 * The Markdown body of a plan or story file: the text after its YAML front
 * matter, without the blank lines that follow it. A file without a closed
 * front matter block is returned as it is.
 */
export function stripFrontMatter(text: string): string {
  const m = /^---\r?\n[\s\S]*?\r?\n---[ \t]*(?:\r?\n|$)/.exec(text);
  return m ? text.slice(m[0].length).replace(/^(?:[ \t]*\r?\n)+/, '') : text;
}
