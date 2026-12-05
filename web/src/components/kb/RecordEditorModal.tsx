import { useEffect, useState } from 'react';
import type { VitaSource } from '../../api/source';
import type { KBCategory, KBFieldSchema, KBRecord, KBRecordWriteResult } from '../../api/types';
import { SCOPES } from '../../data/model';
import { KBMarkdown } from '../../lib/kbMarkdown';
import { readKBMetadata } from '../../lib/kbSchema';

interface RecordEditorModalProps {
  open: boolean;
  source: VitaSource;
  categories: KBCategory[];
  editing?: KBRecord | null;
  defaultCategory?: string;
  onSaved: (res: KBRecordWriteResult) => void;
  onClose: () => void;
}

export function RecordEditorModal({
  open,
  source,
  categories,
  editing,
  defaultCategory,
  onSaved,
  onClose,
}: RecordEditorModalProps) {
  const isEdit = Boolean(editing);
  const [categorySlug, setCategorySlug] = useState(defaultCategory || 'tech');
  const [recordCode, setRecordCode] = useState('');
  const [title, setTitle] = useState('');
  const [summary, setSummary] = useState('');
  const [status, setStatus] = useState('active');
  const [scopeDomain, setScopeDomain] = useState('knowledge');
  const [tagsText, setTagsText] = useState('');
  const [relatedText, setRelatedText] = useState('');
  const [body, setBody] = useState('');
  const [metaObj, setMetaObj] = useState<Record<string, unknown>>({});
  const [metaRaw, setMetaRaw] = useState('{}');
  const [showRawMeta, setShowRawMeta] = useState(false);
  const [changeNote, setChangeNote] = useState('');
  const [previewMd, setPreviewMd] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    if (!open) return;
    setErr('');
    setPreviewMd(false);
    setShowRawMeta(false);
    if (editing) {
      setCategorySlug(editing.category_slug);
      setRecordCode(editing.record_code);
      setTitle(editing.title);
      setSummary(editing.summary);
      setStatus(editing.status);
      setScopeDomain(editing.scope_domain);
      setTagsText((editing.tags ?? []).join(', '));
      setBody(editing.body_markdown ?? '');
      const m = editing.metadata ?? {};
      setMetaObj(m);
      setMetaRaw(JSON.stringify(m, null, 2));
      setRelatedText('');
      setChangeNote('');
    } else {
      setCategorySlug(defaultCategory || categories[0]?.slug || 'notes');
      setRecordCode('');
      setTitle('');
      setSummary('');
      setStatus('active');
      setScopeDomain('knowledge');
      setTagsText('');
      setRelatedText('');
      setBody('');
      setMetaObj({});
      setMetaRaw('{}');
      setChangeNote('');
    }
  }, [open, editing, defaultCategory, categories]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, busy, onClose]);

  if (!open) return null;

  const currentCat = categories.find((c) => c.slug === categorySlug);
  const schema: KBFieldSchema[] = currentCat?.field_schema ?? [];

  const setFieldVal = (key: string, val: string, type: KBFieldSchema['type']) => {
    const next = { ...metaObj };
    if (val === '') {
      delete next[key];
    } else if (type === 'number') {
      const n = Number(val);
      next[key] = Number.isFinite(n) ? n : val;
    } else {
      next[key] = val;
    }
    setMetaObj(next);
    setMetaRaw(JSON.stringify(next, null, 2));
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr('');
    try {
      const metadata = showRawMeta ? readKBMetadata(metaRaw) : metaObj;
      const tags = tagsText
        .split(/[,，]/)
        .map((t) => t.trim())
        .filter(Boolean);

      if (isEdit && editing) {
        const res = await source.kbUpdateRecord({
          record_code: editing.record_code,
          category_slug: categorySlug,
          title: title.trim(),
          summary: summary.trim(),
          body_markdown: body,
          tags,
          status,
          scope_domain: scopeDomain,
          metadata,
          change_note: changeNote.trim() || undefined,
          expected_version: editing.current_version,
        });
        onSaved(res);
      } else {
        const related_codes = relatedText
          .split(/[,，\s]+/)
          .map((c) => c.trim().toUpperCase())
          .filter(Boolean);
        const res = await source.kbCreateRecord({
          category_slug: categorySlug,
          record_code: recordCode.trim() || undefined,
          title: title.trim(),
          summary: summary.trim() || undefined,
          body_markdown: body,
          tags,
          status,
          scope_domain: scopeDomain,
          metadata,
          related_codes: related_codes.length ? related_codes : undefined,
          change_note: changeNote.trim() || undefined,
        });
        onSaved(res);
      }
      onClose();
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="modal-backdrop" role="presentation" onClick={() => !busy && onClose()}>
      <div
        className="modal-card modal-wide"
        role="dialog"
        aria-modal="true"
        aria-label={isEdit ? `编辑档案 ${editing?.record_code}` : '新建知识档案'}
        onClick={(e) => e.stopPropagation()}
      >
        <header className="modal-head">
          <div>
            <h3>{isEdit ? `编辑 ${editing?.record_code}（v${editing?.current_version}）` : '新建知识档案'}</h3>
            {currentCat?.agent_write_policy === 'pending_review' && (
              <span className="badge red">该分类已启用 pending_review 安全阀（非管理员写入将进提案队列）</span>
            )}
          </div>
          <button type="button" className="link" disabled={busy} onClick={onClose}>
            ×
          </button>
        </header>

        <form className="kb-form" onSubmit={submit}>
          <div className="form-row-3">
            <label>
              <span>分类</span>
              <select value={categorySlug} onChange={(e) => setCategorySlug(e.target.value)}>
                {categories.map((c) => (
                  <option key={c.slug} value={c.slug}>
                    {c.name} ({c.code_prefix})
                  </option>
                ))}
              </select>
            </label>
            {!isEdit && (
              <label>
                <span>编号（留空自动发号）</span>
                <input
                  value={recordCode}
                  onChange={(e) => setRecordCode(e.target.value)}
                  placeholder={`${currentCat?.code_prefix ?? 'NOTE'}-0001`}
                />
              </label>
            )}
            <label>
              <span>状态</span>
              <select value={status} onChange={(e) => setStatus(e.target.value)}>
                <option value="active">active · 生效中</option>
                <option value="draft">draft · 草稿</option>
                <option value="deprecated">deprecated · 已废弃</option>
                <option value="archived">archived · 归档</option>
              </select>
            </label>
            <label>
              <span>作用域 (MemDrift)</span>
              <select value={scopeDomain} onChange={(e) => setScopeDomain(e.target.value)}>
                {SCOPES.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.label} ({s.id})
                  </option>
                ))}
              </select>
            </label>
          </div>

          <label>
            <span>标题 *</span>
            <input required value={title} onChange={(e) => setTitle(e.target.value)} placeholder="一句话概括本篇档案" />
          </label>

          <label>
            <span>摘要</span>
            <input value={summary} onChange={(e) => setSummary(e.target.value)} placeholder="供渐进式检索列表显示的短摘要" />
          </label>

          <div className="form-row-2">
            <label>
              <span>标签（逗号分隔）</span>
              <input value={tagsText} onChange={(e) => setTagsText(e.target.value)} placeholder="pg18, pgvector, bitemporal" />
            </label>
            {!isEdit ? (
              <label>
                <span>关联档案编号（逗号分隔）</span>
                <input value={relatedText} onChange={(e) => setRelatedText(e.target.value)} placeholder="TECH-0001, PROJ-0001" />
              </label>
            ) : (
              <label>
                <span>变更备注</span>
                <input value={changeNote} onChange={(e) => setChangeNote(e.target.value)} placeholder="简述此次修订内容" />
              </label>
            )}
          </div>

          {schema.length > 0 && (
            <div className="schema-box">
              <div className="sec-mini-h">
                <span>分类结构化属性（field_schema）</span>
                <button type="button" className="link" onClick={() => setShowRawMeta((v) => !v)}>
                  {showRawMeta ? '切回表单属性' : '编辑 JSON'}
                </button>
              </div>
              {showRawMeta ? (
                <textarea rows={4} className="mono" value={metaRaw} onChange={(e) => setMetaRaw(e.target.value)} />
              ) : (
                <div className="form-row-3">
                  {schema.map((f) => {
                    const val = metaObj[f.key] === undefined ? '' : String(metaObj[f.key]);
                    return (
                      <label key={f.key}>
                        <span>{f.label}{f.required ? ' *' : ''}</span>
                        {f.type === 'enum' ? (
                          <select
                            required={f.required}
                            value={val}
                            onChange={(e) => setFieldVal(f.key, e.target.value, f.type)}
                          >
                            <option value="">（未选）</option>
                            {(f.options ?? []).map((o) => (
                              <option key={o} value={o}>{o}</option>
                            ))}
                          </select>
                        ) : (
                          <input
                            type={f.type === 'url' ? 'url' : f.type === 'date' ? 'date' : f.type === 'number' ? 'number' : 'text'}
                            required={f.required}
                            placeholder={f.placeholder}
                            value={val}
                            onChange={(e) => setFieldVal(f.key, e.target.value, f.type)}
                          />
                        )}
                      </label>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {schema.length === 0 && (
            <div className="schema-box">
              <div className="sec-mini-h">
                <span>扩展元数据 JSON（可选）</span>
                <button type="button" className="link" onClick={() => setShowRawMeta((v) => !v)}>
                  {showRawMeta ? '收起' : '展开 JSON'}
                </button>
              </div>
              {showRawMeta && (
                <textarea rows={3} className="mono" value={metaRaw} onChange={(e) => setMetaRaw(e.target.value)} />
              )}
            </div>
          )}

          <div className="md-editor">
            <div className="sec-mini-h">
              <span>正文 Markdown（支持 <code>[[CODE]]</code> 双链引用）</span>
              <div className="seg">
                <button type="button" className={!previewMd ? 'on' : ''} onClick={() => setPreviewMd(false)}>
                  写作
                </button>
                <button type="button" className={previewMd ? 'on' : ''} onClick={() => setPreviewMd(true)}>
                  预览
                </button>
              </div>
            </div>
            {previewMd ? (
              <div className="md-preview-box">
                <KBMarkdown content={body} />
              </div>
            ) : (
              <textarea
                rows={9}
                value={body}
                onChange={(e) => setBody(e.target.value)}
                placeholder="# 要点&#10;&#10;正文内容…… 可使用 [[TECH-0001]] 引用其它档案。"
              />
            )}
          </div>

          {!isEdit && (
            <label>
              <span>建档说明（可选）</span>
              <input value={changeNote} onChange={(e) => setChangeNote(e.target.value)} placeholder="初始归档" />
            </label>
          )}

          {err && <p className="err">{err}</p>}

          <div className="modal-foot">
            <button type="button" className="btn-ghost" disabled={busy} onClick={onClose}>
              取消
            </button>
            <button type="submit" className="btn-ink" disabled={busy || !title.trim()}>
              {busy ? '保存中…' : isEdit ? `保存为 v${(editing?.current_version ?? 1) + 1}` : '创建档案'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
