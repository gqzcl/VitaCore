import { describe, expect, it } from 'vitest';
import { formatNumber } from './format';

describe('formatNumber', () => {
  it.each([undefined, null, NaN, Infinity, -Infinity, '0', {}])(
    'displays a placeholder for %s',
    (value) => expect(formatNumber(value)).toBe('—')
  );

  it('preserves zero and rounds finite values to the requested precision', () => {
    expect(formatNumber(0)).toBe('0.00');
    expect(formatNumber(1.23456)).toBe('1.23');
    expect(formatNumber(-1.23456, 3)).toBe('-1.235');
    expect(formatNumber(4.6, 0)).toBe('5');
  });
});
