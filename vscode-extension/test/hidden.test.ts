import { describe, expect, it } from 'vitest';
import {
  ARCHIVED_STATUS,
  defaultHiddenStatuses,
  shownDocs,
  showsArchived,
  statusChoices,
  typeChoices,
} from '../src/model/hidden';
import { config, doc, ids } from './helpers';

const statuses = config.story.statuses;
const types = config.story.types;

describe('hidden statuses and types', () => {
  it('a view that has chosen nothing hides Archived, unless the setting shows it', () => {
    expect(defaultHiddenStatuses(false)).toEqual([ARCHIVED_STATUS]);
    expect(defaultHiddenStatuses(true)).toEqual([]);
  });

  it('archived documents are listed only while Archived is not hidden', () => {
    expect(showsArchived({ hiddenStatuses: ['complete'] })).toBe(true);
    expect(showsArchived({ hiddenStatuses: ['complete', 'archived'] })).toBe(false);
  });

  it('shownDocs leaves out the documents of a hidden status and keeps the order of the rest', () => {
    const docs = [doc({ status: 'complete' }), doc({ status: 'pending' }), doc({ status: 'rejected' }), doc({ status: 'ready' })];
    expect(ids(shownDocs(docs, { hiddenStatuses: ['complete', 'rejected'], hiddenTypes: [] }))).toEqual([docs[1]!.id, docs[3]!.id]);
    expect(shownDocs(docs, { hiddenStatuses: [], hiddenTypes: [] })).toEqual(docs);
  });

  it('shownDocs leaves out the documents of a hidden type, and those whose status or type is hidden', () => {
    const docs = [
      doc({ id: '0001-a', status: 'pending', type: 'chor' }),
      doc({ id: '0002-b', status: 'pending', type: 'feat' }),
      doc({ id: '0003-c', status: 'complete', type: 'feat' }),
      doc({ id: '0004-d', status: 'complete', type: 'chor' }),
    ];
    expect(ids(shownDocs(docs, { hiddenStatuses: [], hiddenTypes: ['chor'] }))).toEqual(['0002-b', '0003-c']);
    expect(ids(shownDocs(docs, { hiddenStatuses: ['complete'], hiddenTypes: ['chor'] }))).toEqual(['0002-b']);
    // A status and a type of the same name are not each other.
    expect(ids(shownDocs(docs, { hiddenStatuses: ['feat'], hiddenTypes: ['pending'] }))).toHaveLength(4);
  });

  it('the menu offers the configured statuses in configured order, the hidden ones marked', () => {
    const choices = statusChoices(statuses, [], ['complete', 'archived']);
    expect(choices.map((c) => c.label)).toEqual([
      'Pending',
      'Validated',
      'Ready',
      'In Progress',
      'Complete',
      'Blocked',
      'Rejected',
      'Archived',
    ]);
    expect(choices.filter((c) => c.hidden).map((c) => c.name)).toEqual(['complete', 'archived']);
  });

  it('a status only a document or the stored choice carries is offered after the configured ones', () => {
    const choices = statusChoices(statuses, [doc({ status: 'wip' }), doc({ status: '' }), doc({ status: 'wip' })], ['gone']);
    expect(choices.slice(statuses.length)).toEqual([
      { name: 'gone', label: 'gone', hidden: true },
      { name: 'wip', label: 'wip', hidden: false },
    ]);
  });

  it('Archived is offered even when the configuration does not name it', () => {
    const choices = statusChoices([{ name: 'open', label: 'Open' }], [], ['archived']);
    expect(choices).toEqual([
      { name: 'open', label: 'Open', hidden: false },
      { name: 'archived', label: 'Archived', hidden: true },
    ]);
  });

  it('the menu offers the configured types in configured order, then the ones only a document or the stored choice carries', () => {
    const choices = typeChoices(types, [doc({ type: 'spike' }), doc({ type: 'feat' }), doc({ type: '' })], ['chor', 'gone']);
    expect(choices.map((c) => c.label)).toEqual(['Bug', 'Feature', 'Improvement', 'Chore', 'Task', 'gone', 'spike']);
    expect(choices.filter((c) => c.hidden).map((c) => c.name)).toEqual(['chor', 'gone']);
    // No type is offered that nothing names: there is no Archived among types.
    expect(typeChoices([], [], [])).toEqual([]);
  });
});
