import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import type { MemoryItem, RecallPacket } from '../api/types';
import { memoryLabel, RecallContext, renderTail } from './RecallRoom';

it('links only visible evidence and surfaces dossier versions', () => {
  const packet = {
    explicit_facts: [{ id: 'a' }, { id: 'b' }],
    practice_links: [
      { from: 'a', relation: 'derived_from', to: 'b' },
      { from: 'hidden', relation: 'corrects', to: 'b' },
    ],
    archives: [{ record_code: 'NOTE-1', title: '部署记录', scope_domain: 'project', version: 3 }],
  } as unknown as RecallPacket;
  const html = renderToStaticMarkup(<RecallContext packet={packet} />);
  for (const text of ['定位证据 1', '提炼自', '定位证据 2', 'NOTE-1', '部署记录', 'v3']) expect(html).toContain(text);
  expect(html).not.toMatch(/hidden|修正/);
});

it('distinguishes superseded lessons and tentative impressions', () => {
  const lesson = { kind: 'episode', is_lesson: true } as MemoryItem;
  expect(memoryLabel(lesson)).toBe('经验');
  expect(memoryLabel({ ...lesson, has_correction: true })).toContain('已有修正');
  expect(memoryLabel({ kind: 'impression' } as MemoryItem)).toContain('待核实');
});

it('omits stale evidence and dependent observations from the preview', () => {
  const tail = renderTail({
    explicit_facts: [{ id: 'old', has_correction: true, content: '旧方法' }],
    observations: [{ evidence_ids: ['old'], summary: '过期观察' }],
    subconscious_hints: [], graveyard_warnings: [], pinned_mental_models: ['<手册>'],
  } as unknown as RecallPacket);
  expect(tail).not.toMatch(/旧方法|过期观察|explicit_facts/);
  expect(tail).toContain('&lt;手册&gt;');
});

import { focusEvidence, Citations } from '../components/MemoryEvidence';
import { vi } from 'vitest';

it('rechecks the current filter and DOM on every evidence jump', () => {
  const target = { isConnected: true, focus: vi.fn(), scrollIntoView: vi.fn() };
  const root = { getElementById: vi.fn(() => target as unknown as HTMLElement) };
  const sources = [{ id: 'a' }];
  expect(focusEvidence('a', sources, root)).toBe(true);
  expect(focusEvidence('a', sources, root)).toBe(true);
  expect(target.scrollIntoView).toHaveBeenCalledTimes(2);
  expect(focusEvidence('a', [], root)).toBe(false);
  target.isConnected = false;
  expect(focusEvidence('a', sources, root)).toBe(false);
  expect(focusEvidence('a', sources, { getElementById: () => null })).toBe(false);
  expect(target.focus).toHaveBeenCalledTimes(2);
  const html = renderToStaticMarkup(<Citations ids={['a', 'a', 'b']} sources={sources} />);
  expect(html.match(/定位证据/g)).toHaveLength(1);
  expect(html).toContain('依据不在当前结果中');
});
