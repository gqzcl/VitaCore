import React, { useState } from 'react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { KBCategory, KBExportBundle, KBImportResult } from '../api/types';
import { KBImportBundleInput, makeKBMarkdownBundle, readKBJsonBundle, readKBMarkdownBundle } from '../utils/kbBundle';
import { ErrorNotice } from './ErrorNotice';
import { ConfirmDialog } from './ConfirmDialog';
import { KBModal } from './KBModal';

interface KBBundleModalProps {
  client: VitaCoreMcpClient;
  tenant?: string;
  categories: KBCategory[];
  initialCategory: string;
  onClose: () => void;
  onImported: () => void;
}

const IMPORT_ACTIONS = { created: '新建', updated: '更新', skipped: '跳过', error: '失败' };
type ConflictPolicy = 'skip' | 'update' | 'new_code';

function downloadBundle(bundle: KBExportBundle, format: KBExportBundle['format']) {
  const markdown = format === 'markdown';
  const contents = markdown ? makeKBMarkdownBundle(bundle) : JSON.stringify(bundle, null, 2);
  const url = URL.createObjectURL(new Blob([contents], { type: markdown ? 'text/markdown;charset=utf-8' : 'application/json;charset=utf-8' }));
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = `vitacore-archives.${markdown ? 'md' : 'json'}`;
  document.body.append(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function KBBundleModal({ client, tenant, categories, initialCategory, onClose, onImported }: KBBundleModalProps) {
  const [tab, setTab] = useState<'export' | 'import'>('export');
  const [exportFormat, setExportFormat] = useState<KBExportBundle['format']>('json');
  const [category, setCategory] = useState(initialCategory);
  const [includeDeleted, setIncludeDeleted] = useState(false);
  const [inputFormat, setInputFormat] = useState<'json' | 'markdown'>('json');
  const [paste, setPaste] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  const [conflict, setConflict] = useState<ConflictPolicy>('skip');
  const [preview, setPreview] = useState<{ input: KBImportBundleInput; result: KBImportResult } | null>(null);
  const [receipt, setReceipt] = useState<KBImportResult | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [confirmImport, setConfirmImport] = useState(false);

  const invalidatePreview = () => {
    setPreview(null);
    setReceipt(null);
    setError(null);
  };

  const exportArchive = async (event: React.FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      const { result } = await client.callTool<KBExportBundle>('kb_export_bundle', {
        tenant_id: tenant, category_slug: category || undefined, format: exportFormat, include_deleted: includeDeleted,
      });
      downloadBundle(result, exportFormat);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const importArchive = async (dryRun: boolean) => {
    if (busy || (!dryRun && !preview)) return;
    setBusy(true);
    setError(null);
    if (dryRun) {
      setPreview(null);
      setReceipt(null);
    }
    try {
      const documents = dryRun ? await Promise.all(files.map((file) => file.text())) : [];
      const input = !dryRun && preview ? preview.input : inputFormat === 'json'
        ? readKBJsonBundle(documents[0] ?? paste)
        : { items: [...readKBMarkdownBundle(paste), ...documents.flatMap((document, index) => readKBMarkdownBundle(document, files[index].name))] };
      if (!input.items.length && !input.categories?.length) throw new Error('导入包中没有档案或分类。');
      const { result } = await client.callTool<KBImportResult>('kb_import_bundle', {
        tenant_id: tenant, ...input, on_conflict: conflict, dry_run: dryRun, actor: 'web_admin',
      }, { keepEmptyArgs: ['items'] });
      if (dryRun) setPreview({ input, result });
      else {
        setPreview(null);
        setReceipt(result);
        onImported();
      }
    } catch (err) {
      // Once apply is attempted, require a fresh preview before another request.
      if (!dryRun) setPreview(null);
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const result = receipt ?? preview?.result;

  return (
    <KBModal title="导入与导出" onClose={onClose} busy={busy} className="vc-kb-bundle">
      <div className="vc-modal__body">
        <div className="vc-actions" role="group" aria-label="档案包操作">
          <button type="button" className="vc-tab" aria-pressed={tab === 'export'} disabled={busy} onClick={() => { setTab('export'); setError(null); }}>导出档案</button>
          <button type="button" className="vc-tab" aria-pressed={tab === 'import'} disabled={busy} onClick={() => { setTab('import'); setError(null); }}>导入档案</button>
        </div>
        <ErrorNotice error={error} title="档案包操作失败" />
        {tab === 'export' ? (
          <form className="vc-kb-management" onSubmit={exportArchive}>
            <div className="vc-form-grid">
              <label className="vc-field"><span className="vc-field-label">导出格式</span>
                <select className="vc-select" value={exportFormat} disabled={busy} onChange={(event) => setExportFormat(event.target.value as KBExportBundle['format'])}>
                  <option value="json">JSON</option>
                  <option value="markdown">Markdown</option>
                </select>
              </label>
              <label className="vc-field"><span className="vc-field-label">分类</span>
                <select className="vc-select" value={category} disabled={busy} onChange={(event) => setCategory(event.target.value)}>
                  <option value="">全部分类</option>
                  {categories.map((item) => <option key={item.slug} value={item.slug}>{item.name}</option>)}
                </select>
              </label>
            </div>
            <label className="vc-kb-check"><input type="checkbox" checked={includeDeleted} disabled={busy} onChange={(event) => setIncludeDeleted(event.target.checked)} />包含回收站档案</label>
            <div className="vc-actions"><button type="submit" className="vc-btn vc-btn--primary" disabled={busy}>{busy ? '正在导出…' : '下载档案包'}</button></div>
          </form>
        ) : (
          <form className="vc-kb-management" onSubmit={(event) => { event.preventDefault(); void importArchive(true); }}>
            <div className="vc-form-grid">
              <label className="vc-field"><span className="vc-field-label">导入格式</span>
                <select
                  className="vc-select" value={inputFormat} disabled={busy}
                  onChange={(event) => { setInputFormat(event.target.value as 'json' | 'markdown'); setFiles([]); setPaste(''); invalidatePreview(); }}
                >
                  <option value="json">JSON 包</option>
                  <option value="markdown">Markdown 文档</option>
                </select>
              </label>
              <label className="vc-field"><span className="vc-field-label">已有编号的处理方式</span>
                <select className="vc-select" value={conflict} disabled={busy} onChange={(event) => { setConflict(event.target.value as ConflictPolicy); invalidatePreview(); }}>
                  <option value="skip">跳过</option>
                  <option value="update">更新原档案</option>
                  <option value="new_code">分配新编号</option>
                </select>
              </label>
            </div>
            <label className="vc-field">
              <span className="vc-field-label">上传 {inputFormat === 'json' ? '.json' : '.md 文件（可多选）'}</span>
              <input
                key={inputFormat}
                type="file" className="vc-input"
                accept={inputFormat === 'json' ? '.json,application/json' : '.md,.markdown,text/markdown'}
                multiple={inputFormat === 'markdown'} disabled={busy}
                onChange={(event) => {
                  setFiles(Array.from(event.target.files ?? []));
                  if (inputFormat === 'json' && event.target.files?.length) setPaste('');
                  invalidatePreview();
                }}
              />
            </label>
            {files.length > 0 && <p className="vc-small vc-muted">{files.map((file) => file.name).join('、')}</p>}
            <label className="vc-field">
              <span className="vc-field-label">粘贴 {inputFormat === 'json' ? 'JSON' : 'Markdown'}</span>
              <textarea
                className="vc-textarea vc-textarea--mono" rows={6} value={paste} disabled={busy || (inputFormat === 'json' && files.length > 0)}
                onChange={(event) => { setPaste(event.target.value); invalidatePreview(); }}
              />
            </label>
            <p className="vc-small vc-muted">导入支持档案字段和通用关联。历史版本、时间线、删除状态和关联类型需在原档案库中查阅。</p>
            <div className="vc-actions">
              <button type="submit" className="vc-btn vc-btn--secondary" disabled={busy || (!paste.trim() && !files.length)}>预览导入</button>
              <button type="button" className="vc-btn vc-btn--primary" disabled={busy || !preview || !preview.result.dry_run} onClick={() => setConfirmImport(true)}>应用导入</button>
              {busy && <span role="status" className="vc-muted">正在处理档案包…</span>}
            </div>
            {result && (
              <section className="vc-kb-import-receipt" aria-live="polite">
                <h4 className="vc-card__title">{result.dry_run ? '导入预览' : '导入结果'}</h4>
                <div className="vc-meta-row">
                  <span>分类 {result.categories_upserted}</span><span>新建 {result.created}</span>
                  <span>更新 {result.updated}</span><span>跳过 {result.skipped}</span><span>失败 {result.failed}</span>
                </div>
                {(result.items?.length ?? 0) > 0 && (
                  <ul className="vc-kb-import-items">
                    {result.items?.map((item) => (
                      <li key={item.index}>
                        <code className="vc-code-inline">{item.record_code || `#${item.index + 1}`}</code>
                        <span>{IMPORT_ACTIONS[item.action]} {item.error}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            )}
          </form>
        )}
      </div>
      <ConfirmDialog
        open={confirmImport}
        title="确认正式导入档案包"
        actionLabel="写入数据库"
        busy={busy}
        warningText="正式导入（dry_run = false）会直接写入数据库。若已配置 PAVO_ADMIN_API_KEY，必须使用人类管理员凭据。"
        impactItems={[
          `冲突策略：${conflict === 'skip' ? 'skip（跳过）' : conflict === 'update' ? 'update（更新）' : 'new_code（分配新编号）'}`,
          `导入分类：${preview?.input.categories?.length ?? 0} 个；档案条目：${preview?.input.items.length ?? 0} 条`,
          `目标租户：${tenant || '未指定（使用服务端默认租户）'}`,
        ]}
        onConfirm={() => { void importArchive(false).then(() => setConfirmImport(false)); }}
        onCancel={() => setConfirmImport(false)}
      />
    </KBModal>
  );
}
