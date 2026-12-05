import { useState } from 'react';
import type { VitaSource } from '../../api/source';
import type { KBCategory, KBExportBundle, KBImportResult, PersonaMode } from '../../api/types';
import { makeKBMarkdownBundle, readKBJsonBundle, readKBMarkdownBundle } from '../../lib/kbBundle';
import { ConfirmDialog } from '../ConfirmDialog';

interface BundleModalProps {
  open: boolean;
  source: VitaSource;
  mode: PersonaMode;
  categories: KBCategory[];
  onImported: (msg: string) => void;
  onClose: () => void;
}

export function BundleModal({ open, source, mode, categories, onImported, onClose }: BundleModalProps) {
  const [tab, setTab] = useState<'export' | 'import'>('export');
  const [expFormat, setExpFormat] = useState<'json' | 'markdown'>('json');
  const [expCat, setExpCat] = useState('');
  const [expStatus, setExpStatus] = useState('');
  const [expIncludeDeleted, setExpIncludeDeleted] = useState(false);
  const [expOutput, setExpOutput] = useState('');
  const [expBundle, setExpBundle] = useState<KBExportBundle | null>(null);

  const [impFormat, setImpFormat] = useState<'json' | 'markdown'>('json');
  const [impText, setImpText] = useState('');
  const [impFilename, setImpFilename] = useState<string | undefined>();
  const [onConflict, setOnConflict] = useState<'skip' | 'update' | 'new_code'>('skip');
  const [dryResult, setDryResult] = useState<KBImportResult | null>(null);
  const [confirmApply, setConfirmApply] = useState(false);

  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  if (!open) return null;

  const runExport = async () => {
    setBusy(true);
    setErr('');
    try {
      const b = await source.kbExportBundle({
        category_slug: expCat || undefined,
        status: expStatus || undefined,
        format: expFormat,
        include_deleted: expIncludeDeleted,
        mode,
      });
      setExpBundle(b);
      setExpOutput(expFormat === 'markdown' ? makeKBMarkdownBundle(b) : JSON.stringify(b, null, 2));
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const downloadExport = () => {
    if (!expOutput) return;
    const blob = new Blob([expOutput], { type: expFormat === 'markdown' ? 'text/markdown;charset=utf-8' : 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `vitacore-kb-${new Date().toISOString().slice(0, 10)}.${expFormat === 'markdown' ? 'md' : 'json'}`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const runImport = async (dryRun: boolean) => {
    setBusy(true);
    setErr('');
    try {
      const parsed =
        impFormat === 'json'
          ? readKBJsonBundle(impText)
          : { items: readKBMarkdownBundle(impText, impFilename) };
      if (!parsed.items.length) throw new Error('未解析出可导入的档案条目');
      const res = await source.kbImportBundle({
        categories: parsed.categories,
        items: parsed.items,
        on_conflict: onConflict,
        dry_run: dryRun,
      });
      setDryResult(res);
      if (!dryRun) {
        setConfirmApply(false);
        onImported(`导入完成：新增 ${res.created}、更新 ${res.updated}、跳过 ${res.skipped}、失败 ${res.failed}`);
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
      setConfirmApply(false);
    } finally {
      setBusy(false);
    }
  };

  const onFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setImpFilename(file.name);
    if (/\.md|markdown$/i.test(file.name)) setImpFormat('markdown');
    else setImpFormat('json');
    setImpText(await file.text());
    setDryResult(null);
  };

  return (
    <>
      <div className="modal-backdrop" role="presentation" onClick={() => !busy && onClose()}>
        <div
          className="modal-card modal-wide"
          role="dialog"
          aria-modal="true"
          aria-label="知识档案库批量导入导出"
          onClick={(e) => e.stopPropagation()}
        >
          <header className="modal-head">
            <div className="bundle-head-left">
              <h3>批量导入与导出</h3>
              <div className="seg">
                <button type="button" className={tab === 'export' ? 'on' : ''} onClick={() => setTab('export')}>
                  导出 Bundle
                </button>
                <button type="button" className={tab === 'import' ? 'on' : ''} onClick={() => setTab('import')}>
                  导入 Bundle
                </button>
              </div>
            </div>
            <button type="button" className="link" disabled={busy} onClick={onClose}>
              ×
            </button>
          </header>

          {tab === 'export' ? (
            <div className="kb-form">
              <div className="form-row-3">
                <label>
                  <span>格式</span>
                  <select value={expFormat} onChange={(e) => setExpFormat(e.target.value as 'json' | 'markdown')}>
                    <option value="json">JSON 完整快照</option>
                    <option value="markdown">Markdown + Frontmatter</option>
                  </select>
                </label>
                <label>
                  <span>限定分类</span>
                  <select value={expCat} onChange={(e) => setExpCat(e.target.value)}>
                    <option value="">全部分类</option>
                    {categories.map((c) => (
                      <option key={c.slug} value={c.slug}>{c.name}</option>
                    ))}
                  </select>
                </label>
                <label>
                  <span>限定状态</span>
                  <select value={expStatus} onChange={(e) => setExpStatus(e.target.value)}>
                    <option value="">全部状态</option>
                    <option value="active">active</option>
                    <option value="draft">draft</option>
                    <option value="deprecated">deprecated</option>
                    <option value="archived">archived</option>
                  </select>
                </label>
              </div>

              <div className="bundle-bar">
                <label className="chk-inline">
                  <input type="checkbox" checked={expIncludeDeleted} onChange={(e) => setExpIncludeDeleted(e.target.checked)} />
                  <span>包含回收站软删除记录</span>
                </label>
                <div className="bundle-btns">
                  <button type="button" className="btn-ink" disabled={busy} onClick={() => void runExport()}>
                    {busy ? '导出中…' : '生成导出'}
                  </button>
                  {expOutput && (
                    <button type="button" className="btn-ghost" onClick={downloadExport}>
                      下载文件
                    </button>
                  )}
                </div>
              </div>

              {expBundle && (
                <div className="small">
                  已导出 {expBundle.categories?.length ?? 0} 个分类、{expBundle.records?.length ?? 0} 篇档案（遵循当前模态域隔离）。
                </div>
              )}
              {expOutput && <textarea readOnly rows={11} className="mono" value={expOutput} />}
            </div>
          ) : (
            <div className="kb-form">
              <div className="form-row-3">
                <label>
                  <span>源格式</span>
                  <select value={impFormat} onChange={(e) => setImpFormat(e.target.value as 'json' | 'markdown')}>
                    <option value="json">JSON (ExportBundle / items)</option>
                    <option value="markdown">Markdown (+ Frontmatter)</option>
                  </select>
                </label>
                <label>
                  <span>编号冲突策略</span>
                  <select value={onConflict} onChange={(e) => setOnConflict(e.target.value as 'skip' | 'update' | 'new_code')}>
                    <option value="skip">skip · 跳过已有</option>
                    <option value="update">update · 覆盖更新</option>
                    <option value="new_code">new_code · 分配新编号</option>
                  </select>
                </label>
                <label>
                  <span>选择本地文件</span>
                  <input type="file" accept=".json,.md,.markdown" onChange={(e) => void onFile(e)} />
                </label>
              </div>

              <textarea
                rows={8}
                className="mono"
                value={impText}
                onChange={(e) => {
                  setImpText(e.target.value);
                  setDryResult(null);
                }}
                placeholder="粘贴 JSON 或 Markdown 内容，或上方上传文件…"
              />

              {dryResult && (
                <div className="dry-box">
                  <div className="sec-mini-h">
                    <span>{dryResult.dry_run ? '预检结果 (dry_run: true)' : '正式导入结果'}</span>
                    <span className="mono">
                      +{dryResult.created} 新增 · ~{dryResult.updated} 更新 · ={dryResult.skipped} 跳过 · !{dryResult.failed} 失败
                    </span>
                  </div>
                  {dryResult.items && dryResult.items.length > 0 && (
                    <ul className="dry-items">
                      {dryResult.items.slice(0, 12).map((it) => (
                        <li key={it.index}>
                          <code>{it.record_code || `#${it.index + 1}`}</code>
                          <span>{it.action}</span>
                          {it.error && <span className="red">{it.error}</span>}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              )}

              <div className="modal-foot">
                <button
                  type="button"
                  className="btn-ghost"
                  disabled={busy || !impText.trim()}
                  onClick={() => void runImport(true)}
                >
                  预检 (dry_run)
                </button>
                <button
                  type="button"
                  className="btn-ink"
                  disabled={busy || !impText.trim() || !dryResult?.dry_run}
                  title={!dryResult?.dry_run ? '请先执行 dry_run 预检' : undefined}
                  onClick={() => setConfirmApply(true)}
                >
                  正式写入导入
                </button>
              </div>
            </div>
          )}

          {err && <p className="err">{err}</p>}
        </div>
      </div>

      <ConfirmDialog
        open={confirmApply}
        danger
        busy={busy}
        title="确认正式导入知识档案"
        summary={`预计新增 ${dryResult?.created ?? 0} 条、更新 ${dryResult?.updated ?? 0} 条、跳过 ${dryResult?.skipped ?? 0} 条（冲突策略：${onConflict}）。需要管理员权限 PAVO_ADMIN_API_KEY。`}
        confirmLabel="确认正式导入"
        onConfirm={() => void runImport(false)}
        onCancel={() => setConfirmApply(false)}
      />
    </>
  );
}
