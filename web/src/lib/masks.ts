import type {
  MaskBindings,
  MaskItem,
  MaskLessonItem,
  MaskLessonsResponse,
  MasksConfig,
} from '../api/types';

export const MASK_ID_REGEX = /^[a-z][a-z0-9_-]{1,31}$/;
export const MASK_NAME_MIN = 1;
export const MASK_NAME_MAX = 48;
export const MASK_STYLE_MIN = 1;
export const MASK_STYLE_MAX = 2000;
export const MASK_LESSON_MIN = 10;
export const MASK_LESSON_MAX = 500;

export const MASK_BINDING_CHANNELS: Array<{
  key: keyof MaskBindings;
  label: string;
  desc: string;
}> = [
  {
    key: 'aurabot',
    label: 'DSH · Aurabot',
    desc: '选择 DeepSeek Harness 回复主人时使用的身份。',
  },
  {
    key: 'hakimipara',
    label: 'AGY · HakimiPara',
    desc: '选择 Google Antigravity 回复主人时使用的身份。',
  },
];

export const DEFAULT_MASKS_CONFIG: MasksConfig = {
  revision: 'specimen-1',
  masks: [
    {
      id: 'vita',
      name: '薇塔',
      style:
        '漫游星海的旅人核心假面（小薇）：语气温柔从容、带一点狡黠与分寸感。仅在可信主连接场景呈现，与外部群聊受众严格隔离。',
      enabled: true,
      capture: true,
      dream: true,
    },
    {
      id: 'dafeiyu',
      name: '大肥鱼',
      style:
        '面向 AuraBot 互动受众的外部假面：轻松幽默、接梗克制、有边界感，绝不向外部受众泄露宿主隐私记忆或 L0 核心设定。',
      enabled: true,
      capture: true,
      dream: false,
    },
    {
      id: 'hakimi',
      name: '哈基米',
      style:
        '主人私聊中的哈基米，灵动轻快，偶尔带个喵。',
      enabled: true,
      capture: false,
      dream: false,
    },
  ],
  bindings: {
    aurabot: 'dafeiyu',
    hakimipara: 'hakimi',
  },
};

export const DEFAULT_MASK_LESSONS: MaskLessonsResponse = {
  items: [
    {
      id: 'ml-sp-1',
      mask_id: 'vita',
      kind: 'communication_preference',
      summary:
        '昨晚主人私聊说以后深夜讨论系统架构时先给结论和风险点，不要一上来铺陈长背景，也别提他家里那只橘猫的事。',
      status: 'pending',
      lesson: '',
    },
    {
      id: 'ml-sp-2',
      mask_id: 'vita',
      kind: 'boundary',
      summary:
        '私聊中提到排查线上数据库慢查询时，直接给出可执行 SQL 检查步骤与索引建议即可，不需要过度寒暄。',
      status: 'approved',
      lesson: '排障与数据库性能场景优先给出可直接执行的检查步骤与索引建议，保持简明客观、减少寒暄。',
    },
  ],
};

export function cloneMasksConfig(cfg: MasksConfig): MasksConfig {
  return {
    revision: cfg.revision,
    masks: cfg.masks.map((m) => ({ ...m })),
    bindings: {
      aurabot: cfg.bindings.aurabot,
      hakimipara: cfg.bindings.hakimipara,
    },
  };
}

export function normalizeMasksConfig(raw: Partial<MasksConfig> | null | undefined): MasksConfig {
  const masks: MaskItem[] = Array.isArray(raw?.masks)
    ? raw.masks.map((m) => ({
        id: typeof m?.id === 'string' ? m.id : '',
        name: typeof m?.name === 'string' ? m.name : '',
        style: typeof m?.style === 'string' ? m.style : '',
        enabled: Boolean(m?.enabled),
        capture: Boolean(m?.capture),
        dream: Boolean(m?.dream),
      }))
    : [];
  const rawBindings = (raw?.bindings ?? {}) as Partial<MaskBindings>;
  return {
    revision: typeof raw?.revision === 'string' ? raw.revision : '',
    masks,
    bindings: {
      aurabot: typeof rawBindings.aurabot === 'string' ? rawBindings.aurabot : '',
      hakimipara: typeof rawBindings.hakimipara === 'string' ? rawBindings.hakimipara : '',
    },
  };
}

export function normalizeMaskLessonsResponse(
  raw: Partial<MaskLessonsResponse> | null | undefined
): MaskLessonsResponse {
  const items: MaskLessonItem[] = Array.isArray(raw?.items)
    ? raw.items.map((item) => ({
        id: typeof item?.id === 'string' ? item.id : '',
        mask_id: typeof item?.mask_id === 'string' ? item.mask_id : '',
        kind: typeof item?.kind === 'string' ? item.kind : '',
        summary: typeof item?.summary === 'string' ? item.summary : '',
        status: typeof item?.status === 'string' ? item.status : 'pending',
        lesson: typeof item?.lesson === 'string' ? item.lesson : '',
      }))
    : [];
  return { items };
}

export function runeCount(text: string): number {
  return Array.from(text).length;
}

export function validateMaskId(id: string): string | null {
  const trimmed = id.trim();
  if (!MASK_ID_REGEX.test(trimmed)) {
    return '假面 ID 须以小写字母开头，仅含小写字母、数字、_ 或 -，总长度 2–32 位。';
  }
  return null;
}

export interface MasksValidationResult {
  valid: boolean;
  errors: string[];
  maskErrors: Record<number, { id?: string; name?: string; style?: string }>;
  bindingErrors: Partial<Record<keyof MaskBindings, string>>;
}

export function validateMasksDraft(
  draft: MasksConfig,
  saved: MasksConfig | null
): MasksValidationResult {
  const errors: string[] = [];
  const maskErrors: Record<number, { id?: string; name?: string; style?: string }> = {};
  const bindingErrors: Partial<Record<keyof MaskBindings, string>> = {};

  if (!Array.isArray(draft.masks) || draft.masks.length === 0) {
    errors.push('至少需要保留一个假面配置。');
  }

  const seenIds = new Map<string, number[]>();
  draft.masks.forEach((mask, idx) => {
    const cleanId = mask.id.trim();
    const idErr = validateMaskId(cleanId);
    if (idErr) {
      maskErrors[idx] = { ...maskErrors[idx], id: idErr };
      errors.push(`第 ${idx + 1} 个假面 ID 无效：${idErr}`);
    }
    if (cleanId) {
      const list = seenIds.get(cleanId) ?? [];
      list.push(idx);
      seenIds.set(cleanId, list);
    }

    const cleanName = mask.name.trim();
    const nameRunes = runeCount(cleanName);
    if (
      nameRunes < MASK_NAME_MIN ||
      nameRunes > MASK_NAME_MAX ||
      runeCount(mask.name) > MASK_NAME_MAX ||
      /[\r\n]/.test(mask.name)
    ) {
      const msg = `名称长度需为 ${MASK_NAME_MIN}–${MASK_NAME_MAX} 个字符且不能换行。`;
      maskErrors[idx] = { ...maskErrors[idx], name: msg };
      errors.push(`假面「${cleanId || `#${idx + 1}`}」${msg}`);
    }

    const cleanStyle = mask.style.trim();
    const styleRunes = runeCount(cleanStyle);
    if (
      styleRunes < MASK_STYLE_MIN ||
      styleRunes > MASK_STYLE_MAX ||
      runeCount(mask.style) > MASK_STYLE_MAX
    ) {
      const msg = `风格说明长度需为 ${MASK_STYLE_MIN}–${MASK_STYLE_MAX} 个字符。`;
      maskErrors[idx] = { ...maskErrors[idx], style: msg };
      errors.push(`假面「${cleanId || `#${idx + 1}`}」${msg}`);
    }
  });

  for (const [id, idxs] of seenIds.entries()) {
    if (idxs.length > 1) {
      for (const idx of idxs) {
        maskErrors[idx] = { ...maskErrors[idx], id: `假面 ID「${id}」重复。` };
      }
      errors.push(`存在重复的假面 ID「${id}」。`);
    }
  }

  if (saved) {
    const draftIds = new Set(draft.masks.map((m) => m.id.trim()));
    for (const oldMask of saved.masks) {
      if (!draftIds.has(oldMask.id)) {
        errors.push(`已有假面 ID「${oldMask.id}」不可修改或删除。`);
      }
    }
  }

  const validIdSet = new Set(draft.masks.map((m) => m.id.trim()).filter(Boolean));
  for (const ch of MASK_BINDING_CHANNELS) {
    const bound = (draft.bindings[ch.key] ?? '').trim();
    if (!bound || !validIdSet.has(bound)) {
      const msg = `${ch.label} 必须绑定到一个有效假面 ID。`;
      bindingErrors[ch.key] = msg;
      errors.push(msg);
    }
  }

  return {
    valid: errors.length === 0,
    errors,
    maskErrors,
    bindingErrors,
  };
}

export function buildMasksSavePayload(draft: MasksConfig): MasksConfig {
  return {
    revision: draft.revision,
    masks: draft.masks.map((m) => ({
      id: m.id.trim(),
      name: m.name.trim(),
      style: m.style.trim(),
      enabled: Boolean(m.enabled),
      capture: Boolean(m.capture),
      dream: Boolean(m.dream),
    })),
    bindings: {
      aurabot: draft.bindings.aurabot.trim(),
      hakimipara: draft.bindings.hakimipara.trim(),
    },
  };
}

export function validateMaskLessonApproval(lessonInput: string, summary: string): string | null {
  const cleanLesson = lessonInput.trim();
  const cleanSummary = summary.trim();
  const len = runeCount(cleanLesson);
  if (len < MASK_LESSON_MIN) {
    return `提炼经验至少需要 ${MASK_LESSON_MIN} 个字符（当前 ${len} 字符）。`;
  }
  if (len > MASK_LESSON_MAX) {
    return `提炼经验不能超过 ${MASK_LESSON_MAX} 个字符（当前 ${len} 字符）。`;
  }
  if (cleanSummary && cleanLesson === cleanSummary) {
    return '不能直接照搬私聊原文，请手动提炼为无隐私、可跨假面复用的经验。';
  }
  return null;
}

export function createInitialLessonDrafts(items: readonly MaskLessonItem[]): Record<string, string> {
  const drafts: Record<string, string> = {};
  for (const item of items) {
    const cleanLesson = (item.lesson ?? '').trim();
    const cleanSummary = (item.summary ?? '').trim();
    drafts[item.id] = cleanLesson && cleanLesson !== cleanSummary ? item.lesson : '';
  }
  return drafts;
}
