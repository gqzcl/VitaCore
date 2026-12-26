import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import raw from '../../testdata/resume.json?raw';
import type { RecallPacket } from '../api/types';
import { Observations } from './MemoryEvidence';

const { full } = JSON.parse(raw) as { full: RecallPacket };
const timeline = full.observations![0];

it('renders replayed evidence as an expandable timeline and skips absent facets', () => {
  const html = renderToStaticMarkup(<Observations items={[timeline]} sources={full.explicit_facts} />);
  for (const text of ['<details', '相同工单', '置信度', '定位测试通过', '待部署后验证窄屏', '定位证据 6']) expect(html).toContain(text);
  expect(html.match(/data-facet="经过"/g)).toHaveLength(3);
  expect(html).not.toContain('旧方案');
  const partial = { ...timeline, topic: '长标题'.repeat(50), steps: timeline.steps!.slice(-2) };
  const view = renderToStaticMarkup(<Observations items={[partial]} />);
  expect(view).toContain(partial.topic);
  expect(view).not.toContain('data-facet="背景"');
  expect(view).toContain('来源记录');
});

it('hides empty groups and stale references', () => {
  for (const steps of [[], [{ ...timeline.steps![0], text: '  ' }]]) {
    expect(renderToStaticMarkup(<Observations items={[{ ...timeline, steps }]} />)).toBe('');
  }
  expect(renderToStaticMarkup(<Observations items={[timeline]} sources={full.explicit_facts.slice(1)} />)).toBe('');
});
