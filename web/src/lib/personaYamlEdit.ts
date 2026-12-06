import { parseYamlDoc } from './yamlLite';

export function findYamlKeyOffset(yaml: string, key: string): { start: number; end: number } | null {
  const escaped = key.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const lines = yaml.split(/\r?\n/);
  let offset = 0;
  // Prefer top-level match first, then indented key match
  const patterns = [
    new RegExp(`^${escaped}\\s*:`),
    new RegExp(`^\\s+${escaped}\\s*:`),
  ];
  for (const re of patterns) {
    offset = 0;
    for (const line of lines) {
      if (re.test(line)) {
        return { start: offset, end: offset + line.length };
      }
      offset += line.length + 1;
    }
  }
  return null;
}

export function upsertTopLevelScalar(yaml: string, key: string, value: string): string {
  const lines = yaml.split(/\r?\n/);
  const escaped = key.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const re = new RegExp(`^${escaped}\\s*:`);
  const formatted = `${key}: ${JSON.stringify(value)}`;
  const idx = lines.findIndex((l) => re.test(l));
  if (idx >= 0) {
    lines[idx] = formatted;
    return lines.join('\n');
  }
  const insertAt = lines.findIndex((l) => l.trim() && !l.startsWith('#') && !l.startsWith('schema_version:'));
  if (insertAt >= 0) {
    lines.splice(insertAt, 0, formatted);
    return lines.join('\n');
  }
  lines.push(formatted);
  return lines.join('\n');
}

export function upsertBlockScalar(yaml: string, blockKey: string, fieldKey: string, value: string): string {
  const lines = yaml.split(/\r?\n/);
  const blockRe = new RegExp(`^${blockKey.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*:\\s*(?:#.*)?$`);
  const fieldRe = new RegExp(`^(\\s+)${fieldKey.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*:`);

  const blockStart = lines.findIndex((l) => blockRe.test(l));
  if (blockStart < 0) {
    const trimmed = yaml.replace(/\s+$/, '');
    return `${trimmed}\n\n${blockKey}:\n  ${fieldKey}: ${JSON.stringify(value)}\n`;
  }

  let blockEnd = lines.length;
  let indent = '  ';
  for (let i = blockStart + 1; i < lines.length; i++) {
    const line = lines[i];
    if (!line.trim() || /^\s*#/.test(line)) continue;
    const lead = line.length - line.trimStart().length;
    if (lead === 0) {
      blockEnd = i;
      break;
    }
    if (indent === '  ') {
      indent = line.slice(0, lead);
    }
  }

  for (let i = blockStart + 1; i < blockEnd; i++) {
    const m = fieldRe.exec(lines[i]);
    if (m) {
      lines[i] = `${m[1]}${fieldKey}: ${JSON.stringify(value)}`;
      return lines.join('\n');
    }
  }

  let insertIdx = blockEnd;
  while (insertIdx > blockStart + 1 && !lines[insertIdx - 1].trim()) {
    insertIdx--;
  }
  lines.splice(insertIdx, 0, `${indent}${fieldKey}: ${JSON.stringify(value)}`);
  return lines.join('\n');
}

export function replaceBannedSlopBlock(yaml: string, zh: string[], en: string[]): string {
  const lines = yaml.split(/\r?\n/);
  const voiceIdx = lines.findIndex((l) => /^voice_dna\s*:\s*(?:#.*)?$/.test(l));
  const buildBlock = (baseIndent: string) => {
    const out = [`${baseIndent}banned_slop_lexicon:`];
    out.push(`${baseIndent}  zh:${zh.length === 0 ? ' []' : ''}`);
    for (const item of zh) out.push(`${baseIndent}    - ${JSON.stringify(item)}`);
    out.push(`${baseIndent}  en:${en.length === 0 ? ' []' : ''}`);
    for (const item of en) out.push(`${baseIndent}    - ${JSON.stringify(item)}`);
    return out;
  };

  if (voiceIdx < 0) {
    const trimmed = yaml.replace(/\s+$/, '');
    return `${trimmed}\n\nvoice_dna:\n${buildBlock('  ').join('\n')}\n`;
  }

  let voiceEnd = lines.length;
  for (let i = voiceIdx + 1; i < lines.length; i++) {
    const l = lines[i];
    if (!l.trim() || /^\s*#/.test(l)) continue;
    if (l.length - l.trimStart().length === 0) {
      voiceEnd = i;
      break;
    }
  }

  let slopStart = -1;
  let slopIndent = '  ';
  for (let i = voiceIdx + 1; i < voiceEnd; i++) {
    const m = /^(\s+)banned_slop_lexicon\s*:/.exec(lines[i]);
    if (m) {
      slopStart = i;
      slopIndent = m[1];
      break;
    }
  }

  if (slopStart >= 0) {
    const slopIndentLen = slopIndent.length;
    let slopEnd = voiceEnd;
    for (let i = slopStart + 1; i < voiceEnd; i++) {
      const l = lines[i];
      if (!l.trim() || /^\s*#/.test(l)) continue;
      if (l.length - l.trimStart().length <= slopIndentLen) {
        slopEnd = i;
        break;
      }
    }
    lines.splice(slopStart, slopEnd - slopStart, ...buildBlock(slopIndent));
    return lines.join('\n');
  }

  let insertIdx = voiceEnd;
  while (insertIdx > voiceIdx + 1 && !lines[insertIdx - 1].trim()) {
    insertIdx--;
  }
  lines.splice(insertIdx, 0, ...buildBlock('  '));
  return lines.join('\n');
}

export interface AnchorFormItem {
  id: string;
  mode_tag: string;
  topic_tags: string[];
  is_static_prefix: boolean;
  is_a_anchor_pair: boolean;
  user_utterance: string;
  assistant_exemplar: string;
  rationale: string;
  extras: Record<string, unknown>;
}

export interface ParsedAnchorsForm {
  schemaVersion: string;
  anchors: AnchorFormItem[];
}

export function parseAnchorsYaml(yamlText: string): ParsedAnchorsForm {
  const doc = parseYamlDoc(yamlText);
  const schemaVersion = typeof doc.schema_version === 'string' && doc.schema_version ? doc.schema_version : '1.0';
  const rawList = Array.isArray(doc.anchors) ? doc.anchors : [];
  const anchors: AnchorFormItem[] = rawList
    .filter((item): item is Record<string, unknown> => Boolean(item && typeof item === 'object'))
    .map((cfg) => {
      const extras: Record<string, unknown> = {};
      for (const [k, v] of Object.entries(cfg)) {
        if (
          ![
            'id',
            'mode_tag',
            'topic_tags',
            'is_static_prefix',
            'is_a_anchor_pair',
            'user_utterance',
            'assistant_exemplar',
            'rationale',
          ].includes(k)
        ) {
          extras[k] = v;
        }
      }
      return {
        id: String(cfg.id ?? ''),
        mode_tag: String(cfg.mode_tag ?? 'casual_chat'),
        topic_tags: Array.isArray(cfg.topic_tags) ? cfg.topic_tags.map(String).filter(Boolean) : [],
        is_static_prefix: Boolean(cfg.is_static_prefix),
        is_a_anchor_pair: Boolean(cfg.is_a_anchor_pair),
        user_utterance: String(cfg.user_utterance ?? ''),
        assistant_exemplar: String(cfg.assistant_exemplar ?? ''),
        rationale: String(cfg.rationale ?? ''),
        extras,
      };
    });
  return { schemaVersion, anchors };
}

function serializeYamlValue(v: unknown, indent = ''): string {
  if (Array.isArray(v)) {
    return `[${v.map((x) => serializeYamlValue(x, indent)).join(', ')}]`;
  }
  if (v && typeof v === 'object') {
    const entries = Object.entries(v as Record<string, unknown>);
    if (entries.length === 0) return '{}';
    return (
      '\n' +
      entries.map(([k, val]) => `${indent}  ${k}: ${serializeYamlValue(val, indent + '  ')}`).join('\n')
    );
  }
  return JSON.stringify(v);
}

export function serializeAnchorsYaml(form: ParsedAnchorsForm): string {
  const lines = [`schema_version: ${JSON.stringify(form.schemaVersion || '1.0')}`];
  if (form.anchors.length === 0) {
    lines.push('anchors: []');
    return lines.join('\n') + '\n';
  }
  lines.push('anchors:');
  for (const a of form.anchors) {
    lines.push(`  - id: ${JSON.stringify(a.id.trim() || 'anchor-custom')}`);
    lines.push(`    mode_tag: ${JSON.stringify(a.mode_tag.trim() || 'casual_chat')}`);
    if (a.topic_tags.length > 0) {
      lines.push(`    topic_tags: [${a.topic_tags.map((t) => JSON.stringify(t)).join(', ')}]`);
    }
    lines.push(`    is_static_prefix: ${a.is_static_prefix}`);
    lines.push(`    is_a_anchor_pair: ${a.is_a_anchor_pair}`);
    lines.push(`    user_utterance: ${JSON.stringify(a.user_utterance)}`);
    lines.push(`    assistant_exemplar: ${JSON.stringify(a.assistant_exemplar)}`);
    if (a.rationale.trim()) {
      lines.push(`    rationale: ${JSON.stringify(a.rationale.trim())}`);
    }
    for (const [k, v] of Object.entries(a.extras)) {
      lines.push(`    ${k}: ${serializeYamlValue(v, '    ')}`);
    }
    lines.push('');
  }
  return lines.join('\n');
}

export interface PatchFormItem {
  model_family: string;
  model_pattern: string;
  api_wire_format: string;
  prompt_syntax: string;
  calibration_rules: string[];
  extras: Record<string, unknown>;
}

export interface ParsedPatchesForm {
  schemaVersion: string;
  patches: PatchFormItem[];
}

export function parsePatchesYaml(yamlText: string): ParsedPatchesForm {
  const doc = parseYamlDoc(yamlText);
  const schemaVersion = typeof doc.schema_version === 'string' && doc.schema_version ? doc.schema_version : '1.0';
  const rawList = Array.isArray(doc.patches) ? doc.patches : [];
  const patches: PatchFormItem[] = rawList
    .filter((item): item is Record<string, unknown> => Boolean(item && typeof item === 'object'))
    .map((cfg) => {
      const extras: Record<string, unknown> = {};
      for (const [k, v] of Object.entries(cfg)) {
        if (!['model_family', 'model_pattern', 'api_wire_format', 'prompt_syntax', 'calibration_rules'].includes(k)) {
          extras[k] = v;
        }
      }
      return {
        model_family: String(cfg.model_family ?? ''),
        model_pattern: String(cfg.model_pattern ?? ''),
        api_wire_format: String(cfg.api_wire_format ?? 'openai_chat'),
        prompt_syntax: String(cfg.prompt_syntax ?? 'markdown_plain'),
        calibration_rules: Array.isArray(cfg.calibration_rules)
          ? cfg.calibration_rules.map(String).filter(Boolean)
          : [],
        extras,
      };
    });
  return { schemaVersion, patches };
}

export function serializePatchesYaml(form: ParsedPatchesForm): string {
  const lines = [`schema_version: ${JSON.stringify(form.schemaVersion || '1.0')}`];
  if (form.patches.length === 0) {
    lines.push('patches: []');
    return lines.join('\n') + '\n';
  }
  lines.push('patches:');
  for (const p of form.patches) {
    lines.push(`  - model_family: ${JSON.stringify(p.model_family.trim() || 'custom')}`);
    lines.push(`    model_pattern: ${JSON.stringify(p.model_pattern.trim() || '*')}`);
    lines.push(`    api_wire_format: ${JSON.stringify(p.api_wire_format.trim() || 'openai_chat')}`);
    lines.push(`    prompt_syntax: ${JSON.stringify(p.prompt_syntax.trim() || 'markdown_plain')}`);
    for (const [k, v] of Object.entries(p.extras)) {
      lines.push(`    ${k}: ${serializeYamlValue(v, '    ')}`);
    }
    if (p.calibration_rules.length === 0) {
      lines.push('    calibration_rules: []');
    } else {
      lines.push('    calibration_rules:');
      for (const rule of p.calibration_rules) {
        lines.push(`      - ${JSON.stringify(rule)}`);
      }
    }
    lines.push('');
  }
  return lines.join('\n');
}
