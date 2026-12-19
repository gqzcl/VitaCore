import { describe, expect, it } from 'vitest';
import {
  buildMasksSavePayload,
  cloneMasksConfig,
  createInitialLessonDrafts,
  DEFAULT_MASKS_CONFIG,
  normalizeMaskLessonsResponse,
  normalizeMasksConfig,
  validateMaskLessonApproval,
  validateMasksDraft,
} from './masks';

describe('masks validation and defaults', () => {
  it('provides vita, dafeiyu, and hakimi defaults with valid bindings', () => {
    expect(DEFAULT_MASKS_CONFIG.masks.map((m) => [m.id, m.name])).toEqual([
      ['vita', '薇塔'],
      ['dafeiyu', '大肥鱼'],
      ['hakimi', '哈基米'],
    ]);
    const check = validateMasksDraft(DEFAULT_MASKS_CONFIG, DEFAULT_MASKS_CONFIG);
    expect(check.valid).toBe(true);
    expect(check.errors).toEqual([]);
  });

  it('enforces id regex, immutability, name/style bounds, and binding references', () => {
    const saved = cloneMasksConfig(DEFAULT_MASKS_CONFIG);

    // Valid new mask addition
    const withNew = cloneMasksConfig(saved);
    withNew.masks.push({
      id: 'work_helper-1',
      name: '工作助手',
      style: '简洁客观的技术协作假面。',
      enabled: true,
      capture: false,
      dream: false,
    });
    withNew.bindings.aurabot = 'work_helper-1';
    expect(validateMasksDraft(withNew, saved).valid).toBe(true);

    // Invalid id formats
    for (const badId of ['a', '1abc', 'Upper', 'bad id', 'a'.repeat(33)]) {
      const bad = cloneMasksConfig(saved);
      bad.masks.push({
        id: badId,
        name: '测试',
        style: '有效风格',
        enabled: true,
        capture: false,
        dream: false,
      });
      expect(validateMasksDraft(bad, saved).valid).toBe(false);
    }

    // Cannot delete or rename persisted id
    const deleted = cloneMasksConfig(saved);
    deleted.masks = deleted.masks.filter((m) => m.id !== 'hakimi');
    deleted.bindings.hakimipara = 'dafeiyu';
    expect(validateMasksDraft(deleted, saved).valid).toBe(false);

    // Name 1..48 & style 1..2000 bounds
    const longName = cloneMasksConfig(saved);
    longName.masks[0].name = 'x'.repeat(49);
    expect(validateMasksDraft(longName, saved).valid).toBe(false);

    const newlineName = cloneMasksConfig(saved);
    newlineName.masks[0].name = '薇塔\n换行';
    expect(validateMasksDraft(newlineName, saved).valid).toBe(false);

    const emptyStyle = cloneMasksConfig(saved);
    emptyStyle.masks[0].style = '   ';
    expect(validateMasksDraft(emptyStyle, saved).valid).toBe(false);

    const longStyle = cloneMasksConfig(saved);
    longStyle.masks[0].style = 's'.repeat(2001);
    expect(validateMasksDraft(longStyle, saved).valid).toBe(false);

    // Bindings must point to existing mask id
    const badBinding = cloneMasksConfig(saved);
    badBinding.bindings.hakimipara = 'missing_mask';
    expect(validateMasksDraft(badBinding, saved).valid).toBe(false);
  });

  it('normalizes partial responses and trims payload cleanly', () => {
    const norm = normalizeMasksConfig({
      revision: 'rev-9',
      masks: [{ id: 'vita', name: '薇塔', style: '核心', enabled: true, capture: true, dream: false }],
      bindings: { aurabot: 'vita', hakimipara: 'vita' },
    });
    expect(norm.revision).toBe('rev-9');
    expect(norm.masks).toHaveLength(1);
    expect(normalizeMaskLessonsResponse({ items: undefined }).items).toEqual([]);

    const payload = buildMasksSavePayload({
      revision: 'rev-9',
      masks: [
        {
          id: ' vita ',
          name: ' 薇塔 ',
          style: ' 温柔从容 ',
          enabled: true,
          capture: false,
          dream: true,
        },
      ],
      bindings: { aurabot: ' vita ', hakimipara: ' vita ' },
    });
    expect(payload.masks[0]).toMatchObject({ id: 'vita', name: '薇塔', style: '温柔从容' });
    expect(payload.bindings).toEqual({ aurabot: 'vita', hakimipara: 'vita' });
  });
});

describe('mask dream lesson review rules', () => {
  it('never auto-fills private chat summary into lesson drafts', () => {
    const drafts = createInitialLessonDrafts([
      {
        id: '1',
        mask_id: 'vita',
        kind: 'preference',
        summary: '主人私聊说晚上十点后别发长消息',
        status: 'pending',
        lesson: '',
      },
      {
        id: '2',
        mask_id: 'vita',
        kind: 'preference',
        summary: '原文相同测试',
        status: 'pending',
        lesson: '原文相同测试',
      },
      {
        id: '3',
        mask_id: 'vita',
        kind: 'boundary',
        summary: '某次私聊细节',
        status: 'approved',
        lesson: '夜间沟通尽量精简条目，先给结论再补充说明。',
      },
    ]);
    expect(drafts['1']).toBe('');
    expect(drafts['2']).toBe('');
    expect(drafts['3']).toBe('夜间沟通尽量精简条目，先给结论再补充说明。');
  });

  it('validates 10..500 chars and forbids copying original summary for approval', () => {
    const summary = '私聊中提到周五晚上八点之后不希望收到长篇分析报告。';
    expect(validateMaskLessonApproval('太短了', summary)).not.toBeNull();
    expect(validateMaskLessonApproval('x'.repeat(501), summary)).not.toBeNull();
    expect(validateMaskLessonApproval(summary, summary)).not.toBeNull();
    expect(
      validateMaskLessonApproval('晚间对话保持简明扼要，优先输出核心结论而非长篇展开。', summary)
    ).toBeNull();
  });
});
