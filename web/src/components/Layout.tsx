import React, { useEffect, useState } from 'react';
import { StatusBadge } from './StatusBadge';

export type NavTab = 'health' | 'kb' | 'memory' | 'dream' | 'persona';

export interface LayoutProps {
  activeTab: NavTab;
  onTabChange: (tab: NavTab) => void;
  healthStatus: 'loading' | 'ok' | 'disconnected';
  mcpStatus: 'loading' | 'connected' | 'unauthorized' | 'forbidden' | 'disconnected';
  tenantOverride: string;
  onTenantOverrideChange: (tenant: string) => void;
  hasApiKey: boolean;
  onApplyApiKey: (key: string) => void;
  onClearApiKey: () => void;
  onRefreshAll: () => void;
  onOpenCommandPalette: () => void;
  children: React.ReactNode;
}

const NAV_ITEMS: Array<{ id: NavTab; label: string; hint: string }> = [
  { id: 'health', label: '健康与连接', hint: '/healthz · /mcp 工具与资源' },
  { id: 'kb', label: '知识档案库', hint: '分类检索 · 写入更新 · 版本回滚' },
  { id: 'memory', label: '记忆与图谱', hint: '混合检索 · 双时态图谱 · 写边界' },
  { id: 'dream', label: '离线做梦', hint: '提案审阅 · Unified Diff · 日记' },
  { id: 'persona', label: '人格与墓地', hint: 'L0 只读人格 · 心智模型 · 避坑' },
];

export const Layout: React.FC<LayoutProps> = ({
  activeTab,
  onTabChange,
  healthStatus,
  mcpStatus,
  tenantOverride,
  onTenantOverrideChange,
  hasApiKey,
  onApplyApiKey,
  onClearApiKey,
  onRefreshAll,
  onOpenCommandPalette,
  children,
}) => {
  const [keyDraft, setKeyDraft] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [darkTheme, setDarkTheme] = useState(false);

  useEffect(() => {
    const root = document.documentElement;
    if (darkTheme) root.dataset.theme = 'sci-fi-dark';
    else delete root.dataset.theme;
    return () => { delete root.dataset.theme; };
  }, [darkTheme]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || event.repeat || event.altKey ||
          !(event.ctrlKey || event.metaKey) || event.key.toLowerCase() !== 'k') return;
      event.preventDefault();
      if (!document.querySelector('dialog[open], [aria-modal="true"]')) onOpenCommandPalette();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onOpenCommandPalette]);

  const handleSubmitKey = (e: React.FormEvent) => {
    e.preventDefault();
    onApplyApiKey(keyDraft);
  };

  const handleClear = () => {
    setKeyDraft('');
    onClearApiKey();
  };

  return (
    <div className="vc-shell">
      <a className="vc-skip-link" href="#main-content">
        跳至主内容
      </a>

      <header className="vc-topbar">
        <div className="vc-topbar__brand">
          <div className="vc-brand-title">
            <span className="vc-brand-logo" aria-hidden="true">
              VC
            </span>
            <div>
              <h1>VitaCore (pavo) 管理台</h1>
              <p className="vc-muted vc-small">
                直连本地 /healthz 与 /mcp · L0 人格物理只读
              </p>
            </div>
          </div>
          <div className="vc-topbar__statuses" aria-live="polite">
            <div className="vc-status-pill">
              <span className="vc-muted vc-small">/healthz</span>
              <StatusBadge status={healthStatus} />
            </div>
            <div className="vc-status-pill">
              <span className="vc-muted vc-small">/mcp</span>
              <StatusBadge status={mcpStatus} />
            </div>
            <button
              type="button"
              className="vc-btn vc-btn--secondary vc-btn--sm"
              onClick={onRefreshAll}
            >
              刷新连接
            </button>
          </div>
          <div className="vc-actions">
            <button
              type="button"
              className="vc-btn vc-btn--secondary vc-btn--sm"
              aria-keyshortcuts="Meta+K Control+K"
              aria-haspopup="dialog"
              onClick={onOpenCommandPalette}
            >
              指令面板 <kbd>Cmd/Ctrl + K</kbd>
            </button>
            <button
              type="button"
              className="vc-btn vc-btn--secondary vc-btn--sm"
              aria-label="切换暗色终端主题"
              aria-pressed={darkTheme}
              onClick={() => setDarkTheme((value) => !value)}
            >
              {darkTheme ? '暗色终端' : '日间清晰'}
            </button>
          </div>
        </div>

        <div className="vc-topbar__controls">
          <form className="vc-auth-form" onSubmit={handleSubmitKey}>
            <label htmlFor="runtime-api-key" className="vc-field-label">
              运行期 API Key（仅存 JS 内存）
            </label>
            <div className="vc-auth-row">
              <input
                id="runtime-api-key"
                type={showKey ? 'text' : 'password'}
                className="vc-input vc-input--sm"
                value={keyDraft}
                onChange={(e) => setKeyDraft(e.target.value)}
                placeholder={hasApiKey ? '已设置运行期 Key（内存中）' : '粘贴 PAVO_ADMIN_API_KEY'}
                autoComplete="off"
                spellCheck={false}
              />
              <button
                type="button"
                className="vc-btn vc-btn--ghost vc-btn--sm"
                onClick={() => setShowKey((prev) => !prev)}
                aria-pressed={showKey}
              >
                {showKey ? '隐藏' : '显示'}
              </button>
              <button type="submit" className="vc-btn vc-btn--primary vc-btn--sm">
                应用 Key
              </button>
              <button
                type="button"
                className="vc-btn vc-btn--secondary vc-btn--sm"
                onClick={handleClear}
                disabled={!hasApiKey && keyDraft === ''}
              >
                清除
              </button>
            </div>
            <p className="vc-small vc-muted">管理员 Key 可审批提案、管理分类、硬删除及批量导入；PAVO_MEMORY_API_KEY 仅有查询/Agent 权限。请求通过 X-Memory-Api-Key 发送（后端也接受 Authorization）。</p>
          </form>

          <div className="vc-tenant-field">
            <label htmlFor="tenant-override" className="vc-field-label">
              查询租户覆写（留空使用服务端默认租户）
            </label>
            <input
              id="tenant-override"
              type="text"
              className="vc-input vc-input--sm"
              value={tenantOverride}
              onChange={(e) => onTenantOverrideChange(e.target.value)}
              placeholder="例如 default 或隔离测试租户"
              spellCheck={false}
            />
          </div>
        </div>
      </header>

      <div className="vc-body">
        <nav className="vc-sidebar" aria-label="主导航">
          <ul className="vc-nav-list">
            {NAV_ITEMS.map((item) => {
              const active = activeTab === item.id;
              return (
                <li key={item.id}>
                  <button
                    type="button"
                    className={`vc-nav-btn ${active ? 'vc-nav-btn--active' : ''}`}
                    aria-current={active ? 'page' : undefined}
                    onClick={() => onTabChange(item.id)}
                  >
                    <span className="vc-nav-btn__label">{item.label}</span>
                    <span className="vc-nav-btn__hint">{item.hint}</span>
                  </button>
                </li>
              );
            })}
          </ul>
        </nav>

        <main id="main-content" className="vc-main" tabIndex={-1}>
          {children}
        </main>
      </div>
    </div>
  );
};
