import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { PersonaEditTarget, VitaCtx } from '../App';
import type { ImmutableRuleView, PersonaRepoState } from '../api/types';
import { PERSONA_PRESETS, type PersonaPreset } from '../data/personaPresets';
import {
  findYamlKeyOffset,
  parseAnchorsYaml,
  parsePatchesYaml,
  replaceBannedSlopBlock,
  serializeAnchorsYaml,
  serializePatchesYaml,
  upsertBlockScalar,
  upsertTopLevelScalar,
  type ParsedAnchorsForm,
  type ParsedPatchesForm,
} from '../lib/personaYamlEdit';
import { parseYamlDoc, unquoteYaml } from '../lib/yamlLite';
import { ConfirmDialog } from './ConfirmDialog';

function parseRulesYaml(yamlText: string): {
  schemaVersion: string;
  ownerOnly: boolean;
  rules: ImmutableRuleView[];
  parseWarning: string;
} {
  const schemaMatch = /^schema_version:\s*(.+)$/m.exec(yamlText);
  const ownerMatch = /^owner_only:\s*(true|false)\s*$/m.exec(yamlText);
  const schemaVersion = schemaMatch ? unquoteYaml(schemaMatch[1]) : '1.0';
  const ownerOnly = ownerMatch ? ownerMatch[1] === 'true' : true;

  const lines = yamlText.split(/\r?\n/);
  const rules: ImmutableRuleView[] = [];
  let current: ImmutableRuleView | null = null;
  let activeField: 'title' | 'statement' | null = null;

  for (const line of lines) {
    const itemStart = /^\s*-\s+id:\s*(.*)$/.exec(line);
    if (itemStart) {
      if (current) rules.push(current);
      current = { id: unquoteYaml(itemStart[1]), title: '', statement: '' };
      activeField = null;
      continue;
    }
    if (!current) continue;

    const titleMatch = /^\s+title:\s*(.*)$/.exec(line);
    if (titleMatch) {
      const val = titleMatch[1].trim();
      current.title = val === '|-' || val === '|' || val === '>' ? '' : unquoteYaml(val);
      activeField = val === '|-' || val === '|' || val === '>' ? 'title' : null;
      continue;
    }

    const stmtMatch = /^\s+statement:\s*(.*)$/.exec(line);
    if (stmtMatch) {
      const val = stmtMatch[1].trim();
      current.statement = val === '|-' || val === '|' || val === '>' ? '' : unquoteYaml(val);
      activeField = val === '|-' || val === '|' || val === '>' ? 'statement' : null;
      continue;
    }

    if (activeField && /^\s{6,}/.test(line)) {
      const chunk = line.trim();
      current[activeField] = current[activeField] ? `${current[activeField]}\n${chunk}` : chunk;
    }
  }
  if (current) rules.push(current);

  const hasRulesKey = /^\s*rules:\s*$/m.test(yamlText);
  const parseWarning =
    rules.length === 0 && hasRulesKey && yamlText.includes('- ')
      ? '检测到复杂 YAML 缩进，请切换「YAML 源码」视图核对编辑。'
      : '';

  return { schemaVersion, ownerOnly, rules, parseWarning };
}

function serializeRulesYaml(
  schemaVersion: string,
  ownerOnly: boolean,
  rules: ImmutableRuleView[]
): string {
  const header = `schema_version: ${JSON.stringify(schemaVersion || '1.0')}\nowner_only: ${ownerOnly}\nrules:`;
  if (rules.length === 0) return `${header} []\n`;
  const body = rules
    .map(
      (r) =>
        `  - id: ${JSON.stringify(r.id)}\n` +
        `    title: ${JSON.stringify(r.title)}\n` +
        `    statement: ${JSON.stringify(r.statement)}`
    )
    .join('\n');
  return `${header}\n${body}\n`;
}

function nextRuleId(rules: ImmutableRuleView[]): string {
  let maxNum = 0;
  for (const r of rules) {
    const m = /^IR-(\d+)$/i.exec(r.id.trim());
    if (m) maxNum = Math.max(maxNum, Number(m[1]));
  }
  return `IR-${String(maxNum + 1).padStart(3, '0')}`;
}

interface ModeFormItem {
  id: string;
  label: string;
  description: string;
  isolation_policy: 'full' | 'work_isolated' | 'incognito';
  allowed_domains: string[];
  blocked_domains: string[];
  reasoning_profile: string;
  max_warmth?: number;
  tilde_allowed?: boolean;
  playful_self_allowed?: boolean;
  style_directive: string;
}

interface ParsedModesForm {
  schemaVersion: string;
  defaultMode: string;
  modes: ModeFormItem[];
  extras: Record<string, unknown>;
}

function normalizeIso(id: string, blocked: string[], raw: unknown): 'full' | 'work_isolated' | 'incognito' {
  const s = typeof raw === 'string' ? raw.trim().toLowerCase() : '';
  if (s === 'full' || s === 'work_isolated' || s === 'incognito') return s;
  const lower = id.toLowerCase();
  if (lower === 'incognito' || blocked.includes('*')) return 'incognito';
  if (lower === 'work' || lower.startsWith('work_') || blocked.includes('personal_life') || blocked.includes('diary')) {
    return 'work_isolated';
  }
  return 'full';
}

function parseModesYaml(yamlText: string): ParsedModesForm {
  const doc = parseYamlDoc(yamlText);
  const schemaVersion = typeof doc.schema_version === 'string' && doc.schema_version ? doc.schema_version : '1.0';
  const rawModes = (doc.modes && typeof doc.modes === 'object' ? doc.modes : {}) as Record<string, Record<string, unknown>>;
  const extras: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(doc)) {
    if (k !== 'schema_version' && k !== 'default_mode' && k !== 'modes') {
      extras[k] = v;
    }
  }
  const modes: ModeFormItem[] = Object.entries(rawModes).map(([id, cfg]) => {
    const allowed = Array.isArray(cfg.allowed_domains) ? cfg.allowed_domains.map(String).filter(Boolean) : [];
    const blocked = Array.isArray(cfg.blocked_domains) ? cfg.blocked_domains.map(String).filter(Boolean) : [];
    const item: ModeFormItem = {
      id,
      label: typeof cfg.label === 'string' && cfg.label ? cfg.label : id,
      description: typeof cfg.description === 'string' ? cfg.description : '',
      isolation_policy: normalizeIso(id, blocked, cfg.isolation_policy),
      allowed_domains: allowed,
      blocked_domains: blocked,
      reasoning_profile: typeof cfg.reasoning_profile === 'string' ? cfg.reasoning_profile : '',
      max_warmth: typeof cfg.max_warmth === 'number' ? cfg.max_warmth : undefined,
      style_directive: typeof cfg.style_directive === 'string' ? cfg.style_directive : '',
    };
    if ('tilde_allowed' in cfg) item.tilde_allowed = Boolean(cfg.tilde_allowed);
    if ('playful_self_allowed' in cfg) item.playful_self_allowed = Boolean(cfg.playful_self_allowed);
    return item;
  });

  const rawDefault = typeof doc.default_mode === 'string' ? doc.default_mode : '';
  const defaultMode = modes.some((m) => m.id === rawDefault) ? rawDefault : modes[0]?.id ?? '';
  return { schemaVersion, defaultMode, modes, extras };
}

function serializeYamlScalar(v: unknown, indent = ''): string {
  if (Array.isArray(v)) {
    return `[${v.map((x) => JSON.stringify(x)).join(', ')}]`;
  }
  if (v && typeof v === 'object') {
    const entries = Object.entries(v as Record<string, unknown>);
    if (entries.length === 0) return '{}';
    return (
      '\n' +
      entries.map(([k, val]) => `${indent}  ${k}: ${serializeYamlScalar(val, indent + '  ')}`).join('\n')
    );
  }
  return JSON.stringify(v);
}

function serializeModesYaml(form: ParsedModesForm): string {
  const lines: string[] = [
    `schema_version: ${JSON.stringify(form.schemaVersion || '1.0')}`,
    `default_mode: ${JSON.stringify(form.defaultMode || form.modes[0]?.id || 'default')}`,
  ];
  for (const [k, v] of Object.entries(form.extras)) {
    lines.push(`${k}: ${serializeYamlScalar(v, '')}`);
  }
  lines.push('');
  lines.push('modes:');
  for (const m of form.modes) {
    const cleanId = m.id.trim() || 'mode';
    lines.push(`  ${/^[a-zA-Z0-9_-]+$/.test(cleanId) ? cleanId : JSON.stringify(cleanId)}:`);
    lines.push(`    label: ${JSON.stringify(m.label || cleanId)}`);
    if (m.description.trim()) {
      lines.push(`    description: ${JSON.stringify(m.description.trim())}`);
    }
    lines.push(`    isolation_policy: ${JSON.stringify(m.isolation_policy)}`);
    lines.push(`    allowed_domains: [${m.allowed_domains.map((d) => JSON.stringify(d)).join(', ')}]`);
    lines.push(`    blocked_domains: [${m.blocked_domains.map((d) => JSON.stringify(d)).join(', ')}]`);
    if (typeof m.max_warmth === 'number' && !Number.isNaN(m.max_warmth)) {
      lines.push(`    max_warmth: ${m.max_warmth}`);
    }
    if (typeof m.tilde_allowed === 'boolean') {
      lines.push(`    tilde_allowed: ${m.tilde_allowed}`);
    }
    if (typeof m.playful_self_allowed === 'boolean') {
      lines.push(`    playful_self_allowed: ${m.playful_self_allowed}`);
    }
    if (m.reasoning_profile.trim()) {
      lines.push(`    reasoning_profile: ${JSON.stringify(m.reasoning_profile.trim())}`);
    }
    lines.push(`    style_directive: ${JSON.stringify(m.style_directive)}`);
    lines.push('');
  }
  return lines.join('\n');
}

function splitDomains(raw: string): string[] {
  return raw
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

interface ParsedIRBasic {
  personaId: string;
  description: string;
  displayName: string;
  playfulShortName: string;
  archetype: string;
  relationshipStance: string;
  coreTemperament: string;
  slopZh: string[];
  slopEn: string[];
  sectionKeys: string[];
}

const IR_SECTION_TITLE: Record<string, string> = {
  core_psychology: '心理架构',
  voice_dna: '声线与语言风格',
  lifestyle_tastes_desensitized: '生活偏好与边界',
  anti_ooc_guardrails: '防 OOC 红线',
  working_principles: '工作与协作原则',
  communication_style: '表达与沟通风格',
  boundaries: '边界约束',
};

function parseIRBasic(yamlText: string): ParsedIRBasic {
  const doc = parseYamlDoc(yamlText);
  const idObj = (doc.identity && typeof doc.identity === 'object' ? doc.identity : {}) as Record<string, unknown>;
  const voiceObj = (doc.voice_dna && typeof doc.voice_dna === 'object' ? doc.voice_dna : {}) as Record<string, unknown>;
  const rawSlop = voiceObj.banned_slop_lexicon;
  let slopZh: string[] = [];
  let slopEn: string[] = [];
  if (Array.isArray(rawSlop)) {
    slopZh = rawSlop.map(String).filter(Boolean);
  } else if (rawSlop && typeof rawSlop === 'object') {
    const m = rawSlop as Record<string, unknown>;
    if (Array.isArray(m.zh)) slopZh = m.zh.map(String).filter(Boolean);
    if (Array.isArray(m.en)) slopEn = m.en.map(String).filter(Boolean);
  }
  const skip = new Set(['schema_version', 'persona_id', 'description', 'identity']);
  const sectionKeys = Object.keys(doc).filter((k) => !skip.has(k));
  return {
    personaId: typeof doc.persona_id === 'string' ? doc.persona_id : '',
    description: typeof doc.description === 'string' ? doc.description : '',
    displayName: typeof idObj.display_name === 'string' ? idObj.display_name : '',
    playfulShortName: typeof idObj.playful_short_name === 'string' ? idObj.playful_short_name : '',
    archetype: typeof idObj.archetype === 'string' ? idObj.archetype : '',
    relationshipStance: typeof idObj.relationship_stance === 'string' ? idObj.relationship_stance : '',
    coreTemperament: typeof idObj.core_temperament === 'string' ? idObj.core_temperament : '',
    slopZh,
    slopEn,
    sectionKeys,
  };
}

export function PersonaEditor({ ctx, target }: { ctx: VitaCtx; target?: PersonaEditTarget | null }) {
  const [repo, setRepo] = useState<PersonaRepoState | null>(null);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [activePath, setActivePath] = useState('modes.yaml');
  const [irView, setIrView] = useState<'form' | 'yaml'>('form');
  const [rulesView, setRulesView] = useState<'form' | 'yaml'>('form');
  const [modesView, setModesView] = useState<'form' | 'yaml'>('form');
  const [anchorsView, setAnchorsView] = useState<'form' | 'yaml'>('form');
  const [patchesView, setPatchesView] = useState<'form' | 'yaml'>('form');
  const [newSlopZh, setNewSlopZh] = useState('');
  const [newSlopEn, setNewSlopEn] = useState('');
  const [focusHint, setFocusHint] = useState('');
  const [pendingYamlJumpKey, setPendingYamlJumpKey] = useState<string | null>(null);
  const yamlRef = useRef<HTMLTextAreaElement>(null);
  const [gitCommit, setGitCommit] = useState(true);
  const [commitMsg, setCommitMsg] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [err, setErr] = useState('');
  const [toast, setToast] = useState('');

  const loadRepo = useCallback(
    async (manual = false) => {
      setLoading(true);
      setErr('');
      try {
        const state = await ctx.source.getPersonaRepo();
        setRepo(state);
        const nextDrafts: Record<string, string> = {};
        for (const f of state.files) nextDrafts[f.path] = f.content;
        setDrafts(nextDrafts);
        setActivePath((cur) =>
          state.files.length > 0 && !state.files.some((f) => f.path === cur)
            ? state.files[0].path
            : cur
        );
        if (manual) {
          const diskChangedCount =
            state.disk_changed_files?.length ?? state.files.filter((f) => f.disk_changed).length;
          if (state.disk_validation_error) {
            setToast('');
            setErr(`重新读取磁盘完成，但本地配置校验异常：${state.disk_validation_error}`);
          } else if (state.disk_out_of_sync || diskChangedCount > 0) {
            setToast(
              diskChangedCount > 0
                ? `已重新读取磁盘：检测到 ${diskChangedCount} 个本地文件有未热同步变更，可直接点击「保存并热同步 L0」生效。`
                : '已重新读取磁盘：本地磁盘与当前生效 L0 不一致，可点击「保存并热同步 L0」生效。'
            );
          } else {
            setToast('已重新读取磁盘，本地文件与当前生效 L0 一致。');
          }
        }
      } catch (e) {
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        setLoading(false);
      }
    },
    [ctx.source]
  );

  useEffect(() => {
    void loadRepo(false);
  }, [loadRepo]);

  useEffect(() => {
    if (!target) return;
    setActivePath(target.path);
    setFocusHint('');
    if (target.path === 'persona.ir.yaml') {
      if (!target.sectionKey || target.sectionKey === 'identity' || target.sectionKey === 'banned_slop_lexicon') {
        setIrView('form');
        setFocusHint(target.sectionKey === 'banned_slop_lexicon' ? '已定位到「禁止滑坡词」编辑区' : '已定位到「身份与基调」编辑区');
      } else {
        setIrView('yaml');
        setPendingYamlJumpKey(target.sectionKey);
        setFocusHint(`已定位到 ${IR_SECTION_TITLE[target.sectionKey] ?? target.sectionKey} (${target.sectionKey})`);
      }
    } else if (target.path === 'modes.yaml') {
      setModesView('form');
      if (target.sectionKey) setFocusHint(`已定位到情境：${target.sectionKey}`);
    } else if (target.path === 'immutable_rules.yaml') {
      setRulesView('form');
    } else if (target.path === 'style_anchors.yaml') {
      setAnchorsView('form');
    } else if (target.path === 'patches/model_patches.yaml') {
      setPatchesView('form');
    }
  }, [target]);

  const dirtyPaths = useMemo(() => {
    if (!repo) return [];
    return repo.files.filter((f) => (drafts[f.path] ?? f.content) !== f.content).map((f) => f.path);
  }, [repo, drafts]);

  const diskChangedPaths = useMemo(() => {
    if (!repo) return [];
    if (Array.isArray(repo.disk_changed_files)) return repo.disk_changed_files;
    return repo.files.filter((f) => f.disk_changed).map((f) => f.path);
  }, [repo]);

  const diskChangedSet = useMemo(() => new Set(diskChangedPaths), [diskChangedPaths]);
  const hasDiskPendingSync = Boolean(repo?.disk_out_of_sync) || diskChangedPaths.length > 0;

  const pendingSyncPaths = useMemo(() => {
    if (!repo) return [];
    const dirtySet = new Set(dirtyPaths);
    return repo.files
      .filter((f) => dirtySet.has(f.path) || diskChangedSet.has(f.path))
      .map((f) => f.path);
  }, [repo, dirtyPaths, diskChangedSet]);

  const activeFile = repo?.files.find((f) => f.path === activePath) ?? repo?.files[0];
  const activeContent = activeFile ? (drafts[activeFile.path] ?? activeFile.content) : '';
  const isIRFile = activeFile?.path === 'persona.ir.yaml';
  const isRulesFile = activeFile?.path === 'immutable_rules.yaml';
  const isModesFile = activeFile?.path === 'modes.yaml';
  const isAnchorsFile = activeFile?.path === 'style_anchors.yaml';
  const isPatchesFile = activeFile?.path === 'patches/model_patches.yaml';

  const parsedIR = useMemo(
    () => (isIRFile ? parseIRBasic(activeContent) : null),
    [isIRFile, activeContent]
  );

  const parsedRules = useMemo(
    () => (isRulesFile ? parseRulesYaml(activeContent) : null),
    [isRulesFile, activeContent]
  );

  const parsedModes = useMemo(
    () => (isModesFile ? parseModesYaml(activeContent) : null),
    [isModesFile, activeContent]
  );

  const parsedAnchors = useMemo(
    () => (isAnchorsFile ? parseAnchorsYaml(activeContent) : null),
    [isAnchorsFile, activeContent]
  );

  const parsedPatches = useMemo(
    () => (isPatchesFile ? parsePatchesYaml(activeContent) : null),
    [isPatchesFile, activeContent]
  );

  useEffect(() => {
    if (!pendingYamlJumpKey || !isIRFile || irView !== 'yaml' || !yamlRef.current) return;
    const off = findYamlKeyOffset(activeContent, pendingYamlJumpKey);
    const el = yamlRef.current;
    if (off) {
      el.focus();
      el.setSelectionRange(off.start, off.end);
      const lineNo = activeContent.slice(0, off.start).split('\n').length - 1;
      el.scrollTop = Math.max(0, lineNo * 19 - 60);
    }
    setPendingYamlJumpKey(null);
  }, [pendingYamlJumpKey, isIRFile, irView, activeContent]);

  const updateDraft = (path: string, content: string) => {
    setDrafts((prev) => ({ ...prev, [path]: content }));
    setToast('');
    setErr('');
  };

  const updateRulesList = (nextRules: ImmutableRuleView[]) => {
    if (!parsedRules) return;
    updateDraft(
      'immutable_rules.yaml',
      serializeRulesYaml(parsedRules.schemaVersion, parsedRules.ownerOnly, nextRules)
    );
  };

  const updateModesForm = (next: ParsedModesForm) => {
    updateDraft('modes.yaml', serializeModesYaml(next));
  };

  const updateAnchorsForm = (next: ParsedAnchorsForm) => {
    updateDraft('style_anchors.yaml', serializeAnchorsYaml(next));
  };

  const updatePatchesForm = (next: ParsedPatchesForm) => {
    updateDraft('patches/model_patches.yaml', serializePatchesYaml(next));
  };

  const applyPreset = (preset: PersonaPreset) => {
    setDrafts((prev) => ({ ...prev, ...preset.files }));
    setErr('');
    setToast(`已将「${preset.label}」载入草稿区——可继续调整情境或章节，确认无误后点「保存并热同步 L0」生效。`);
  };

  const handleDiscardAll = () => {
    if (!repo) return;
    const reset: Record<string, string> = {};
    for (const f of repo.files) reset[f.path] = f.content;
    setDrafts(reset);
    setErr('');
    setToast('已还原全部未保存修改。');
  };

  const handleSaveConfirmed = async () => {
    if (!repo || (dirtyPaths.length === 0 && !hasDiskPendingSync)) return;
    const syncedCount = pendingSyncPaths.length;
    const hadDraftEdits = dirtyPaths.length > 0;
    const effectiveGitCommit = repo.writable && gitCommit;
    setSaving(true);
    setErr('');
    setToast('');
    try {
      const files: Record<string, string> = {};
      for (const path of dirtyPaths) {
        files[path] = drafts[path];
      }
      const res = await ctx.source.savePersonaRepo({
        files,
        sync_from_disk: hasDiskPendingSync,
        git_commit: effectiveGitCommit,
        commit_message: commitMsg.trim() || undefined,
      });
      setRepo(res.state);
      const nextDrafts: Record<string, string> = {};
      for (const f of res.state.files) nextDrafts[f.path] = f.content;
      setDrafts(nextDrafts);
      setCommitMsg('');
      setConfirmOpen(false);
      await ctx.reloadCore();
      const shaText = res.git_commit_sha ? res.git_commit_sha.slice(0, 10) : '—';
      const commitInfo = res.git_committed
        ? '已创建 Git Commit'
        : res.git_note
          ? `未提交 Git（${res.git_note}）`
          : hadDraftEdits
            ? '已写入磁盘'
            : '已从磁盘热同步';
      const countText = syncedCount > 0 ? `${syncedCount} 个文件 · ` : '';
      setToast(
        `已${hadDraftEdits ? '保存并' : ''}热同步 L0（${countText}commit ${shaText} · hash ${res.canonical_hash.slice(0, 10)} · ${commitInfo}）。`
      );
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const needsAdminKey = ctx.source.kind === 'live' && !ctx.capabilities.isAdmin;
  const canSync =
    Boolean(repo) &&
    !saving &&
    !needsAdminKey &&
    ((dirtyPaths.length > 0 && Boolean(repo?.writable)) || (dirtyPaths.length === 0 && hasDiskPendingSync));

  if (loading && !repo) {
    return (
      <div className="panel" style={{ padding: '18px' }}>
        <span className="muted">正在读取 L0 人格与宪法仓库…</span>
      </div>
    );
  }

  return (
    <div className="persona-editor">
      <div className="editor-status-bar panel">
        <div className="editor-status-meta">
          <span className="eyebrow">L0 HUMAN-ONLY · /admin/api/persona</span>
          <div className="editor-status-badges">
            <span className="pill">
              <b>{repo?.display_name ?? '—'}</b>
              <span className="muted">({repo?.persona_id ?? '—'})</span>
            </span>
            <span className="pill mono">sha {repo?.git_commit_sha?.slice(0, 10) || 'no-git'}</span>
            <span className="pill mono">hash {repo?.canonical_hash?.slice(0, 12) || '—'}</span>
            {repo?.writable ? (
              <span className="pill ok">仓库可写 · 热同步已就绪</span>
            ) : (
              <span className="pill warn">只读挂载 (:ro) — 当前不可写入磁盘</span>
            )}
            {hasDiskPendingSync && (
              <span className="pill warn">
                {diskChangedPaths.length > 0
                  ? `磁盘有 ${diskChangedPaths.length} 个文件待热同步`
                  : '磁盘与生效 L0 不一致 · 待热同步'}
              </span>
            )}
          </div>
        </div>
        <button className="btn-ghost" onClick={() => void loadRepo(true)} disabled={loading || saving}>
          {loading ? '刷新中…' : '重新读取磁盘'}
        </button>
      </div>

      {/* 预设模板切换栏 */}
      <div className="preset-bar panel">
        <div className="preset-copy">
          <span className="eyebrow">QUICK PRESETS · 换设定可复用模板</span>
          <span className="muted" style={{ fontSize: 12.5 }}>
            一键导入通用轻量模板或示例模板到草稿区（不立即覆盖磁盘），也可直接在 YAML 中自由增删自定义章节与任意数量情境。
          </span>
        </div>
        <div className="preset-btns">
          {PERSONA_PRESETS.map((preset) => (
            <button
              key={preset.id}
              type="button"
              className="btn-ghost"
              title={preset.summary}
              onClick={() => applyPreset(preset)}
            >
              套用：{preset.label}
            </button>
          ))}
        </div>
      </div>

      {needsAdminKey && (
        <div className="ro-banner warn-banner">
          <span>
            当前未持有管理员凭据（<code className="mono">PAVO_ADMIN_API_KEY</code>）。Agent 密钥（
            <code className="mono">PAVO_MEMORY_API_KEY</code>）会被后端以 <code className="mono">403</code>{' '}
            拒绝，请在右上角「系统与连接」填入 Admin Key 后再读取或保存。
          </span>
        </div>
      )}

      {err && <div className="editor-alert err">{err}</div>}
      {repo?.disk_validation_error && !err && dirtyPaths.length === 0 && (
        <div className="editor-alert err">
          本地磁盘配置校验异常：{repo.disk_validation_error}（修正后点击「保存并热同步 L0」）
        </div>
      )}
      {toast && <div className="editor-alert ok">{toast}</div>}

      {repo && (
        <div className="persona-editor-grid">
          <aside className="panel persona-file-list">
            <div className="file-list-head">
              <h3>L0 源文件</h3>
              <span className="muted">{repo.files.length} 个 YAML</span>
            </div>
            <div className="file-list-items">
              {repo.files.map((f) => {
                const isDirty = (drafts[f.path] ?? f.content) !== f.content;
                const isDiskChanged = Boolean(f.disk_changed) || diskChangedSet.has(f.path);
                const active = activeFile?.path === f.path;
                return (
                  <button
                    key={f.path}
                    type="button"
                    className={`file-item${active ? ' active' : ''}`}
                    onClick={() => setActivePath(f.path)}
                  >
                    <div className="file-item-top">
                      <span className="file-item-title">{f.label}</span>
                      {isDirty ? (
                        <span className="dirty-dot" title="未保存修改" />
                      ) : (
                        isDiskChanged && <span className="dirty-dot disk-dot" title="磁盘有未热同步变更" />
                      )}
                    </div>
                    <span className="file-item-path mono">{f.path}</span>
                    <span className="file-item-desc">{f.description}</span>
                  </button>
                );
              })}
            </div>
          </aside>

          <section className="panel persona-file-pane">
            {activeFile && (
              <>
                <div className="file-pane-head">
                  <div>
                    <div className="file-pane-title-row">
                      <h3>{activeFile.label}</h3>
                      <code className="mono muted">{activeFile.path}</code>
                      {(drafts[activeFile.path] ?? activeFile.content) !== activeFile.content && (
                        <span className="pill warn">已修改</span>
                      )}
                      {(Boolean(activeFile.disk_changed) || diskChangedSet.has(activeFile.path)) && (
                        <span className="pill warn">磁盘待同步</span>
                      )}
                    </div>
                    <p className="muted" style={{ margin: '4px 0 0', fontSize: 13 }}>
                      {activeFile.description}
                    </p>
                  </div>
                  <div className="file-pane-actions">
                    {isIRFile && (
                      <div className="seg-toggle" role="group" aria-label="核心人格编辑视图">
                        <button
                          type="button"
                          className={`seg-btn${irView === 'form' ? ' active' : ''}`}
                          onClick={() => setIrView('form')}
                        >
                          基础表单
                        </button>
                        <button
                          type="button"
                          className={`seg-btn${irView === 'yaml' ? ' active' : ''}`}
                          onClick={() => setIrView('yaml')}
                        >
                          YAML 源码
                        </button>
                      </div>
                    )}
                    {isRulesFile && (
                      <div className="seg-toggle" role="group" aria-label="宪法编辑视图">
                        <button
                          type="button"
                          className={`seg-btn${rulesView === 'form' ? ' active' : ''}`}
                          onClick={() => setRulesView('form')}
                        >
                          条款表单
                        </button>
                        <button
                          type="button"
                          className={`seg-btn${rulesView === 'yaml' ? ' active' : ''}`}
                          onClick={() => setRulesView('yaml')}
                        >
                          YAML 源码
                        </button>
                      </div>
                    )}
                    {isModesFile && (
                      <div className="seg-toggle" role="group" aria-label="情境编辑视图">
                        <button
                          type="button"
                          className={`seg-btn${modesView === 'form' ? ' active' : ''}`}
                          onClick={() => setModesView('form')}
                        >
                          情境表单
                        </button>
                        <button
                          type="button"
                          className={`seg-btn${modesView === 'yaml' ? ' active' : ''}`}
                          onClick={() => setModesView('yaml')}
                        >
                          YAML 源码
                        </button>
                      </div>
                    )}
                    {isAnchorsFile && (
                      <div className="seg-toggle" role="group" aria-label="锚点编辑视图">
                        <button
                          type="button"
                          className={`seg-btn${anchorsView === 'form' ? ' active' : ''}`}
                          onClick={() => setAnchorsView('form')}
                        >
                          锚点表单
                        </button>
                        <button
                          type="button"
                          className={`seg-btn${anchorsView === 'yaml' ? ' active' : ''}`}
                          onClick={() => setAnchorsView('yaml')}
                        >
                          YAML 源码
                        </button>
                      </div>
                    )}
                    {isPatchesFile && (
                      <div className="seg-toggle" role="group" aria-label="模型补丁编辑视图">
                        <button
                          type="button"
                          className={`seg-btn${patchesView === 'form' ? ' active' : ''}`}
                          onClick={() => setPatchesView('form')}
                        >
                          补丁表单
                        </button>
                        <button
                          type="button"
                          className={`seg-btn${patchesView === 'yaml' ? ' active' : ''}`}
                          onClick={() => setPatchesView('yaml')}
                        >
                          YAML 源码
                        </button>
                      </div>
                    )}
                    {(drafts[activeFile.path] ?? activeFile.content) !== activeFile.content && (
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() => updateDraft(activeFile.path, activeFile.content)}
                      >
                        撤销本文件
                      </button>
                    )}
                  </div>
                </div>

                {focusHint && <div className="editor-alert ok">{focusHint}</div>}

                {isIRFile && irView === 'form' && parsedIR ? (
                  <div className="rules-form-wrap">
                    <div className="rule-edit-card">
                      <div className="sec-mini-h">
                        <span>身份标识与基调 (identity)</span>
                      </div>
                      <div className="mode-form-row-2">
                        <label className="rule-field">
                          <span>人格标识 ID (persona_id)</span>
                          <input
                            type="text"
                            className="mono"
                            value={parsedIR.personaId}
                            onChange={(e) => updateDraft('persona.ir.yaml', upsertTopLevelScalar(activeContent, 'persona_id', e.target.value))}
                          />
                        </label>
                        <label className="rule-field">
                          <span>显示名称 (display_name)</span>
                          <input
                            type="text"
                            value={parsedIR.displayName}
                            onChange={(e) => updateDraft('persona.ir.yaml', upsertBlockScalar(activeContent, 'identity', 'display_name', e.target.value))}
                          />
                        </label>
                        <label className="rule-field">
                          <span>偶用自称 (playful_short_name)</span>
                          <input
                            type="text"
                            value={parsedIR.playfulShortName}
                            onChange={(e) => updateDraft('persona.ir.yaml', upsertBlockScalar(activeContent, 'identity', 'playful_short_name', e.target.value))}
                          />
                        </label>
                      </div>
                      <label className="rule-field">
                        <span>一句话定位说明 (description)</span>
                        <input
                          type="text"
                          value={parsedIR.description}
                          onChange={(e) => updateDraft('persona.ir.yaml', upsertTopLevelScalar(activeContent, 'description', e.target.value))}
                        />
                      </label>
                      <label className="rule-field">
                        <span>核心原型 (archetype)</span>
                        <textarea
                          rows={2}
                          value={parsedIR.archetype}
                          onChange={(e) => updateDraft('persona.ir.yaml', upsertBlockScalar(activeContent, 'identity', 'archetype', e.target.value))}
                        />
                      </label>
                      <div className="form-row-2">
                        <label className="rule-field">
                          <span>关系定位 (relationship_stance)</span>
                          <input
                            type="text"
                            value={parsedIR.relationshipStance}
                            onChange={(e) => updateDraft('persona.ir.yaml', upsertBlockScalar(activeContent, 'identity', 'relationship_stance', e.target.value))}
                          />
                        </label>
                        <label className="rule-field">
                          <span>核心气质 (core_temperament)</span>
                          <input
                            type="text"
                            value={parsedIR.coreTemperament}
                            onChange={(e) => updateDraft('persona.ir.yaml', upsertBlockScalar(activeContent, 'identity', 'core_temperament', e.target.value))}
                          />
                        </label>
                      </div>
                    </div>

                    <div className="rule-edit-card">
                      <div className="sec-mini-h">
                        <span>人格章节快捷定位（心理架构 / 声线与语言风格 / 生活偏好 / 防 OOC 红线）</span>
                      </div>
                      <div className="ir-section-pills">
                        {parsedIR.sectionKeys.map((sk) => (
                          <button
                            key={sk}
                            type="button"
                            className="btn-ghost"
                            onClick={() => {
                              setIrView('yaml');
                              setPendingYamlJumpKey(sk);
                              setFocusHint(`已定位到 ${IR_SECTION_TITLE[sk] ?? sk} (${sk})，可直接编辑嵌套文本与自定义章节`);
                            }}
                          >
                            在 YAML 中编辑：{IR_SECTION_TITLE[sk] ?? sk} ({sk})
                          </button>
                        ))}
                      </div>
                    </div>

                    <div className="rule-edit-card">
                      <div className="sec-mini-h">
                        <span>禁止滑坡词表 (banned_slop_lexicon)</span>
                      </div>
                      <div className="slop-editor-cols">
                        <div>
                          <div className="rule-field">
                            <span>中文禁用词（点词移除）</span>
                          </div>
                          <div className="slop-chips">
                            {parsedIR.slopZh.map((w, i) => (
                              <button
                                key={`${w}-${i}`}
                                type="button"
                                className="slop-chip"
                                title="点击移除"
                                onClick={() => {
                                  const nextZh = parsedIR.slopZh.filter((_, idx) => idx !== i);
                                  updateDraft('persona.ir.yaml', replaceBannedSlopBlock(activeContent, nextZh, parsedIR.slopEn));
                                }}
                              >
                                {w} ×
                              </button>
                            ))}
                          </div>
                          <div className="drawer-form" style={{ marginTop: 8 }}>
                            <input
                              value={newSlopZh}
                              onChange={(e) => setNewSlopZh(e.target.value)}
                              placeholder="添加中文禁用词…"
                            />
                            <button
                              type="button"
                              className="btn-ghost"
                              onClick={() => {
                                const w = newSlopZh.trim();
                                if (!w || parsedIR.slopZh.includes(w)) return;
                                updateDraft('persona.ir.yaml', replaceBannedSlopBlock(activeContent, [...parsedIR.slopZh, w], parsedIR.slopEn));
                                setNewSlopZh('');
                              }}
                            >
                              添加
                            </button>
                          </div>
                        </div>
                        <div>
                          <div className="rule-field">
                            <span>英文禁用词（点词移除）</span>
                          </div>
                          <div className="slop-chips">
                            {parsedIR.slopEn.map((w, i) => (
                              <button
                                key={`${w}-${i}`}
                                type="button"
                                className="slop-chip"
                                title="点击移除"
                                onClick={() => {
                                  const nextEn = parsedIR.slopEn.filter((_, idx) => idx !== i);
                                  updateDraft('persona.ir.yaml', replaceBannedSlopBlock(activeContent, parsedIR.slopZh, nextEn));
                                }}
                              >
                                {w} ×
                              </button>
                            ))}
                          </div>
                          <div className="drawer-form" style={{ marginTop: 8 }}>
                            <input
                              value={newSlopEn}
                              onChange={(e) => setNewSlopEn(e.target.value)}
                              placeholder="添加英文禁用词…"
                            />
                            <button
                              type="button"
                              className="btn-ghost"
                              onClick={() => {
                                const w = newSlopEn.trim();
                                if (!w || parsedIR.slopEn.includes(w)) return;
                                updateDraft('persona.ir.yaml', replaceBannedSlopBlock(activeContent, parsedIR.slopZh, [...parsedIR.slopEn, w]));
                                setNewSlopEn('');
                              }}
                            >
                              添加
                            </button>
                          </div>
                        </div>
                      </div>
                    </div>
                  </div>
                ) : isRulesFile && rulesView === 'form' && parsedRules ? (
                  <div className="rules-form-wrap">
                    {parsedRules.parseWarning && (
                      <div className="editor-alert warn">{parsedRules.parseWarning}</div>
                    )}
                    <div className="rules-form-list">
                      {parsedRules.rules.map((rule, idx) => (
                        <div key={`${idx}-${rule.id}`} className="rule-edit-card">
                          <div className="rule-edit-row">
                            <label className="rule-field id-field">
                              <span>条款编号</span>
                              <input
                                type="text"
                                className="mono"
                                value={rule.id}
                                onChange={(e) => {
                                  const next = [...parsedRules.rules];
                                  next[idx] = { ...rule, id: e.target.value };
                                  updateRulesList(next);
                                }}
                                placeholder="IR-001"
                              />
                            </label>
                            <label className="rule-field title-field">
                              <span>条款标题</span>
                              <input
                                type="text"
                                value={rule.title}
                                onChange={(e) => {
                                  const next = [...parsedRules.rules];
                                  next[idx] = { ...rule, title: e.target.value };
                                  updateRulesList(next);
                                }}
                                placeholder="简要概括该铁律"
                              />
                            </label>
                            <button
                              type="button"
                              className="btn-ghost rule-del-btn"
                              disabled={parsedRules.rules.length <= 1}
                              onClick={() => {
                                const next = parsedRules.rules.filter((_, i) => i !== idx);
                                updateRulesList(next);
                              }}
                              title="至少保留 1 条宪法条款"
                            >
                              删除
                            </button>
                          </div>
                          <label className="rule-field">
                            <span>约束陈述 (statement)</span>
                            <textarea
                              rows={3}
                              value={rule.statement}
                              onChange={(e) => {
                                const next = [...parsedRules.rules];
                                next[idx] = { ...rule, statement: e.target.value };
                                updateRulesList(next);
                              }}
                              placeholder="明确声明边界、优先级与不可越界规则"
                            />
                          </label>
                        </div>
                      ))}
                    </div>
                    <div className="rules-form-footer">
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() =>
                          updateRulesList([
                            ...parsedRules.rules,
                            {
                              id: nextRuleId(parsedRules.rules),
                              title: '新宪法条款',
                              statement: '请填写具体的行为边界与约束要求。',
                            },
                          ])
                        }
                      >
                        + 新增宪法条款
                      </button>
                      <span className="muted" style={{ fontSize: 12 }}>
                        当前共 {parsedRules.rules.length} 条 · 编辑会实时同步至 YAML 源码
                      </span>
                    </div>
                  </div>
                ) : isModesFile && modesView === 'form' && parsedModes ? (
                  <div className="rules-form-wrap">
                    <div className="mode-default-row">
                      <label className="rule-field" style={{ maxWidth: 320 }}>
                        <span>YAML 默认情境 (default_mode)</span>
                        <select
                          value={parsedModes.defaultMode}
                          onChange={(e) =>
                            updateModesForm({ ...parsedModes, defaultMode: e.target.value })
                          }
                        >
                          {parsedModes.modes.map((m) => (
                            <option key={m.id} value={m.id}>
                              {m.label} ({m.id})
                            </option>
                          ))}
                        </select>
                      </label>
                      <span className="muted" style={{ fontSize: 12 }}>
                        支持自由定义 1..N 个情境；工作隔离策略会在代码层屏蔽 personal_life / diary。
                      </span>
                    </div>

                    <div className="rules-form-list">
                      {parsedModes.modes.map((m, idx) => (
                        <div key={`${idx}-${m.id}`} className="mode-form-card">
                          <div className="mode-form-row">
                            <label className="rule-field">
                              <span>情境 ID</span>
                              <input
                                type="text"
                                className="mono"
                                value={m.id}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  const oldId = m.id;
                                  const nextId = e.target.value;
                                  next[idx] = { ...m, id: nextId };
                                  updateModesForm({
                                    ...parsedModes,
                                    defaultMode:
                                      parsedModes.defaultMode === oldId ? nextId : parsedModes.defaultMode,
                                    modes: next,
                                  });
                                }}
                                placeholder="例如 focus / default"
                              />
                            </label>
                            <label className="rule-field">
                              <span>显示名称 (label)</span>
                              <input
                                type="text"
                                value={m.label}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  next[idx] = { ...m, label: e.target.value };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                                placeholder="如：专注工作模式"
                              />
                            </label>
                            <label className="rule-field">
                              <span>隔离策略 (isolation_policy)</span>
                              <select
                                value={m.isolation_policy}
                                onChange={(e) => {
                                  const nextIso = e.target.value as ModeFormItem['isolation_policy'];
                                  const next = [...parsedModes.modes];
                                  let nextBlocked = m.blocked_domains;
                                  let nextAllowed = m.allowed_domains;
                                  if (nextIso === 'work_isolated' && nextBlocked.length === 0) {
                                    nextBlocked = ['personal_life', 'diary'];
                                  } else if (nextIso === 'incognito') {
                                    nextBlocked = ['*'];
                                    nextAllowed = [];
                                  } else if (nextIso === 'full' && nextBlocked.includes('*')) {
                                    nextBlocked = [];
                                  }
                                  next[idx] = {
                                    ...m,
                                    isolation_policy: nextIso,
                                    blocked_domains: nextBlocked,
                                    allowed_domains: nextAllowed,
                                  };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                              >
                                <option value="full">全量记忆 (full)</option>
                                <option value="work_isolated">工作隔离 (work_isolated)</option>
                                <option value="incognito">无痕隐私 (incognito)</option>
                              </select>
                            </label>
                            <button
                              type="button"
                              className="btn-ghost rule-del-btn"
                              disabled={parsedModes.modes.length <= 1}
                              onClick={() => {
                                const next = parsedModes.modes.filter((_, i) => i !== idx);
                                updateModesForm({
                                  ...parsedModes,
                                  defaultMode: next.some((x) => x.id === parsedModes.defaultMode)
                                    ? parsedModes.defaultMode
                                    : next[0]?.id ?? '',
                                  modes: next,
                                });
                              }}
                              title="至少保留 1 个情境"
                            >
                              删除
                            </button>
                          </div>

                          <div className="mode-form-row-2">
                            <label className="rule-field">
                              <span>说明 (description)</span>
                              <input
                                type="text"
                                value={m.description}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  next[idx] = { ...m, description: e.target.value };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                                placeholder="适用场景说明"
                              />
                            </label>
                            <label className="rule-field">
                              <span>可读域 (allowed_domains，逗号分隔)</span>
                              <input
                                type="text"
                                className="mono"
                                value={m.allowed_domains.join(', ')}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  next[idx] = { ...m, allowed_domains: splitDomains(e.target.value) };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                                placeholder="general, work, project, knowledge"
                              />
                            </label>
                            <label className="rule-field">
                              <span>屏蔽域 (blocked_domains，逗号分隔)</span>
                              <input
                                type="text"
                                className="mono"
                                value={m.blocked_domains.join(', ')}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  next[idx] = { ...m, blocked_domains: splitDomains(e.target.value) };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                                placeholder="personal_life, diary 或 *"
                              />
                            </label>
                          </div>

                          <label className="rule-field">
                            <span>风格与行动指令 (style_directive)</span>
                            <textarea
                              rows={2}
                              value={m.style_directive}
                              onChange={(e) => {
                                const next = [...parsedModes.modes];
                                next[idx] = { ...m, style_directive: e.target.value };
                                updateModesForm({ ...parsedModes, modes: next });
                              }}
                              placeholder="进入该情境后模型应遵循的语气、优先级与输出风格"
                            />
                          </label>

                          <div className="mode-form-extra">
                            <label className="rule-field">
                              <span>温度上限 (max_warmth: {(m.max_warmth ?? 0.5).toFixed(2)})</span>
                              <input
                                type="number"
                                min={0}
                                max={1}
                                step={0.05}
                                value={m.max_warmth ?? ''}
                                onChange={(e) => {
                                  const raw = e.target.value;
                                  const next = [...parsedModes.modes];
                                  next[idx] = {
                                    ...m,
                                    max_warmth: raw === '' ? undefined : Math.max(0, Math.min(1, Number(raw))),
                                  };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                                placeholder="0.00 - 1.00"
                              />
                            </label>
                            <label className="rule-field">
                              <span>推理强度 (reasoning_profile)</span>
                              <select
                                value={m.reasoning_profile}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  next[idx] = { ...m, reasoning_profile: e.target.value };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                              >
                                <option value="">默认</option>
                                <option value="low">low</option>
                                <option value="medium">medium</option>
                                <option value="medium_high">medium_high</option>
                                <option value="high">high</option>
                              </select>
                            </label>
                            <label className="check-label">
                              <input
                                type="checkbox"
                                checked={Boolean(m.tilde_allowed)}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  next[idx] = { ...m, tilde_allowed: e.target.checked };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                              />
                              <span>允许波浪号 (tilde_allowed)</span>
                            </label>
                            <label className="check-label">
                              <input
                                type="checkbox"
                                checked={Boolean(m.playful_self_allowed)}
                                onChange={(e) => {
                                  const next = [...parsedModes.modes];
                                  next[idx] = { ...m, playful_self_allowed: e.target.checked };
                                  updateModesForm({ ...parsedModes, modes: next });
                                }}
                              />
                              <span>允许俏皮自称 (playful_self_allowed)</span>
                            </label>
                          </div>
                        </div>
                      ))}
                    </div>

                    <div className="rules-form-footer">
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() => {
                          let n = parsedModes.modes.length + 1;
                          while (parsedModes.modes.some((x) => x.id === `custom_${n}`)) n++;
                          updateModesForm({
                            ...parsedModes,
                            modes: [
                              ...parsedModes.modes,
                              {
                                id: `custom_${n}`,
                                label: `自定义情境 ${n}`,
                                description: '按当前场景定制的记忆域与语感配置',
                                isolation_policy: 'full',
                                allowed_domains: ['general', 'work', 'knowledge'],
                                blocked_domains: [],
                                reasoning_profile: 'medium',
                                style_directive: '清晰、准确地配合用户完成当前场景任务。',
                              },
                            ],
                          });
                        }}
                      >
                        + 新增情境
                      </button>
                      <span className="muted" style={{ fontSize: 12 }}>
                        当前共 {parsedModes.modes.length} 个情境 · 编辑会实时同步至 modes.yaml 源码
                      </span>
                    </div>
                  </div>
                ) : isAnchorsFile && anchorsView === 'form' && parsedAnchors ? (
                  <div className="rules-form-wrap">
                    <div className="rules-form-list">
                      {parsedAnchors.anchors.map((a, idx) => (
                        <div key={`${idx}-${a.id}`} className="mode-form-card">
                          <div className="mode-form-row">
                            <label className="rule-field">
                              <span>锚点 ID</span>
                              <input
                                type="text"
                                className="mono"
                                value={a.id}
                                onChange={(e) => {
                                  const next = [...parsedAnchors.anchors];
                                  next[idx] = { ...a, id: e.target.value };
                                  updateAnchorsForm({ ...parsedAnchors, anchors: next });
                                }}
                              />
                            </label>
                            <label className="rule-field">
                              <span>所属情境 (mode_tag)</span>
                              <input
                                type="text"
                                className="mono"
                                value={a.mode_tag}
                                onChange={(e) => {
                                  const next = [...parsedAnchors.anchors];
                                  next[idx] = { ...a, mode_tag: e.target.value };
                                  updateAnchorsForm({ ...parsedAnchors, anchors: next });
                                }}
                              />
                            </label>
                            <label className="rule-field">
                              <span>触发话题词 (逗号分隔)</span>
                              <input
                                type="text"
                                value={a.topic_tags.join(', ')}
                                onChange={(e) => {
                                  const next = [...parsedAnchors.anchors];
                                  next[idx] = { ...a, topic_tags: splitDomains(e.target.value) };
                                  updateAnchorsForm({ ...parsedAnchors, anchors: next });
                                }}
                              />
                            </label>
                            <button
                              type="button"
                              className="btn-ghost rule-del-btn"
                              onClick={() => {
                                updateAnchorsForm({
                                  ...parsedAnchors,
                                  anchors: parsedAnchors.anchors.filter((_, i) => i !== idx),
                                });
                              }}
                            >
                              删除
                            </button>
                          </div>
                          <div className="mode-form-extra">
                            <label className="check-label">
                              <input
                                type="checkbox"
                                checked={a.is_static_prefix}
                                onChange={(e) => {
                                  const next = [...parsedAnchors.anchors];
                                  next[idx] = { ...a, is_static_prefix: e.target.checked };
                                  updateAnchorsForm({ ...parsedAnchors, anchors: next });
                                }}
                              />
                              <span>锁入静态前缀 (is_static_prefix)</span>
                            </label>
                            <label className="check-label">
                              <input
                                type="checkbox"
                                checked={a.is_a_anchor_pair}
                                onChange={(e) => {
                                  const next = [...parsedAnchors.anchors];
                                  next[idx] = { ...a, is_a_anchor_pair: e.target.checked };
                                  updateAnchorsForm({ ...parsedAnchors, anchors: next });
                                }}
                              />
                              <span>A-Anchor 重锚定对 (is_a_anchor_pair)</span>
                            </label>
                          </div>
                          <label className="rule-field">
                            <span>用户示例输入 (user_utterance)</span>
                            <textarea
                              rows={2}
                              value={a.user_utterance}
                              onChange={(e) => {
                                const next = [...parsedAnchors.anchors];
                                next[idx] = { ...a, user_utterance: e.target.value };
                                updateAnchorsForm({ ...parsedAnchors, anchors: next });
                              }}
                            />
                          </label>
                          <label className="rule-field">
                            <span>标准示范回复 (assistant_exemplar)</span>
                            <textarea
                              rows={2}
                              value={a.assistant_exemplar}
                              onChange={(e) => {
                                const next = [...parsedAnchors.anchors];
                                next[idx] = { ...a, assistant_exemplar: e.target.value };
                                updateAnchorsForm({ ...parsedAnchors, anchors: next });
                              }}
                            />
                          </label>
                          <label className="rule-field">
                            <span>设计意图说明 (rationale)</span>
                            <input
                              type="text"
                              value={a.rationale}
                              onChange={(e) => {
                                const next = [...parsedAnchors.anchors];
                                next[idx] = { ...a, rationale: e.target.value };
                                updateAnchorsForm({ ...parsedAnchors, anchors: next });
                              }}
                            />
                          </label>
                        </div>
                      ))}
                    </div>
                    <div className="rules-form-footer">
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() => {
                          const n = parsedAnchors.anchors.length + 1;
                          updateAnchorsForm({
                            ...parsedAnchors,
                            anchors: [
                              ...parsedAnchors.anchors,
                              {
                                id: `anchor-custom-${n}`,
                                mode_tag: 'casual_chat',
                                topic_tags: [],
                                is_static_prefix: false,
                                is_a_anchor_pair: false,
                                user_utterance: '示例用户提问',
                                assistant_exemplar: '示例标准回复',
                                rationale: '',
                                extras: {},
                              },
                            ],
                          });
                        }}
                      >
                        + 新增语气锚点
                      </button>
                      <span className="muted" style={{ fontSize: 12 }}>
                        当前共 {parsedAnchors.anchors.length} 条锚点
                      </span>
                    </div>
                  </div>
                ) : isPatchesFile && patchesView === 'form' && parsedPatches ? (
                  <div className="rules-form-wrap">
                    <div className="rules-form-list">
                      {parsedPatches.patches.map((pt, idx) => (
                        <div key={`${idx}-${pt.model_family}`} className="mode-form-card">
                          <div className="mode-form-row">
                            <label className="rule-field">
                              <span>模型家族 (model_family)</span>
                              <input
                                type="text"
                                className="mono"
                                value={pt.model_family}
                                onChange={(e) => {
                                  const next = [...parsedPatches.patches];
                                  next[idx] = { ...pt, model_family: e.target.value };
                                  updatePatchesForm({ ...parsedPatches, patches: next });
                                }}
                              />
                            </label>
                            <label className="rule-field">
                              <span>匹配通配 (model_pattern)</span>
                              <input
                                type="text"
                                className="mono"
                                value={pt.model_pattern}
                                onChange={(e) => {
                                  const next = [...parsedPatches.patches];
                                  next[idx] = { ...pt, model_pattern: e.target.value };
                                  updatePatchesForm({ ...parsedPatches, patches: next });
                                }}
                              />
                            </label>
                            <label className="rule-field">
                              <span>协议格式 (api_wire_format)</span>
                              <input
                                type="text"
                                className="mono"
                                value={pt.api_wire_format}
                                onChange={(e) => {
                                  const next = [...parsedPatches.patches];
                                  next[idx] = { ...pt, api_wire_format: e.target.value };
                                  updatePatchesForm({ ...parsedPatches, patches: next });
                                }}
                              />
                            </label>
                            <button
                              type="button"
                              className="btn-ghost rule-del-btn"
                              onClick={() => {
                                updatePatchesForm({
                                  ...parsedPatches,
                                  patches: parsedPatches.patches.filter((_, i) => i !== idx),
                                });
                              }}
                            >
                              删除
                            </button>
                          </div>
                          <label className="rule-field">
                            <span>提示词语法 (prompt_syntax)</span>
                            <input
                              type="text"
                              className="mono"
                              value={pt.prompt_syntax}
                              onChange={(e) => {
                                const next = [...parsedPatches.patches];
                                next[idx] = { ...pt, prompt_syntax: e.target.value };
                                updatePatchesForm({ ...parsedPatches, patches: next });
                              }}
                            />
                          </label>
                          <label className="rule-field">
                            <span>校准规则 (calibration_rules，每行一条)</span>
                            <textarea
                              rows={3}
                              value={pt.calibration_rules.join('\n')}
                              onChange={(e) => {
                                const next = [...parsedPatches.patches];
                                next[idx] = {
                                  ...pt,
                                  calibration_rules: e.target.value.split(/\r?\n/).map((s) => s.trim()).filter(Boolean),
                                };
                                updatePatchesForm({ ...parsedPatches, patches: next });
                              }}
                            />
                          </label>
                        </div>
                      ))}
                    </div>
                    <div className="rules-form-footer">
                      <button
                        type="button"
                        className="btn-ghost"
                        onClick={() => {
                          updatePatchesForm({
                            ...parsedPatches,
                            patches: [
                              ...parsedPatches.patches,
                              {
                                model_family: 'custom',
                                model_pattern: 'custom-%',
                                api_wire_format: 'openai_chat',
                                prompt_syntax: 'markdown_plain',
                                calibration_rules: ['保持结论先行与语气一致'],
                                extras: {},
                              },
                            ],
                          });
                        }}
                      >
                        + 新增模型补丁
                      </button>
                      <span className="muted" style={{ fontSize: 12 }}>
                        当前共 {parsedPatches.patches.length} 条补丁
                      </span>
                    </div>
                  </div>
                ) : (
                  <textarea
                    ref={yamlRef}
                    className="yaml-area mono"
                    value={activeContent}
                    onChange={(e) => updateDraft(activeFile.path, e.target.value)}
                    spellCheck={false}
                    aria-label={`${activeFile.path} YAML 源码`}
                  />
                )}
              </>
            )}

            <div className="persona-save-bar">
              <div className="save-options">
                <label className="check-label">
                  <input
                    type="checkbox"
                    checked={repo.writable ? gitCommit : false}
                    disabled={!repo.writable}
                    onChange={(e) => setGitCommit(e.target.checked)}
                  />
                  <span>同步创建本地 Git Commit</span>
                </label>
                {repo.writable && gitCommit && (
                  <input
                    type="text"
                    className="commit-msg-input"
                    value={commitMsg}
                    onChange={(e) => setCommitMsg(e.target.value)}
                    placeholder="可选 commit message（默认 persona: update L0 via web admin）"
                  />
                )}
              </div>
              <div className="save-actions">
                <button
                  type="button"
                  className="btn-ghost"
                  disabled={dirtyPaths.length === 0 || saving}
                  onClick={handleDiscardAll}
                >
                  放弃全部改动
                </button>
                <button
                  type="button"
                  className="btn-ink"
                  disabled={!canSync}
                  onClick={() => setConfirmOpen(true)}
                >
                  {saving
                    ? '校验并热同步中…'
                    : pendingSyncPaths.length > 0
                      ? `保存并热同步 L0 (${pendingSyncPaths.length})`
                      : '保存并热同步 L0'}
                </button>
              </div>
            </div>
          </section>
        </div>
      )}

      <ConfirmDialog
        open={confirmOpen}
        title={
          dirtyPaths.length === 0 && hasDiskPendingSync
            ? '确认将磁盘变更热同步到 L0'
            : '确认写入 L0 人格 / 宪法并热同步'
        }
        summary={
          ctx.source.kind === 'live'
            ? dirtyPaths.length === 0 && hasDiskPendingSync
              ? `将校验当前 persona-repo 磁盘上的 ${pendingSyncPaths.length || '全部'} 个最新文件，并立即热重载到 PG18 与全页面。`
              : `将把以下 ${dirtyPaths.length} 个草稿文件写入 persona-repo 磁盘${diskChangedPaths.some((p) => !dirtyPaths.includes(p)) ? '（同时包含磁盘上的未同步变更）' : ''}，经 Go 后端编译校验后立即热重载到 PG18 与全页面。`
            : `样本模式演示：将更新内存中的 ${pendingSyncPaths.length || dirtyPaths.length} 个 L0 源文件并实时同步到总览与所有房间。`
        }
        details={[
          ...dirtyPaths.map((p) => `修改文件：${p}`),
          ...diskChangedPaths.filter((p) => !dirtyPaths.includes(p)).map((p) => `磁盘变更文件：${p}`),
          repo?.writable && gitCommit
            ? `Git 提交：是（${commitMsg.trim() || 'persona: update L0 via web admin'}）`
            : dirtyPaths.length === 0 && hasDiskPendingSync
              ? 'Git 提交：否（仅热同步当前磁盘状态）'
              : 'Git 提交：否（仅写入工作区并热同步）',
        ]}
        confirmLabel={dirtyPaths.length === 0 && hasDiskPendingSync ? '确认热同步' : '确认写入并热同步'}
        busy={saving}
        onConfirm={() => void handleSaveConfirmed()}
        onCancel={() => setConfirmOpen(false)}
      />
    </div>
  );
}
