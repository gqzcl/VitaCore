import React, { useState } from 'react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { KBCategory, KBDeleteCategoryResult, KBWritePolicy } from '../api/types';
import { readKBFieldSchema } from '../utils/kbSchema';
import { ConfirmDialog } from './ConfirmDialog';
import { ErrorNotice } from './ErrorNotice';
import { StatusBadge } from './StatusBadge';

interface KBCategoryManagerProps {
  client: VitaCoreMcpClient;
  tenant?: string;
  categories: KBCategory[];
  schemaSupported: boolean;
  onChanged: (removedSlug?: string, targetSlug?: string) => void;
}

const EMPTY_CATEGORY = { slug: '', code_prefix: '', name: '', description: '', schema: '[]', policy: 'direct' as KBWritePolicy };

export function KBCategoryManager({ client, tenant, categories, schemaSupported, onChanged }: KBCategoryManagerProps) {
  const [draft, setDraft] = useState(EMPTY_CATEGORY);
  const [editing, setEditing] = useState(false);
  const [source, setSource] = useState('');
  const [target, setTarget] = useState('');
  const [renumber, setRenumber] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [message, setMessage] = useState('');
  const selected = categories.find((category) => category.slug === source);

  const selectCategory = (category: KBCategory) => {
    setEditing(true);
    setDraft({
      slug: category.slug, code_prefix: category.code_prefix, name: category.name,
      description: category.description, schema: JSON.stringify(category.field_schema ?? [], null, 2),
      policy: category.agent_write_policy || 'direct',
    });
    setSource(category.slug);
    setTarget('');
    setRenumber(false);
    setError(null);
  };

  const save = async (event: React.FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError(null);
    setMessage('');
    try {
      const schema = readKBFieldSchema(draft.schema);
      if (!schemaSupported && (schema.length > 0 || draft.policy !== 'direct')) {
        throw new Error('当前 MCP 未开放分类字段或 Agent 写入策略。');
      }
      const { result } = await client.callTool<KBCategory>('kb_upsert_category', {
        tenant_id: tenant,
        slug: draft.slug.trim(),
        code_prefix: draft.code_prefix.trim() || undefined,
        name: draft.name.trim(),
        description: draft.description.trim(),
        ...(schemaSupported && { field_schema: schema, agent_write_policy: draft.policy }),
      }, { keepEmptyArgs: ['field_schema'] });
      selectCategory(result);
      setMessage(`已保存分类 ${result.name}（${result.code_prefix}）。`);
      onChanged();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!selected) return;
    setBusy(true);
    setError(null);
    setMessage('');
    try {
      const { result } = await client.callTool<KBDeleteCategoryResult>('kb_delete_category', {
        tenant_id: tenant, slug: source, target_slug: target || undefined, renumber: Boolean(target) && renumber,
      });
      if (draft.slug === source) {
        setDraft(EMPTY_CATEGORY);
        setEditing(false);
      }
      setSource('');
      setTarget('');
      setRenumber(false);
      setMessage(result.target_slug
        ? `已合并 ${result.deleted_slug} → ${result.target_slug}，迁移 ${result.migrated_records} 条档案，创建 ${result.aliases_created} 个编号别名。`
        : `已删除分类 ${result.deleted_slug}。`);
      onChanged(result.deleted_slug, result.target_slug);
    } catch (err) {
      setError(err);
    } finally {
      setConfirm(false);
      setBusy(false);
    }
  };

  return (
    <section className="vc-card vc-kb-management" aria-labelledby="kb-category-title">
      <div className="vc-card__head">
        <h3 className="vc-card__title" id="kb-category-title">分类管理</h3>
        <button
          type="button"
          className="vc-btn vc-btn--secondary vc-btn--sm"
          disabled={busy}
          onClick={() => { setDraft(EMPTY_CATEGORY); setEditing(false); setError(null); }}
        >
          新建分类
        </button>
      </div>
      <ErrorNotice error={error} title="分类操作失败" />
      {message && <div className="vc-alert vc-alert--ok" role="status">{message}</div>}
      <div className="vc-table-wrap">
        <table className="vc-table vc-table--compact">
          <thead><tr><th>编号前缀</th><th>分类</th><th>档案</th><th>Agent 写入策略</th><th>操作</th></tr></thead>
          <tbody>
            {categories.map((category) => (
              <tr key={category.category_id}>
                <td><code className="vc-kb-code">{category.code_prefix}</code></td>
                <td>{category.name} <span className="vc-muted">{category.slug}</span></td>
                <td>{category.record_count}</td>
                <td><StatusBadge status={category.agent_write_policy || 'direct'} /></td>
                <td>
                  <button type="button" className="vc-btn vc-btn--ghost vc-btn--sm" disabled={busy} onClick={() => selectCategory(category)}>
                    编辑 <span className="vc-visually-hidden">{category.name}</span>
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <form onSubmit={save} className="vc-kb-management">
        <fieldset className="vc-kb-fieldset" disabled={busy}>
          <legend>{editing ? '编辑分类' : '新建分类'}</legend>
          <div className="vc-form-grid">
            <label className="vc-field"><span className="vc-field-label">分类标识</span>
              <input className="vc-input" value={draft.slug} readOnly={editing} required onChange={(event) => setDraft({ ...draft, slug: event.target.value })} />
            </label>
            <label className="vc-field"><span className="vc-field-label">编号前缀</span>
              <input className="vc-input" value={draft.code_prefix} placeholder="TECH" onChange={(event) => setDraft({ ...draft, code_prefix: event.target.value.toUpperCase() })} />
            </label>
            <label className="vc-field"><span className="vc-field-label">分类名称</span>
              <input className="vc-input" value={draft.name} required onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
            </label>
            <label className="vc-field"><span className="vc-field-label">分类说明</span>
              <input className="vc-input" value={draft.description} onChange={(event) => setDraft({ ...draft, description: event.target.value })} />
            </label>
            <label className="vc-field"><span className="vc-field-label">Agent 写入策略</span>
              <select className="vc-select" value={draft.policy} disabled={!schemaSupported} onChange={(event) => setDraft({ ...draft, policy: event.target.value as KBWritePolicy })}>
                <option value="direct">直接写入</option>
                <option value="pending_review">等待人工审核</option>
              </select>
            </label>
          </div>
          <label className="vc-field">
            <span className="vc-field-label">字段模板 JSON</span>
            <textarea
              className="vc-textarea vc-textarea--mono" value={draft.schema} disabled={!schemaSupported}
              onChange={(event) => setDraft({ ...draft, schema: event.target.value })}
              placeholder='[{"key":"owner","label":"负责人","type":"text","required":true}]'
            />
          </label>
          <p className="vc-small vc-muted">
            {schemaSupported
              ? '支持 text、enum、url、date、number。enum 使用 options 数组，必填项使用 required。'
              : '当前 MCP 版本未开放字段模板和写入策略。'}
          </p>
          <div className="vc-actions">
            <button type="submit" className="vc-btn vc-btn--primary">{busy ? '处理中…' : '保存分类'}</button>
          </div>
        </fieldset>
      </form>
      <fieldset className="vc-kb-fieldset" disabled={busy}>
        <legend>删除或合并分类</legend>
        <div className="vc-form-grid">
          <label className="vc-field"><span className="vc-field-label">来源分类</span>
            <select className="vc-select" value={source} onChange={(event) => { setSource(event.target.value); setTarget(''); setRenumber(false); }}>
              <option value="">选择分类</option>
              {categories.map((category) => <option key={category.slug} value={category.slug}>{category.name}</option>)}
            </select>
          </label>
          <label className="vc-field"><span className="vc-field-label">迁移至</span>
            <select className="vc-select" value={target} disabled={!selected} onChange={(event) => { setTarget(event.target.value); setRenumber(false); }}>
              <option value="">删除空分类</option>
              {categories.filter((category) => category.slug !== source).map((category) => <option key={category.slug} value={category.slug}>{category.name}</option>)}
            </select>
          </label>
        </div>
        {target && (
          <label className="vc-kb-check">
            <input type="checkbox" checked={renumber} onChange={(event) => setRenumber(event.target.checked)} />
            按目标分类重新编号并保留旧编号别名
          </label>
        )}
        <div className="vc-actions">
          <button type="button" className="vc-btn vc-btn--danger" disabled={!selected || (!target && selected.record_count > 0)} onClick={() => setConfirm(true)}>
            {target ? '合并分类' : '删除空分类'}
          </button>
          {!target && selected && selected.record_count > 0 && <span className="vc-small vc-muted">请选择接收档案的目标分类。</span>}
        </div>
      </fieldset>
      <ConfirmDialog
        open={confirm}
        title={target ? '合并分类' : '删除空分类'}
        actionLabel={target ? '确认合并' : '确认删除'}
        impactItems={[
          `来源分类 ${selected?.name ?? source}`,
          target ? `将档案迁移至 ${target}，随后删除来源分类。` : '删除选定分类。',
          ...(target && renumber ? ['生成新编号，旧编号作为别名保留。'] : []),
        ]}
        busy={busy}
        danger
        onConfirm={() => void remove()}
        onCancel={() => setConfirm(false)}
      />
    </section>
  );
}
