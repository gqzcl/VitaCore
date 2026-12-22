import { useEffect, useState } from 'react';
import type { VitaCtx } from '../App';
import type { ManagedModel, ModelEdit, ModelRevision } from '../api/types';
import { maskLabel, modelLines, modelScope } from '../lib/dreamReview';
import { formatDreamTimestamp } from '../lib/dreamRoom';

function Revision({ entry }: { entry: ModelRevision }) {
  return <div className="dream-meta">
    <span>第 {entry.version_no} 版 · {formatDreamTimestamp(entry.updated_at)}</span>
    {entry.dream_run_id
      ? <a className="link" href={`#/dream?run=${encodeURIComponent(entry.dream_run_id)}`}>查看来源梦境 ↗</a>
      : <span>{entry.origin === 'admin' ? '手动修改' : '已有记录'}</span>}
  </div>;
}

function Content({ entry }: { entry: ModelRevision }) {
  return <div className="model-text">
    {modelLines(entry.markdown_content, entry.title).map(({ heading, content }, i) =>
      heading ? <h3 key={i}>{content}</h3> : <p key={i}>{content}</p>)}
  </div>;
}

export function ModelsRoom({ ctx }: { ctx: VitaCtx }) {
  const run = new URLSearchParams(window.location.hash.split('?')[1]).get('run') || undefined;
  const { client, mode, tenantOverride } = ctx;
  const [items, setItems] = useState<ManagedModel[]>([]);
  const [selected, select] = useState('');
  const [query, search] = useState('');
  const [pinned, filter] = useState(false);
  const [edit, setEdit] = useState<ModelEdit>();
  const [refresh, reload] = useState(0);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  useEffect(() => {
    let active = true;
    setLoading(true);
    setError('');
    client.getModels(mode, tenantOverride || undefined, run)
      .then(result => { if (active) setItems(result.items ?? []); })
      .catch(e => { if (active) { setError(e.message); setItems([]); } })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [client, mode, tenantOverride, run, refresh]);

  const visible = items.filter(m => (!pinned || m.is_pinned_briefing) &&
    [m.title, m.markdown_content, modelScope(m.scope_domain), ...m.masks.map(maskLabel)]
      .some(t => t.toLowerCase().includes(query.trim().toLowerCase())));
  const page = visible.find(m => m.model_page_id === selected) ?? visible[0];
  const editing = edit?.title !== undefined;
  const save = async () => {
    if (!edit || busy) return;
    setBusy(true);
    setError('');
    try {
      await client.editModel(edit, mode, tenantOverride || undefined);
      select(edit.model_page_id);
      setNotice(editing ? '已保存修正，原文可在历史版本中查看。' : edit.is_pinned_briefing ? '已置顶到记忆简报。' : '已取消置顶，心智模型仍会保留。');
      setEdit(undefined);
      filter(false);
      search('');
      reload(n => n + 1);
      ctx.reloadCore();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return <div className="model-room">
    <header className="dream-head">
      <div>
        <h1>心智模型</h1>
        <div className="dream-meta">
          {run ? <><span>本轮梦境写入的页面 · 显示当前版本</span><a className="link" href="#/models">查看全部</a></>
            : <span>包含未置顶的页面。置顶后可进入当前情境的记忆简报。</span>}
        </div>
      </div>
      <button className="btn-ghost" disabled={!!edit || loading} onClick={() => reload(n => n + 1)}>刷新</button>
    </header>
    {notice && <p role="status">{notice}</p>}
    {error && !edit && <p role="alert">{error}</p>}
    {loading ? <p role="status">读取中…</p> : !items.length ? !error &&
      <p>{run ? '当前情境下没有可查看的写入结果。请检查情境与回滚状态。' : '当前情境下没有可见的心智模型。'}</p> :
      <div className="model-columns">
        <aside className="model-index panel">
          <input type="search" aria-label="搜索心智模型" placeholder="搜标题、正文或对话来源" value={query} disabled={!!edit} onChange={e => search(e.target.value)} />
          <div className="dream-meta">
            <span>{visible.length} 页</span>
            <label><input type="checkbox" checked={pinned} disabled={!!edit} onChange={e => filter(e.target.checked)} /> 只看置顶</label>
          </div>
          <div className="model-results">
            {visible.map(m => <button key={m.model_page_id} disabled={!!edit} aria-pressed={m === page}
              onClick={() => { select(m.model_page_id); setNotice(''); }}>
              <strong>{m.title}</strong>
              <span>{[modelScope(m.scope_domain), ...m.masks.map(maskLabel), m.is_pinned_briefing && '已置顶'].filter(Boolean).join(' · ')}</span>
            </button>)}
          </div>
        </aside>
        {!page ? <p>没有匹配的页面。</p> :
          <article className="model-sheet panel" key={page.model_page_id}>
            <div className="dream-meta">
              <span className="badge">{modelScope(page.scope_domain)}</span>
              <span>{page.is_pinned_briefing ? '简报已置顶' : '未置顶'}</span>
              {page.masks.length > 0 && <span>对话来源 · {page.masks.map(maskLabel).join('、')}</span>}
            </div>
            <h2>{page.title}</h2>
            <Revision entry={page} />
            {page.masks.length > 1 && <p className="model-warning">这页引用了不同对话里的发言。请结合当时的回复核对，必要时修正正文。</p>}
            {!editing && <Content entry={page} />}
            {edit ? <form onSubmit={e => { e.preventDefault(); void save(); }}>
              {editing ? <>
                <label>标题<input required maxLength={200} disabled={busy} value={edit.title} onChange={e => setEdit({ ...edit, title: e.target.value })} /></label>
                <label>正文 · Markdown<textarea required rows={10} maxLength={64000} disabled={busy} value={edit.markdown_content} onChange={e => setEdit({ ...edit, markdown_content: e.target.value })} /></label>
              </> : <p>{edit.is_pinned_briefing ? '将这页置顶到记忆简报？' : '从简报取消置顶？正文仍会保留。'}</p>}
              <p className="small">修改将保留旧版本，原梦境可能无法再整轮回滚。</p>
              {error && <p role="alert">{error}</p>}
              <div className="dream-actions">
                <button className="btn-ink" disabled={busy || (editing && (!edit.title?.trim() || !edit.markdown_content?.trim()))}>{busy ? '保存中…' : editing ? '保存修正' : '确认'}</button>
                <button type="button" className="btn-ghost" disabled={busy} onClick={() => { setEdit(undefined); setError(''); }}>取消</button>
              </div>
            </form> : <div className="dream-actions">
              <button className="btn-ink" onClick={() => setEdit({ model_page_id: page.model_page_id, expected_version: page.version_no, title: page.title, markdown_content: page.markdown_content })}>修正内容</button>
              <button className="btn-ghost" onClick={() => setEdit({ model_page_id: page.model_page_id, expected_version: page.version_no, is_pinned_briefing: !page.is_pinned_briefing })}>{page.is_pinned_briefing ? '取消置顶' : '置顶到简报'}</button>
            </div>}
            <h3>历史版本 · {page.history.length}</h3>
            {page.history.length === 0 && <p className="small">暂无更早的版本。</p>}
            {page.history.map(v => <details key={v.version_no}>
              <summary>第 {v.version_no} 版　{v.title} · {v.is_pinned_briefing ? '已置顶' : '未置顶'}</summary>
              <Revision entry={v} />
              <Content entry={v} />
            </details>)}
          </article>}
      </div>}
  </div>;
}
