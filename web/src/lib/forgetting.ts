// 加权艾宾浩斯遗忘模型，参数与 docs/ARCHITECTURE.md §2.1 保持一致。
export const S0 = 7;
export const ALPHA = 1.5;
export const BETA = 2.5;
export const GAMMA = 1.0;
export const DEPRIORITISE_AT = 0.25;
export const ARCHIVE_AT = 0.08;

export interface StrengthInput {
  recallCount: number;
  importance: number; // 0..1
  arousal: number; // 0..1
  contradictions: number;
}

export function strengthDays(i: StrengthInput): number {
  return (
    S0 *
    (1 + ALPHA * Math.log(1 + i.recallCount) + BETA * i.importance + GAMMA * i.arousal) *
    Math.pow(0.5, i.contradictions)
  );
}

export function retention(ageDays: number, s: number): number {
  return Math.exp(-Math.max(0, ageDays) / s);
}

export type LifeState = 'active' | 'deprioritised' | 'archived' | 'pinned';

export function lifeState(r: number, pinned: boolean): LifeState {
  if (pinned) return 'pinned';
  if (r < ARCHIVE_AT) return 'archived';
  if (r < DEPRIORITISE_AT) return 'deprioritised';
  return 'active';
}

export const LIFE_LABEL: Record<LifeState, string> = {
  active: '鲜活',
  deprioritised: '退潮',
  archived: '沉底',
  pinned: '钉住',
};

/** 留存度跌破阈值所需的天数。 */
export function daysUntil(threshold: number, s: number): number {
  return -Math.log(threshold) * s;
}
