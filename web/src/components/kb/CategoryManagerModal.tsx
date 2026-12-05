import { useEffect, useState } from 'react';
import type { VitaSource } from '../../api/source';
import type { KBCategory, KBWritePolicy } from '../../api/types';
import { readKBFieldSchema } from '../../lib/kbSchema';
import { ConfirmDialog } from '../ConfirmDialog';

interface CategoryManagerModalProps {
  open: boolean;
  source: VitaSource;
  categories: KBCategory[];
  onUpdated: (msg: string) => void;
  onClose: () => void;
}

export function CategoryManagerModal({
  open,
  source,
  categories,
  onUpdated,
  onClose,
}: CategoryManagerModalProps) {
  const [selectedSlug, setSelectedSlug] = useState<string>('');
  const [slug, setSlug] = useState('');
  const [prefix, setPrefix] = useState('');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [policy, setPolicy] = useState<KBWritePolicy>('direct');
  const [schemaText, setSchemaText] = useState('[]');

  const [deleteTarget, setDeleteTarget] = useState('');
  const [renumber, setRenumber] = useState(true);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  const pickCategory = (c: KBCategory | null) => {
    setErr('');
    if (!c) {
      setSelectedSlug('');
      setSlug('');
      setPrefix('');
      setName('');
      setDescription('');
      setPolicy('direct');
      setSchemaText('[]');
      setDeleteTarget('');
      return;
    }
    setSelectedSlug(c.slug);
    setSlug(c.slug);
    setPrefix(c.code_prefix);
    setName(c.name);
    setDescription(c.description);
    setPolicy(c.agent_write_policy);
    setSchemaText(JSON.stringify(c.field_schema ?? [], null, 2));
    setDeleteTarget(categories.find((other) => other.slug !== c.slug)?.slug ?? '');
  };

  useEffect(() => {
    if (open) {
      pickCategory(categories[0] ?? null);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  if (!open) return null;

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr('');
    try {
      const field_schema = readKBFieldSchema(schemaText);
      const saved = await source.kbUpsertCategory({
        slug: slug.trim().toLowerCase(),
        code_prefix: prefix.trim().toUpperCase() || undefined,
        name: name.trim(),
        description: description.trim(),
        field_schema,
        agent_write_policy: policy,
      });
      onUpdated(`已保存分类 ${saved.name}（${saved.code_prefix} · ${saved.agent_write_policy}）`);
      setSelectedSlug(saved.slug);
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
    } finally {
      setBusy(false);
    }
  };

  const runDelete = async () => {
    if (!selectedSlug) return;
    setBusy(true);
    setErr('');
    try {
      const cat = categories.find((c) => c.slug === selectedSlug);
      const res = await source.kbDeleteCategory({
        slug: selectedSlug,
        target_slug: cat && cat.record_count > 0 ? deleteTarget || undefined : deleteTarget || undefined,
        renumber,
      });
      setConfirmDelete(false);
      onUpdated(
        `已删除分类 ${res.deleted_slug}${res.migrated_records ? `（迁移 ${res.migrated_records} 条档案，建立 ${res.aliases_created} 条别名）` : ''}`
      );
      pickCategory(null);
    } catch (e2) {
      setErr(e2 instanceof Error ? e2.message : String(e2));
      setConfirmDelete(false);
    } finally {
      setBusy(false);
    }
  };

  const selectedCat = categories.find((c) => c.slug === selectedSlug);

  return (
    <>
      <div className="modal-backdrop" role="presentation" onClick={() => !busy && onClose()}>
        <div
          className="modal-card modal-wide"
          role="dialog"
          aria-modal="true"
          aria-label="分类目录与安全阀管理"
          onClick={(e) => e.stopPropagation()}
        >
          <header className="modal-head">
            <div>
              <h3>分类目录、动态 Schema 与写入安全阀</h3>
              <p className="small">需要人类管理员凭据（<code>PAVO_ADMIN_API_KEY</code>）。Agent 无法修改分类策略。</p>
            </div>
            <button type="button" className="link" disabled={busy} onClick={onClose}>
              ×
            </button>
          </header>

          <div className="cat-mgr-grid">
            <aside className="cat-mgr-list">
              <button type="button" className="btn-ghost" onClick={() => pickCategory(null)}>
                + 新增分类
              </button>
              {categories.map((c) => (
                <button
                  type="button"
                  key={c.slug}
                  className={`cat-mgr-item ${selectedSlug === c.slug ? 'on' : ''}`}
                  onClick={() => pickCategory(c)}
                >
                  <div>
                    <b>{c.name}</b>
                    <code>{c.code_prefix} · {c.slug}</code>
                  </div>
                  <div className="cat-mgr-meta">
                    <span>{c.record_count} 篇</span>
                    {c.agent_write_policy === 'pending_review' && <span className="badge red">安全阀</span>}
                  </div>
                </button>
              ))}
            </aside>

            <form className="kb-form" onSubmit={save}>
              <div className="form-row-3">
                <label>
                  <span>Slug *</span>
                  <input
                    required
                    disabled={Boolean(selectedSlug)}
                    value={slug}
                    onChange={(e) => setSlug(e.target.value)}
                    placeholder="runbooks"
                  />
                </label>
                <label>
                  <span>发号前缀 *</span>
                  <input
                    required
                    disabled={Boolean(selectedCat && selectedCat.next_seq > 1)}
                    value={prefix}
                    onChange={(e) => setPrefix(e.target.value.toUpperCase())}
                    placeholder="RUN"
                  />
                </label>
                <label>
                  <span>Agent 写入策略</span>
                  <select value={policy} onChange={(e) => setPolicy(e.target.value as KBWritePolicy)}>
                    <option value="direct">direct · 允许直写</option>
                    <option value="pending_review">pending_review · 强制进提案审阅</option>
                  </select>
                </label>
              </div>

              <div className="form-row-2">
                <label>
                  <span>中文名称 *</span>
                  <input required value={name} onChange={(e) => setName(e.target.value)} placeholder="排障手册" />
                </label>
                <label>
                  <span>描述</span>
                  <input value={description} onChange={(e) => setDescription(e.target.value)} placeholder="分类用途说明" />
                </label>
              </div>

              <label>
                <span>动态字段模板 field_schema (JSON 数组)</span>
                <textarea rows={7} className="mono" value={schemaText} onChange={(e) => setSchemaText(e.target.value)} />
              </label>

              {err && <p className="err">{err}</p>}

              <div className="modal-foot">
                {selectedCat && (
                  <div className="merge-inline">
                    <select value={deleteTarget} onChange={(e) => setDeleteTarget(e.target.value)} aria-label="迁移目标分类">
                      <option value="">（仅删空分类）</option>
                      {categories
                        .filter((c) => c.slug !== selectedCat.slug)
                        .map((c) => (
                          <option key={c.slug} value={c.slug}>
                            迁移至 {c.name} ({c.code_prefix})
                          </option>
                        ))}
                    </select>
                    <label className="chk-inline">
                      <input type="checkbox" checked={renumber} onChange={(e) => setRenumber(e.target.checked)} />
                      <span>重编号并建旧编号别名</span>
                    </label>
                    <button type="button" className="btn-ghost red" disabled={busy} onClick={() => setConfirmDelete(true)}>
                      删除 / 合并分类
                    </button>
                  </div>
                )}
                <button type="submit" className="btn-ink" disabled={busy}>
                  {busy ? '保存中…' : selectedSlug ? '更新分类' : '创建分类'}
                </button>
              </div>
            </form>
          </div>
        </div>
      </div>

      <ConfirmDialog
        open={confirmDelete}
        danger
        busy={busy}
        title={`删除或合并分类「${selectedCat?.name ?? selectedSlug}」`}
        summary={
          selectedCat && selectedCat.record_count > 0
            ? `该分类下共有 ${selectedCat.record_count} 篇档案，将迁移至「${deleteTarget || '未选'}」${renumber ? '并按目标前缀重编号（保留旧编号别名重定向）' : ''}。`
            : '确认移除这个空分类目录。'
        }
        confirmLabel="确认执行"
        onConfirm={() => void runDelete()}
        onCancel={() => setConfirmDelete(false)}
      />
    </>
  );
}
