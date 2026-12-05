import type { KBFieldSchema } from '../api/types';

export function isKBObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

export function readKBMetadata(text: string): Record<string, unknown> {
  const value: unknown = JSON.parse(text.trim() || '{}');
  if (!isKBObject(value)) throw new Error('扩展元数据必须是 JSON 对象。');
  return value;
}

export function readKBFieldSchema(text: string): KBFieldSchema[] {
  const value: unknown = JSON.parse(text.trim() || '[]');
  if (!Array.isArray(value)) throw new Error('分类字段模板必须是 JSON 数组。');
  const keys = new Set<string>();
  return value.map((field: unknown, index) => {
    if (!isKBObject(field)) throw new Error(`第 ${index + 1} 个字段必须是 JSON 对象。`);
    const { key, label, type, options, required, placeholder } = field;
    if (typeof key !== 'string' || !key.trim() || typeof label !== 'string' || !label.trim()) {
      throw new Error(`第 ${index + 1} 个字段需要 key 和 label。`);
    }
    if (keys.has(key.trim())) throw new Error(`字段键 ${key} 重复。`);
    if (type !== 'text' && type !== 'enum' && type !== 'url' && type !== 'date' && type !== 'number') {
      throw new Error(`字段 ${key} 的 type 应为 text、enum、url、date 或 number。`);
    }
    const validOptions = Array.isArray(options) && options.every((option) => typeof option === 'string' && option.trim());
    if ((options !== undefined && !validOptions) || (type === 'enum' && (!validOptions || !options.length))) {
      throw new Error(`字段 ${key} 的 options 需使用非空字符串列表。`);
    }
    if (required !== undefined && typeof required !== 'boolean') throw new Error(`字段 ${key} 的 required 需使用布尔值。`);
    if (placeholder !== undefined && typeof placeholder !== 'string') throw new Error(`字段 ${key} 的 placeholder 需使用字符串。`);
    keys.add(key.trim());
    return { key: key.trim(), label: label.trim(), type, options: validOptions ? options : undefined, required, placeholder };
  });
}
