import { useState } from 'react';
import { KBParsedQuery, parseKBQuery } from '../utils/kbQueryParser';
import { KBModal } from './KBModal';

interface KBCommandPaletteProps {
  onClose: () => void;
  onSubmit: (query: KBParsedQuery) => void;
}

export function KBCommandPalette({ onClose, onSubmit }: KBCommandPaletteProps) {
  const [input, setInput] = useState('');
  const parsed = parseKBQuery(input);
  const { code, query, filters, errors } = parsed;
  const preview = [
    filters.category_slug && `分类 ${filters.category_slug}`,
    filters.status && `状态 ${filters.status}`,
    filters.scope_domain && `作用域 ${filters.scope_domain}`,
    filters.search_mode && `检索 ${filters.search_mode}`,
    filters.mode && `人格 ${filters.mode}`,
    ...(filters.tags ?? []).map((tag) => `#${tag}`),
    ...Object.entries(filters.metadata_filters ?? {}).map(([key, value]) => `${key}=${value}`),
  ].filter(Boolean);

  return (
    <KBModal title="指令面板" onClose={onClose} className="vc-kb-palette">
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (!errors.length) onSubmit(parsed);
        }}
      >
        <div className="vc-modal__body">
          <label className="vc-field" htmlFor="kb-command-query">
            <span className="vc-field-label">档案编号或搜索指令</span>
            <input
              id="kb-command-query"
              className="vc-input vc-kb-palette__input"
              value={input}
              onChange={(event) => setInput(event.target.value)}
              placeholder="TECH-0001 或 cat:tech tag:pg18 双时态"
              data-kb-initial-focus
              autoComplete="off"
              spellCheck={false}
              aria-describedby="kb-command-help"
              aria-invalid={errors.length > 0}
            />
          </label>
          <div className="vc-kb-palette__preview" aria-live="polite">
            {errors.length ? (
              <ul className="vc-kb-error-list">{errors.map((error, index) => <li key={index}>{error}</li>)}</ul>
            ) : code ? (
              <div className="vc-actions">打开档案 <code className="vc-kb-code">{code}</code></div>
            ) : (
              <>
                <span>{query ? `搜索「${query}」` : '按条件浏览档案'}</span>
                {preview.length > 0 && (
                  <div className="vc-actions">
                    {preview.map((label, index) => <code key={index} className="vc-code-inline">{label}</code>)}
                  </div>
                )}
              </>
            )}
          </div>
          <p className="vc-small vc-muted vc-kb-palette__help" id="kb-command-help">
            <code>cat:</code> / <code>category:</code>，<code>status:</code>，<code>tag:</code>，
            <code>scope:</code>，<code>mode:</code>，<code>attr:字段=值</code>。带空格的值用引号括起。
          </p>
        </div>
        <div className="vc-modal__footer">
          <button className="vc-btn vc-btn--primary" type="submit" disabled={errors.length > 0}>
            {code ? '打开档案' : '应用并检索'} <kbd>Enter</kbd>
          </button>
        </div>
      </form>
    </KBModal>
  );
}
