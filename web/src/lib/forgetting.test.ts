import { describe, expect, it } from 'vitest';
import { ARCHIVE_AT, DEPRIORITISE_AT, daysUntil, lifeState, retention, strengthDays } from './forgetting';

describe('forgetting model', () => {
  it('computes strengthDays with repetition, importance, arousal, and contradiction penalty', () => {
    const base = strengthDays({ recallCount: 0, importance: 0, arousal: 0, contradictions: 0 });
    expect(base).toBeCloseTo(7, 5);

    const reinforced = strengthDays({ recallCount: 3, importance: 0.8, arousal: 0.4, contradictions: 0 });
    expect(reinforced).toBeGreaterThan(base * 3);

    const contradicted = strengthDays({ recallCount: 3, importance: 0.8, arousal: 0.4, contradictions: 2 });
    expect(contradicted).toBeCloseTo(reinforced * 0.25, 5);
  });

  it('evaluates exponential retention and dual-threshold lifeState transitions', () => {
    const s = 10;
    expect(retention(0, s)).toBe(1);
    expect(retention(10, s)).toBeCloseTo(Math.exp(-1), 6);

    expect(lifeState(0.5, false)).toBe('active');
    expect(lifeState(DEPRIORITISE_AT - 0.01, false)).toBe('deprioritised');
    expect(lifeState(ARCHIVE_AT - 0.01, false)).toBe('archived');
    expect(lifeState(0.01, true)).toBe('pinned');
  });

  it('computes daysUntil consistent with retention()', () => {
    const s = 14;
    const dDep = daysUntil(DEPRIORITISE_AT, s);
    const dArc = daysUntil(ARCHIVE_AT, s);
    expect(retention(dDep, s)).toBeCloseTo(DEPRIORITISE_AT, 6);
    expect(retention(dArc, s)).toBeCloseTo(ARCHIVE_AT, 6);
  });
});
