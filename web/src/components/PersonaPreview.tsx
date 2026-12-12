import { useEffect, useState } from 'react';
import type { VitaCtx } from '../App';
import { modesFromOverview } from '../data/model';

const targets = [
  ['', '通用 MCP'],
  ['gpt-5', 'OpenAI'],
  ['claude-sonnet', 'Claude'],
  ['gemini-pro', 'Gemini'],
  ['deepseek-chat', 'DeepSeek'],
  ['qwen3', 'Qwen'],
];

export function PersonaPreview({ ctx }: { ctx: VitaCtx }) {
  const { source, personaOverview } = ctx;
  const [model, setModel] = useState('');
  const [compact, setCompact] = useState(false);
  const [preview, setPreview] = useState<{ text: string; tokens: number }>();
  const [error, setError] = useState('');
  const mode = ctx.mode;

  useEffect(() => {
    let current = true;
    setPreview(undefined);
    setError('');
    source.callToolRaw('bootstrap_session', {
      mode, compact, include_memory: false, ...(model && { model_id: model }),
    }).then((result) => {
      if (!current) return;
      if (result.isError) throw new Error(result.errorMessage || '读取失败');
      const data = result.structuredContent as { compiled_shell?: string; token_estimate?: number } | undefined;
      if (!data?.compiled_shell) throw new Error('当前服务没有返回人格正文');
      setPreview({ text: data.compiled_shell, tokens: data.token_estimate ?? 0 });
    }).catch((e: unknown) => {
      if (current) setError(e instanceof Error ? e.message : String(e));
    });
    return () => { current = false; };
  }, [source, mode, model, compact, personaOverview?.canonical_hash]);

  const label = modesFromOverview(personaOverview).find((m) => m.id === mode)?.label ?? mode;
  return (
    <section className="raw-shell persona-preview" aria-label="模型人格预览">
      <div className="sec-head">
        <h3>模型人格预览 · {label}</h3>
        {preview && <span className="pill">约 {preview.tokens} tokens</span>}
      </div>
      <div className="runtime-mode-actions">
        {targets.map(([id, name]) => (
          <button type="button" key={id} aria-pressed={model === id}
            className={model === id ? 'btn-ink' : 'btn-ghost'} onClick={() => setModel(id)}>
            {name}
          </button>
        ))}
        <label>
          <input type="checkbox" checked={compact} onChange={(e) => setCompact(e.target.checked)} /> 精简版
        </label>
      </div>
      <p className="muted">上方情境卡可切换预览。这里只读取当前生效的 L0 正文，不召回记忆，也不向模型发请求。</p>
      {error ? <p role="alert" className="err">{error}</p> :
        <pre aria-live="polite">{preview?.text ?? '正在读取…'}</pre>}
    </section>
  );
}
