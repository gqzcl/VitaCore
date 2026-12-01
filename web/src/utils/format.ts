export function formatDateTime(value?: string | null): string {
  if (!value) return '—';
  const dt = new Date(value);
  if (Number.isNaN(dt.getTime())) return value;
  return dt.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function formatValidWindow(
  validFrom?: string,
  validTo?: string,
  validUpperInf?: boolean
): string {
  const start = formatDateTime(validFrom);
  if (validUpperInf || !validTo) {
    return `${start} → 至今（开放上界 NULL）`;
  }
  return `${start} → ${formatDateTime(validTo)}`;
}

export function safeJsonPretty(value: unknown): string {
  if (value === undefined || value === null || value === '') return '—';
  try {
    if (typeof value === 'string') {
      const parsed = JSON.parse(value);
      return JSON.stringify(parsed, null, 2);
    }
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

export const PERSONA_MODE_LABELS: Record<string, string> = {
  work_engineering: '工程研发 (work_engineering)',
  work_analysis: '工作分析 (work_analysis)',
  casual_chat: '日常对话 (casual_chat)',
  incognito: '隐身隔离 (incognito)',
};

export const SCOPE_OPTIONS = [
  'work',
  'project',
  'knowledge',
  'general',
  'personal_life',
];
export function formatNumber(value: unknown, digits = 2): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '—';
  return value.toFixed(digits);
}
