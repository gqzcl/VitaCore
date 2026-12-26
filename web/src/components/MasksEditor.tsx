import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { modesFromOverview } from '../data/model';
import type { VitaCtx } from '../App';
import type {
  MaskBindings,
  MaskItem,
  MaskLessonItem,
  MasksConfig,
} from '../api/types';
import {
  buildMasksSavePayload,
  cloneMasksConfig,
  createInitialLessonDrafts,
  MASK_BINDING_CHANNELS,
  MASK_LESSON_MAX,
  MASK_LESSON_MIN,
  MASK_NAME_MAX,
  MASK_STYLE_MAX,
  runeCount,
  validateMaskLessonApproval,
  validateMasksDraft,
} from '../lib/masks';

interface DraftMaskEntry {
  clientKey: string;
  isNew: boolean;
  mask: MaskItem;
}

type LessonFilter = 'all' | 'pending' | 'approved' | 'rejected';

const LESSON_STATUS_LABEL: Record<string, string> = {
  pending: '待审核',
  approved: '已采纳',
  rejected: '已驳回',
};

function toDraftEntries(cfg: MasksConfig): DraftMaskEntry[] {
  return cfg.masks.map((m) => ({
    clientKey: `existing:${m.id}`,
    isNew: false,
    mask: { ...m },
  }));
}

function entriesToConfig(
  revision: string,
  entries: readonly DraftMaskEntry[],
  bindings: MaskBindings
): MasksConfig {
  return {
    revision,
    masks: entries.map((e) => ({ ...e.mask })),
    bindings: { ...bindings },
  };
}

export function MasksEditor({ ctx }: { ctx: VitaCtx }) {
  const canManageMasks = ctx.capabilities.isAdmin;
  const isIncognito = ctx.mode === 'incognito' ||
    modesFromOverview(ctx.personaOverview).some(m => m.id === ctx.mode && m.isolation === 'incognito');
  const lessonsSection = useRef<HTMLElement>(null);
  const lessonRequest = useRef(0);

  const [saved, setSaved] = useState<MasksConfig | null>(null);
  const [entries, setEntries] = useState<DraftMaskEntry[]>([]);
  const [bindings, setBindings] = useState<MaskBindings>({ aurabot: '', hakimipara: '' });
  const [selectedKey, setSelectedKey] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [masksErr, setMasksErr] = useState('');
  const [masksToast, setMasksToast] = useState('');

  const [lessons, setLessons] = useState<MaskLessonItem[]>([]);
  const [lessonDrafts, setLessonDrafts] = useState<Record<string, string>>({});
  const [lessonsLoading, setLessonsLoading] = useState(false);
  const [lessonsErr, setLessonsErr] = useState('');
  const [lessonsToast, setLessonsToast] = useState('');
  const [lessonFilter, setLessonFilter] = useState<LessonFilter>(() => window.location.hash === '#/canon?lessons=1' ? 'pending' : 'all');
  const [busyLessonId, setBusyLessonId] = useState('');

  const newSeqRef = useRef(1);

  const applyLoadedConfig = useCallback((cfg: MasksConfig, preferredMaskId?: string) => {
    const cloned = cloneMasksConfig(cfg);
    const nextEntries = toDraftEntries(cloned);
    setSaved(cloned);
    setEntries(nextEntries);
    setBindings({ ...cloned.bindings });
    setSelectedKey((cur) => {
      if (preferredMaskId) {
        const hit = nextEntries.find((e) => e.mask.id === preferredMaskId);
        if (hit) return hit.clientKey;
      }
      if (cur && nextEntries.some((e) => e.clientKey === cur)) return cur;
      return nextEntries[0]?.clientKey ?? '';
    });
  }, []);

  const loadMasks = useCallback(async () => {
    if (!canManageMasks) return;
    setLoading(true);
    setMasksErr('');
    try {
      const cfg = await ctx.source.getMasks();
      applyLoadedConfig(cfg);
    } catch (e) {
      setMasksErr(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [applyLoadedConfig, canManageMasks, ctx.source]);

  const loadLessons = useCallback(async () => {
    const request = ++lessonRequest.current;
    if (isIncognito) return;
    setLessonsLoading(true);
    setLessonsErr('');
    try {
      const res = await ctx.source.getMaskLessons(!canManageMasks);
      if (request !== lessonRequest.current) return;
      setLessons(res.items);
      setLessonDrafts(createInitialLessonDrafts(res.items));
    } catch (e) {
      if (request === lessonRequest.current) setLessonsErr(e instanceof Error ? e.message : String(e));
    } finally {
      if (request === lessonRequest.current) setLessonsLoading(false);
    }
  }, [canManageMasks, ctx.source, isIncognito]);

  useEffect(() => {
    if (window.location.hash !== '#/canon?lessons=1' || loading || lessonsLoading) return;
    const frame = requestAnimationFrame(() => lessonsSection.current?.scrollIntoView({ block: 'start' }));
    return () => cancelAnimationFrame(frame);
  }, [loading, lessonsLoading]);

  useEffect(() => {
    setLessons([]);
    setLessonDrafts({});
    setLessonsLoading(false);
    setLessonsErr('');
    setLessonsToast('');
    void loadLessons();
    return () => { lessonRequest.current += 1; };
  }, [loadLessons]);

  useEffect(() => {
    if (!canManageMasks) {
      setSaved(null);
      setEntries([]);
      setBindings({ aurabot: '', hakimipara: '' });
      setSelectedKey('');
      setMasksErr('');
      setMasksToast('');
      return;
    }
    void loadMasks();
  }, [canManageMasks, loadMasks]);

  const draftConfig = useMemo(
    () => entriesToConfig(saved?.revision ?? '', entries, bindings),
    [saved?.revision, entries, bindings]
  );

  const validation = useMemo(
    () => validateMasksDraft(draftConfig, saved),
    [draftConfig, saved]
  );

  const hasChanges = useMemo(() => {
    if (!saved) return false;
    return JSON.stringify(buildMasksSavePayload(draftConfig)) !== JSON.stringify(buildMasksSavePayload(saved));
  }, [draftConfig, saved]);

  const selectedEntry = useMemo(
    () => entries.find((e) => e.clientKey === selectedKey) ?? entries[0] ?? null,
    [entries, selectedKey]
  );
  const selectedIndex = useMemo(
    () => (selectedEntry ? entries.findIndex((e) => e.clientKey === selectedEntry.clientKey) : -1),
    [entries, selectedEntry]
  );

  const maskById = useMemo(() => {
    const map = new Map<string, MaskItem>();
    for (const entry of entries) {
      const id = entry.mask.id.trim();
      if (id && !map.has(id)) map.set(id, entry.mask);
    }
    return map;
  }, [entries]);

  const boundChannelsFor = useCallback(
    (maskId: string) => {
      const clean = maskId.trim();
      if (!clean) return [];
      return MASK_BINDING_CHANNELS.filter((ch) => bindings[ch.key] === clean);
    },
    [bindings]
  );

  const updateSelectedMask = (patch: Partial<MaskItem>) => {
    if (!selectedEntry) return;
    setMasksToast('');
    setMasksErr('');
    setEntries((prev) =>
      prev.map((entry) => {
        if (entry.clientKey !== selectedEntry.clientKey) return entry;
        const nextMask = entry.isNew
          ? { ...entry.mask, ...patch }
          : { ...entry.mask, ...patch, id: entry.mask.id };
        return { ...entry, mask: nextMask };
      })
    );
  };

  const handleAddNewMask = () => {
    const seq = newSeqRef.current++;
    const clientKey = `new:${seq}`;
    const existingIds = new Set(entries.map((e) => e.mask.id.trim()));
    let candidateId = `mask_${seq}`;
    let bump = seq;
    while (existingIds.has(candidateId)) {
      bump += 1;
      candidateId = `mask_${bump}`;
    }
    const newEntry: DraftMaskEntry = {
      clientKey,
      isNew: true,
      mask: {
        id: candidateId,
        name: '',
        style: '',
        enabled: true,
        capture: false,
        dream: false,
      },
    };
    setEntries((prev) => [...prev, newEntry]);
    setSelectedKey(clientKey);
    setMasksToast('');
    setMasksErr('');
  };

  const handleCancelNewMask = (clientKey: string) => {
    const target = entries.find((e) => e.clientKey === clientKey);
    if (!target || !target.isNew) return;
    const remaining = entries.filter((e) => e.clientKey !== clientKey);
    const removedId = target.mask.id.trim();
    const fallbackId = remaining[0]?.mask.id.trim() ?? '';
    setEntries(remaining);
    setBindings((prev) => ({
      aurabot: prev.aurabot === removedId ? fallbackId : prev.aurabot,
      hakimipara: prev.hakimipara === removedId ? fallbackId : prev.hakimipara,
    }));
    if (selectedKey === clientKey) {
      setSelectedKey(remaining[0]?.clientKey ?? '');
    }
    setMasksToast('');
    setMasksErr('');
  };

  const handleDiscard = () => {
    if (!saved) return;
    applyLoadedConfig(saved);
    setMasksErr('');
    setMasksToast('已还原未保存的假面与绑定修改。');
  };

  const handleSave = async () => {
    if (!canManageMasks || !saved || !validation.valid || !hasChanges || saving) return;
    setSaving(true);
    setMasksErr('');
    setMasksToast('');
    const currentSelectedId = selectedEntry?.mask.id.trim();
    try {
      const payload = buildMasksSavePayload(draftConfig);
      const next = await ctx.source.saveMasks(payload);
      applyLoadedConfig(next, currentSelectedId);
      setMasksToast(`已保存假面与渠道绑定配置（revision ${next.revision || '已更新'}）。`);
    } catch (e) {
      setMasksErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const handleReviewLesson = async (
    item: MaskLessonItem,
    nextStatus: 'approved' | 'rejected'
  ) => {
    if (busyLessonId || (!canManageMasks && item.status !== 'pending')) return;
    const rawDraft = lessonDrafts[item.id] ?? '';
    const cleanLesson = rawDraft.trim();
    if (nextStatus === 'approved') {
      const errMsg = validateMaskLessonApproval(rawDraft, item.summary);
      if (errMsg) {
        setLessonsErr(errMsg);
        return;
      }
    }
    setBusyLessonId(item.id);
    setLessonsErr('');
    setLessonsToast('');
    try {
      const res = await ctx.source.reviewMaskLesson({
        id: item.id,
        status: nextStatus,
        lesson: nextStatus === 'approved' ? cleanLesson : '',
      }, !canManageMasks);
      if (!res.ok) {
        throw new Error('审核请求未返回 ok: true');
      }
      setLessons((prev) =>
        prev.map((row) =>
          row.id === item.id
            ? {
                ...row,
                status: nextStatus,
                lesson: nextStatus === 'approved' ? cleanLesson : '',
              }
            : row
        )
      );
      if (!canManageMasks) await loadLessons();
      if (nextStatus === 'rejected') {
        setLessonDrafts((prev) => ({ ...prev, [item.id]: '' }));
      }
      setLessonsToast(
        nextStatus === 'approved'
          ? `已采纳提炼经验（${item.id}），仅在相同主人私聊且做梦已采纳时生效。`
          : `已${item.status === 'approved' ? '撤回并驳回' : '驳回'}提炼提案（${item.id}）。`
      );
    } catch (e) {
      setLessonsErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyLessonId('');
    }
  };

  const lessonCounts = useMemo(() => {
    const counts = { all: lessons.length, pending: 0, approved: 0, rejected: 0 };
    for (const item of lessons) {
      if (item.status === 'pending') counts.pending += 1;
      else if (item.status === 'approved') counts.approved += 1;
      else if (item.status === 'rejected') counts.rejected += 1;
    }
    return counts;
  }, [lessons]);

  const filteredLessons = useMemo(() => {
    if (lessonFilter === 'all') return lessons;
    return lessons.filter((item) => item.status === lessonFilter);
  }, [lessonFilter, lessons]);

  const enabledCount = entries.filter((e) => e.mask.enabled).length;

  return (
    <div className="masks-editor">
      <div className="editor-status-bar panel">
        <div className="editor-status-meta">
          <span className="eyebrow">MASKS · 假面管理</span>
          {canManageMasks && <div className="editor-status-badges">
            <span className="pill mono">
              版本 {saved?.revision?.slice(0,8) || (canManageMasks ? '—' : '只读')}
            </span>
            <span className="pill">
              共 <b>{entries.length}</b> 张假面 · 已启用 <b>{enabledCount}</b>
            </span>
            {hasChanges && <span className="pill warn">有未保存更改</span>}
          </div>}
        </div>
        {canManageMasks && (
          <button
            type="button"
            className="btn-ghost"
            onClick={() => {
              void loadMasks();
              void loadLessons();
            }}
            disabled={loading || lessonsLoading || saving}
          >
            {loading || lessonsLoading ? '刷新中…' : '刷新配置与提炼队列'}
          </button>
        )}
      </div>

      <section className="panel masks-isolation-note">
        <div className="masks-isolation-head">
          <span className="ro-seal">QQ · 主人私聊</span>
          <div className="masks-isolation-copy">
            <strong>同一位主人，无论戴哪张假面，都能按情境回忆共同经历。</strong>
            <p className="muted">
              切换假面时保留长期记忆，短期对话各自独立。群聊、其他联系人和未启用主人记忆的假面无法读取个人记忆。
            </p>
          </div>
        </div>
      </section>

      {!canManageMasks && (
        <div className="ro-banner warn-banner">
          <span>
            普通记忆凭据可审核待审课业。修改假面配置与撤回已采纳课业需要管理员权限。
          </span>
        </div>
      )}

      {canManageMasks && (
        <>
          {masksErr && <div className="editor-alert err">{masksErr}</div>}
          {masksToast && <div className="editor-alert ok">{masksToast}</div>}

          {loading && !saved ? (
            <div className="panel" style={{ padding: '18px' }}>
              <span className="muted">正在读取假面配置与渠道绑定…</span>
            </div>
          ) : saved && (
            <>
              <section className="panel masks-bindings-card" aria-label="渠道假面绑定">
                <div className="sec-head">
                  <h3>插件绑定</h3>
                  <span>仅限本机已配对的主人</span>
                </div>
                <div className="masks-bindings-grid">
                  {MASK_BINDING_CHANNELS.map((ch) => {
                    const boundId = bindings[ch.key];
                    const boundMask = maskById.get(boundId);
                    const errMsg = validation.bindingErrors[ch.key];
                    return (
                      <div key={ch.key} className="masks-binding-card">
                        <div className="masks-binding-head">
                          <div>
                            <strong>{ch.label}</strong>
                            <code className="mono muted">{ch.key}</code>
                          </div>
                          {boundMask ? (
                            <div className="masks-binding-pills">
                              <span className={`pill ${boundMask.enabled ? 'ok' : 'warn'}`}>
                                {boundMask.enabled ? '已启用' : '已停用'}
                              </span>
                              <span className="pill">
                                采集：{boundMask.capture ? '开' : '关'}
                              </span>
                              <span className="pill">
                                梦境：{boundMask.dream ? '开' : '关'}
                              </span>
                            </div>
                          ) : (
                            <span className="pill warn">未绑定有效假面</span>
                          )}
                        </div>
                        <p className="muted masks-binding-desc">{ch.desc}</p>
                        <label className="rule-field">
                          <span>绑定假面</span>
                          <select
                            aria-label={`${ch.label} 绑定假面`}
                            value={boundId}
                            onChange={(e) => {
                              setBindings((prev) => ({ ...prev, [ch.key]: e.target.value }));
                              setMasksToast('');
                              setMasksErr('');
                            }}
                          >
                            {!boundMask && (
                              <option value={boundId}>
                                {boundId ? `无效假面 (${boundId})` : '请选择假面'}
                              </option>
                            )}
                            {entries.map((entry, i) => {
                              const id = entry.mask.id.trim();
                              if (!id) return null;
                              return (
                                <option key={`${entry.clientKey}-${i}`} value={id}>
                                  {entry.mask.name.trim() || id} ({id}){entry.mask.enabled ? '' : ' [已停用]'}
                                </option>
                              );
                            })}
                          </select>
                        </label>
                        {boundMask && !boundMask.enabled && (
                          <p className="masks-field-warn">
                            当前绑定的假面「{boundMask.name || boundMask.id}」处于停用状态，不会在该渠道对外生效。
                          </p>
                        )}
                        {errMsg && <p className="masks-field-err">{errMsg}</p>}
                      </div>
                    );
                  })}
                </div>
              </section>

              <div className="persona-editor-grid">
                <aside className="panel persona-file-list" aria-label="假面列表">
                  <div className="file-list-head">
                    <h3>假面列表</h3>
                    <button
                      type="button"
                      className="btn-link-pill"
                      onClick={handleAddNewMask}
                    >
                      + 新建假面
                    </button>
                  </div>
                  <div className="file-list-items">
                    {entries.map((entry, idx) => {
                      const m = entry.mask;
                      const active = selectedEntry?.clientKey === entry.clientKey;
                      const channels = boundChannelsFor(m.id);
                      const hasItemErr = Boolean(
                        validation.maskErrors[idx]?.id ||
                        validation.maskErrors[idx]?.name ||
                        validation.maskErrors[idx]?.style
                      );
                      return (
                        <button
                          key={entry.clientKey}
                          type="button"
                          className={`file-item${active ? ' active' : ''}`}
                          onClick={() => setSelectedKey(entry.clientKey)}
                        >
                          <div className="file-item-top">
                            <span className="file-item-title">
                              {m.name.trim() || '未命名假面'}
                            </span>
                            <div className="masks-rail-badges">
                              {entry.isNew && <span className="pill warn">新建</span>}
                              {hasItemErr && <span className="dirty-dot" title="字段校验未通过" />}
                            </div>
                          </div>
                          <span className="file-item-path mono">{m.id || '(待填写 id)'}</span>
                          <div className="masks-rail-meta">
                            <span className={m.enabled ? 'ok-text' : 'muted'}>
                              {m.enabled ? '启用' : '停用'}
                            </span>
                            <span>·</span>
                            <span>{m.capture ? '自动采集' : '不采集'}</span>
                            <span>·</span>
                            <span>{m.dream ? '梦境提炼' : '不提炼'}</span>
                          </div>
                          {channels.length > 0 && (
                            <div className="masks-rail-bindings">
                              {channels.map((ch) => (
                                <span key={ch.key} className="chip">{ch.key}</span>
                              ))}
                            </div>
                          )}
                        </button>
                      );
                    })}
                  </div>
                </aside>

                <section className="panel persona-file-pane">
                  {!selectedEntry ? (
                    <span className="muted">请选择或新建一张假面。</span>
                  ) : (
                    <>
                      <div className="file-pane-head">
                        <div>
                          <div className="file-pane-title-row">
                            <h3>{selectedEntry.mask.name.trim() || '未命名假面'}</h3>
                            <code className="mono muted">{selectedEntry.mask.id || '—'}</code>
                            {selectedEntry.isNew ? (
                              <span className="pill warn">新建草稿（保存后 ID 锁定）</span>
                            ) : (
                              <span className="pill">已有假面 · ID 不可改/删</span>
                            )}
                            {boundChannelsFor(selectedEntry.mask.id).map((ch) => (
                              <span key={ch.key} className="pill ok">已绑定 {ch.label}</span>
                            ))}
                          </div>
                          <p className="muted" style={{ margin: '4px 0 0', fontSize: 13 }}>
                            配置此假面对外表达风格、启用状态与记忆边界；仅该假面绑定受众可见此风格设定。
                          </p>
                        </div>
                        {selectedEntry.isNew && (
                          <button
                            type="button"
                            className="btn-ghost"
                            onClick={() => handleCancelNewMask(selectedEntry.clientKey)}
                          >
                            取消新增
                          </button>
                        )}
                      </div>

                      <div className="mode-form-row-2">
                        <label className="rule-field">
                          <span>
                            假面 ID {selectedEntry.isNew ? '(必填，仅小写字母/数字/_/-，2–32 位)' : '(只读)'}
                          </span>
                          <input
                            type="text"
                            className="mono"
                            value={selectedEntry.mask.id}
                            disabled={!selectedEntry.isNew}
                            readOnly={!selectedEntry.isNew}
                            maxLength={32}
                            placeholder="例如: work_coach"
                            onChange={(e) => {
                              const nextId = e.target.value;
                              const prevId = selectedEntry.mask.id.trim();
                              updateSelectedMask({ id: nextId });
                              if (selectedEntry.isNew && prevId) {
                                setBindings((prev) => ({
                                  aurabot: prev.aurabot === prevId ? nextId.trim() : prev.aurabot,
                                  hakimipara: prev.hakimipara === prevId ? nextId.trim() : prev.hakimipara,
                                }));
                              }
                            }}
                          />
                          {selectedIndex >= 0 && validation.maskErrors[selectedIndex]?.id && (
                            <small className="masks-field-err">
                              {validation.maskErrors[selectedIndex].id}
                            </small>
                          )}
                        </label>

                        <label className="rule-field" style={{ gridColumn: 'span 2' }}>
                          <div className="masks-label-row">
                            <span>假面名称 (1–{MASK_NAME_MAX} 字符)</span>
                            <small className="mono muted">
                              {runeCount(selectedEntry.mask.name.trim())} / {MASK_NAME_MAX}
                            </small>
                          </div>
                          <input
                            type="text"
                            value={selectedEntry.mask.name}
                            maxLength={MASK_NAME_MAX}
                            placeholder="例如: 大肥鱼"
                            onChange={(e) => updateSelectedMask({ name: e.target.value })}
                          />
                          {selectedIndex >= 0 && validation.maskErrors[selectedIndex]?.name && (
                            <small className="masks-field-err">
                              {validation.maskErrors[selectedIndex].name}
                            </small>
                          )}
                        </label>
                      </div>

                      <label className="rule-field">
                        <div className="masks-label-row">
                          <span>假面风格与受众隔离说明 (style · 1–{MASK_STYLE_MAX} 字符)</span>
                          <small className="mono muted">
                            {runeCount(selectedEntry.mask.style.trim())} / {MASK_STYLE_MAX}
                          </small>
                        </div>
                        <textarea
                          rows={6}
                          maxLength={MASK_STYLE_MAX}
                          value={selectedEntry.mask.style}
                          placeholder="描述该假面的语言风格、性格侧写，以及针对其受众的信息隔离边界…"
                          onChange={(e) => updateSelectedMask({ style: e.target.value })}
                        />
                        {selectedIndex >= 0 && validation.maskErrors[selectedIndex]?.style && (
                          <small className="masks-field-err">
                            {validation.maskErrors[selectedIndex].style}
                          </small>
                        )}
                      </label>

                      <div className="masks-toggles-grid" role="group" aria-label="假面能力与隔离开关">
                        <label className={`masks-toggle-card${selectedEntry.mask.enabled ? ' on' : ''}`}>
                          <div className="masks-toggle-top">
                            <input
                              type="checkbox"
                              checked={selectedEntry.mask.enabled}
                              onChange={(e) => updateSelectedMask({ enabled: e.target.checked })}
                            />
                            <strong>启用假面 (enabled)</strong>
                          </div>
                          <span className="muted">
                            关闭后该假面处于停用状态，外部渠道绑定不会激活此假面。
                          </span>
                        </label>

                        <label className={`masks-toggle-card${selectedEntry.mask.capture ? ' on' : ''}`}>
                          <div className="masks-toggle-top">
                            <input
                              type="checkbox"
                              checked={selectedEntry.mask.capture}
                              onChange={(e) => updateSelectedMask({ capture: e.target.checked })}
                            />
                            <strong>自动采集 (capture)</strong>
                          </div>
                          <span className="muted">
                            开启后，已送达的主人私聊可写入薇塔的个人记忆。关闭时仍可按权限召回。
                          </span>
                        </label>

                        <label className={`masks-toggle-card${selectedEntry.mask.dream ? ' on' : ''}`}>
                          <div className="masks-toggle-top">
                            <input
                              type="checkbox"
                              checked={selectedEntry.mask.dream}
                              onChange={(e) => updateSelectedMask({ dream: e.target.checked })}
                            />
                            <strong>参加梦境提炼 (dream)</strong>
                          </div>
                          <span className="muted">
                            额外筛选私聊经验供人工提炼。无需等待做梦即可回忆共同经历。
                          </span>
                        </label>
                      </div>

                      {!validation.valid && (
                        <div className="editor-alert err">
                          <strong>请先修正以下校验问题：</strong>
                          <ul className="masks-err-list">
                            {validation.errors.map((msg, i) => (
                              <li key={i}>{msg}</li>
                            ))}
                          </ul>
                        </div>
                      )}

                      <div className="persona-save-bar">
                        <div className="save-options">
                          <span className="muted" style={{ fontSize: 13 }}>
                            {hasChanges
                              ? '将整份提交当前假面列表与渠道绑定至 PUT /admin/api/masks。'
                              : '当前草稿与服务端配置一致。'}
                          </span>
                        </div>
                        <div className="save-actions">
                          <button
                            type="button"
                            className="btn-ghost"
                            disabled={!hasChanges || saving}
                            onClick={handleDiscard}
                          >
                            还原更改
                          </button>
                          <button
                            type="button"
                            className="btn-ink"
                            disabled={!hasChanges || !validation.valid || saving}
                            onClick={() => void handleSave()}
                          >
                            {saving ? '保存中…' : '保存假面与绑定'}
                          </button>
                        </div>
                      </div>
                    </>
                  )}
                </section>
              </div>
            </>
          )}

        </>
      )}
      {!isIncognito && (
          <section ref={lessonsSection} className="panel masks-lessons-section" aria-label="假面课业审核">
            <div className="masks-lessons-head">
              <div>
                <div className="tool-card-title-row">
                  <h3>假面课业 · 梦境提炼</h3>
                  <code className="mono muted">{canManageMasks ? '管理员' : '待审课业'}</code>
                </div>
                <p className="muted" style={{ margin: '6px 0 0', fontSize: 13 }}>
                  候选只来自主动开启「参加梦境提炼」的假面私聊。采纳前请提炼
                  <strong>不同于原文、无隐私、可跨假面复用的经验（{MASK_LESSON_MIN}–{MASK_LESSON_MAX} 字符）</strong>
                  。仅在同一主人私聊且做梦已采纳时生效，管理员可撤回。
                </p>
              </div>
              <button
                type="button"
                className="btn-ghost"
                onClick={() => void loadLessons()}
                disabled={lessonsLoading || busyLessonId !== ''}
              >
                {lessonsLoading ? '刷新中…' : '刷新提案'}
              </button>
            </div>

            {canManageMasks && <div className="masks-lesson-filters" role="group" aria-label="梦境提炼状态筛选">
              {(
                [
                  ['all', `全部 (${lessonCounts.all})`],
                  ['pending', `待审核 (${lessonCounts.pending})`],
                  ['approved', `已采纳 (${lessonCounts.approved})`],
                  ['rejected', `已驳回 (${lessonCounts.rejected})`],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  className={`seg-btn${lessonFilter === key ? ' active' : ''}`}
                  onClick={() => setLessonFilter(key)}
                >
                  {label}
                </button>
              ))}
            </div>}

            {lessonsErr && <div className="editor-alert err">{lessonsErr}</div>}
            {lessonsToast && <div className="editor-alert ok">{lessonsToast}</div>}

            {lessonsLoading && lessons.length === 0 ? (
              <p className="muted" style={{ margin: 0, fontSize: 13 }}>正在读取梦境提炼候选提案…</p>
            ) : filteredLessons.length === 0 ? (
              <div className="masks-lesson-empty">
                <span className="muted">
                  {lessons.length === 0
                    ? '暂无来自开启「参加梦境提炼」假面的私聊候选提案。'
                    : '当前筛选状态下暂无提炼提案。'}
                </span>
              </div>
            ) : (
              <div className="masks-lessons-list">
                {filteredLessons.map((item) => {
                  const maskInfo = maskById.get(item.mask_id);
                  const isPending = item.status === 'pending';
                  const draft = lessonDrafts[item.id] ?? '';
                  const cleanDraft = draft.trim();
                  const approveErr = isPending ? validateMaskLessonApproval(draft, item.summary) : null;
                  const isBusy = busyLessonId === item.id;
                  const statusTone =
                    item.status === 'approved'
                      ? 'ok'
                      : item.status === 'pending'
                        ? 'warn'
                        : '';

                  return (
                    <article key={item.id} className="mask-lesson-card">
                      <div className="mask-lesson-head">
                        <div className="tool-card-title-row">
                          <span className={`pill ${statusTone}`}>
                            {LESSON_STATUS_LABEL[item.status] ?? item.status} ({item.status})
                          </span>
                          <span className="pill">
                            假面：<b>{maskInfo?.name || item.mask_id}</b>
                            <code className="mono">({item.mask_id})</code>
                          </span>
                          {item.kind && <span className="pill mono">{item.kind}</span>}
                          <code className="mono muted">{item.id}</code>
                        </div>
                        <span className="muted" style={{ fontSize: 12 }}>
                          仅相同主人私聊且做梦已采纳时生效
                        </span>
                      </div>

                      <div className="mask-lesson-block">
                        <span className="masks-sub-label">私聊候选原文（仅供人工核对，绝不自动填入经验）</span>
                        <div className="mask-lesson-summary">{item.summary || '（无原文摘要）'}</div>
                      </div>

                      {isPending ? (
                        <label className="rule-field">
                          <div className="masks-label-row">
                            <span>
                              管理员手写提炼经验（无隐私、可跨假面复用、不同于原文，{MASK_LESSON_MIN}–{MASK_LESSON_MAX} 字符）
                            </span>
                            <small className="mono muted">
                              {runeCount(cleanDraft)} / {MASK_LESSON_MAX}
                            </small>
                          </div>
                          <textarea
                            rows={3}
                            maxLength={MASK_LESSON_MAX}
                            value={draft}
                            placeholder="请手动提炼为抽象、去隐私、可跨假面复用的经验规则（10–500 字符）…"
                            onChange={(e) => {
                              const val = e.target.value;
                              setLessonDrafts((prev) => ({ ...prev, [item.id]: val }));
                              setLessonsErr('');
                              setLessonsToast('');
                            }}
                          />
                          {approveErr && (
                            <small className="masks-field-warn">{approveErr}</small>
                          )}
                        </label>
                      ) : (
                        <div className="mask-lesson-block">
                          <span className="masks-sub-label">
                            {item.status === 'approved' ? '已采纳的跨假面复用经验' : '已驳回状态（不生效）'}
                          </span>
                          <div className="mask-lesson-summary">
                            {item.lesson || (item.status === 'rejected' ? '（已驳回，无生效经验）' : '（无内容）')}
                          </div>
                        </div>
                      )}

                      <div className="mask-lesson-actions">
                        {item.status === 'pending' && (
                          <>
                            <button
                              type="button"
                              className="btn-ghost"
                              disabled={isBusy || busyLessonId !== ''}
                              onClick={() => void handleReviewLesson(item, 'rejected')}
                            >
                              {isBusy ? '提交中…' : '驳回 (rejected)'}
                            </button>
                            <button
                              type="button"
                              className="btn-ink"
                              disabled={Boolean(approveErr) || isBusy || busyLessonId !== ''}
                              onClick={() => void handleReviewLesson(item, 'approved')}
                            >
                              {isBusy ? '提交中…' : '采纳提炼 (approved)'}
                            </button>
                          </>
                        )}

                        {canManageMasks && item.status === 'approved' && (
                          <button
                            type="button"
                            className="btn-seal"
                            disabled={isBusy || busyLessonId !== ''}
                            onClick={() => void handleReviewLesson(item, 'rejected')}
                          >
                            {isBusy ? '撤回中…' : '撤回为已驳回 (rejected)'}
                          </button>
                        )}
                      </div>
                    </article>
                  );
                })}
              </div>
            )}
          </section>
      )}
    </div>
  );
}
