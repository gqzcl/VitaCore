import { useEffect, useState } from 'react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { ExtractionConfig, ExtractionEdit } from '../api/types';
import './extraction.css';

const flash = { base_url: 'https://api.deepseek.com/v1', model: 'deepseek-flash' };
const describe = (e: unknown) => e instanceof Error ? e.message : '操作失败，请重试。';

function draftOf(saved: ExtractionConfig): ExtractionEdit {
  const { enabled, model, base_url } = saved;
  if (!enabled && !saved.has_key && (!base_url || (base_url === flash.base_url && model === 'deepseek-chat'))) {
    return { enabled, ...flash };
  }
  return { enabled, model, base_url };
}

export function ExtractionSettings({ client }: { client: VitaCoreMcpClient }) {
  const [saved, setSaved] = useState<ExtractionConfig>();
  const [draft, setDraft] = useState<ExtractionEdit>();
  const [busy, setBusy] = useState<'save' | 'test'>();
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
  const [reload, setReload] = useState(0);
  useEffect(() => {
    const abort = new AbortController();
    setError('');
    client.getExtraction({ signal: abort.signal }).then((value) => {
      if (!abort.signal.aborted) {
        setSaved(value);
        const openModel = new URLSearchParams(window.location.search).get('settings') === 'extraction';
        setDraft({ ...draftOf(value), enabled: value.enabled || openModel });
      }
    }).catch((e) => { if (!abort.signal.aborted) setError(describe(e)); });
    return () => abort.abort();
  }, [client, reload]);

  const change = (patch: Partial<ExtractionEdit>) => {
    setDraft((prev) => prev && { ...prev, ...patch });
    setMessage('');
    setError('');
  };
  const submit = async (action: 'test' | 'save') => {
    if (!draft || busy) return;
    setBusy(action);
    setError('');
    setMessage('');
    try {
      const edit: ExtractionEdit = { ...draft, api_key: draft.api_key?.trim() || undefined };
      if (action === 'test') {
        const result = await client.testExtraction(edit);
        setMessage(`样例抽取通过，返回了有效的 JSON（${result.latency_ms} ms）。未更改设置。`);
      } else {
        const value = await client.saveExtraction(edit);
        setSaved(value);
        setDraft(draftOf(value));
        setMessage(value.enabled ? '已保存，新抽取任务与夜间做梦（Dream）将复用 ' + value.model + '。' :
          value.has_key ? '已使用本地规则，保留了密钥。' : '已使用本地规则，当前未配置抽取密钥。');
      }
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(undefined);
    }
  };

  const changedURL = saved && draft && saved.base_url !== draft.base_url.trim().replace(/\/+$/, '');
  const canKeep = saved?.has_key && !changedURL;
  const missing = draft?.enabled && (!draft.model.trim() || !draft.base_url.trim() || (!canKeep && !draft.api_key?.trim()));
  return (
    <section className="drawer-sec extraction" aria-label="记忆抽取">
      <div className="sec-mini-h">
        <span>记忆抽取</span>
        {saved && <span className={saved.enabled ? 'badge ok' : 'badge'}>{saved.enabled ? '当前 · ' + saved.model : '当前 · 本地规则'}</span>}
      </div>
      {!saved && !error && <p className="small">正在读取配置…</p>}
      {saved?.source === 'locked' && <p className="err">旧设置无法解密，已退回本地规则。请重新配置并保存。</p>}
      {draft && saved && <fieldset disabled={!!busy}>
        <div className="extract-mode" role="group" aria-label="选择抽取方式">
          <button type="button" aria-pressed={!draft.enabled} onClick={() => change({ ...draftOf(saved), enabled: false, api_key: '', clear_key: false })}>本地规则</button>
          <button type="button" aria-pressed={draft.enabled} onClick={() => change({ enabled: true, clear_key: false })}>LLM 抽取</button>
        </div>
        {draft.enabled ? <>
          <div className="extract-model">
            <div><label htmlFor="extract-model-id">模型 ID</label>
              <button type="button" className="link" onClick={() => change({ ...flash, api_key: '' })}>填入 DeepSeek Flash</button>
            </div>
            <input id="extract-model-id" value={draft.model} placeholder="deepseek-flash" autoComplete="off" spellCheck={false}
              onChange={(e) => change({ model: e.target.value })} />
          </div>
          <label>
            <span>接口地址 <small>OpenAI 兼容</small></span>
            <input type="url" value={draft.base_url} placeholder={flash.base_url} autoComplete="off" spellCheck={false}
              onChange={(e) => change({ base_url: e.target.value, api_key: '' })} />
          </label>
          <label>
            <span>抽取 API Key <small>{canKeep ? '已配置，留空保留' : changedURL && saved.has_key ? '地址已变，请重新填写' : '仅保存到服务端'}</small></span>
            <input type="password" value={draft.api_key ?? ''} placeholder={canKeep ? '输入新密钥可替换' : '填写模型服务商提供的密钥'} autoComplete="new-password"
              onChange={(e) => change({ api_key: e.target.value })} />
          </label>
          <p className="small">测试仅发送虚构样例。启用后，抽取和做梦会向该接口发送精简人格、脱敏材料及同域相关记忆。模型可补查一次，可能包含档案摘要。</p>
        </> : <>
          <p className="small">在本机提取记忆，无需调用外部聊天模型。</p>
          {saved.has_key && <label className="extract-clear">
            <input type="checkbox" checked={!!draft.clear_key} onChange={(e) => change({ clear_key: e.target.checked })} />
            {saved.source === 'environment' ? '停用环境密钥（不修改 .env 文件）' : '同时清除已保存的抽取密钥'}
          </label>}
        </>}
        <div className="extract-actions">
          {draft.enabled && <button type="button" className="btn-ghost" disabled={missing} onClick={() => submit('test')}>
            {busy === 'test' ? '正在抽取…' : '测试抽取'}
          </button>}
          <button type="button" className="btn-ink" disabled={missing || (!draft.enabled && !saved.enabled && !draft.clear_key && saved.source !== 'locked')} onClick={() => submit('save')}>
            {busy === 'save' ? '保存中…' : draft.enabled ? '保存并启用' : '保存设置'}
          </button>
        </div>
      </fieldset>}
      {message && <p className="small ok" role="status">{message}</p>}
      {error && <p className="err" role="alert">{error} {!saved && <button type="button" className="link" onClick={() => setReload(reload + 1)}>重试</button>}</p>}
    </section>
  );
}
