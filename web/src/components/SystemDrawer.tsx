import { useEffect, useRef, useState } from 'react';
import { ParticipantSettings } from './ParticipantSettings';
import { ExtractionSettings } from './ExtractionSettings';
import { usesAccessSession, canRememberCredential, loadRememberedCredential } from '../api/localCredential';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { VitaSource } from '../api/source';
import type {
  McpInitializeResult,
  McpResourceInfo,
  McpResourceTemplateInfo,
  McpToolInfo,
  PersonaMode,
} from '../api/types';

export interface McpCapabilities {
  init: McpInitializeResult | null;
  tools: McpToolInfo[];
  resources: McpResourceInfo[];
  templates: McpResourceTemplateInfo[];
  isAdmin: boolean;
}

interface SystemDrawerProps {
  open: boolean;
  client: VitaCoreMcpClient;
  source: VitaSource;
  mode: PersonaMode;
  health: { ok: boolean; latencyMs: number } | null;
  tenantOverride: string;
  capabilities: McpCapabilities;
  onNamesSaved: () => void;
  onTenantChange: (t: string) => void;
  onConnectLive: (key: string, remember: boolean) => Promise<void>;
  onSwitchSpecimen: () => void;
  onRefreshHealth: () => void;
  onOpenCanon?: (tab: 'masks' | 'overview' | 'persona' | 'tools') => void;
  onClose: () => void;
}

export function SystemDrawer(props: SystemDrawerProps) {
  const {
    open,
    client,
    source,
    mode,
    health,
    tenantOverride,
    capabilities,
    onTenantChange,
    onConnectLive,
    onSwitchSpecimen,
    onRefreshHealth,
    onOpenCanon,
    onClose,
  } = props;

  const [keyInput, setKeyInput] = useState('');
  const [remember, setRemember] = useState(() => Boolean(loadRememberedCredential()));
  const [tenantDraft, setTenantDraft] = useState(tenantOverride);
  const [connBusy, setConnBusy] = useState(false);
  const [connErr, setConnErr] = useState('');
  const [legacyStatus, setLegacyStatus] = useState<string>('');
  const [resUri, setResUri] = useState('memory://dreams/latest-diary');
  const [resOut, setResOut] = useState<{ uri: string; mime?: string; text: string } | null>(null);
  const [resErr, setResErr] = useState('');
  const [resBusy, setResBusy] = useState(false);
  const [showTools, setShowTools] = useState(false);

  const keyRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setTenantDraft(tenantOverride);
  }, [tenantOverride]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  if (!open) return null;

  const connect = async (e: React.FormEvent) => {
    e.preventDefault();
    setConnBusy(true);
    setConnErr('');
    setKeyInput('');
    try {
      await onConnectLive(keyInput, remember);
    } catch (err) {
      setConnErr(err instanceof Error ? err.message : String(err));
    } finally {
      setConnBusy(false);
    }
  };

  const probeLegacy = async () => {
    setLegacyStatus('探测中…');
    try {
      const r = await client.probeLegacyEndpoint({ timeoutMs: 4000 });
      setLegacyStatus(
        r.reachable
          ? `HTTP ${r.httpStatus ?? 200}${r.sessionId ? ` · Session ${r.sessionId}` : ''} · ${r.detail}`
          : `HTTP ${r.httpStatus || '不可达'} · ${r.detail}`
      );
    } catch (err) {
      setLegacyStatus(err instanceof Error ? err.message : String(err));
    }
  };

  const readUri = async (uri: string) => {
    if (!uri.trim()) return;
    setResBusy(true);
    setResErr('');
    try {
      const c = await source.readResource(uri.trim());
      setResOut({ uri: c.uri, mime: c.mimeType, text: c.text });
    } catch (err) {
      setResErr(err instanceof Error ? err.message : String(err));
      setResOut(null);
    } finally {
      setResBusy(false);
    }
  };

  const presetUris = [
    `persona://l0/${mode}`,
    'memory://dreams/latest-diary',
    'memory://graveyard/active',
    'kb://categories',
  ];

  return (
    <div className="drawer-backdrop" role="presentation" onClick={onClose}>
      <aside
        className="drawer-panel"
        role="dialog"
        aria-modal="true"
        aria-label="系统连接与诊断"
        onClick={(e) => e.stopPropagation()}
      >
        <header className="drawer-head">
          <div>
            <div className="eyebrow">系统连接 · MCP 2026-07-28 &amp; 诊断</div>
            <h3>{source.kind === 'live' ? '已接入 pavo' : '当前运行于样本记忆'}</h3>
          </div>
          <button type="button" className="btn-ghost" onClick={onClose}>
            关闭
          </button>
        </header>

        <section className="drawer-sec">
          <div className="sec-mini-h">
            <span>管理台凭据</span>
            {source.kind === 'live' && (
              <span className={`badge ${capabilities.isAdmin ? 'ok' : ''}`}>
                {capabilities.isAdmin
                  ? `人类管理员 · ${capabilities.tools.length} 工具`
                  : `Agent 级 · ${capabilities.tools.length} 工具`}
              </span>
            )}
          </div>
          {usesAccessSession() ? <>
            <p className="small">通过 Cloudflare Access 验证身份，自动连接 pavo。管理员密钥保留在服务器上。</p>
            <div className="drawer-row-end">
              {source.kind !== 'live' && <button className="btn-ink" onClick={() => window.location.reload()}>重新连接</button>}
              <a className="link" href="/cdn-cgi/access/logout">退出 Access 登录</a>
            </div>
          </> : <>
          <p className="small">
            通过同源 <code>/healthz</code> 与 <code>/mcp</code> 通信。默认仅在本次页面会话中使用凭据。
          </p>
          <form className="drawer-form" onSubmit={connect}>
            <input
              ref={keyRef}
              type="password"
              autoComplete="off"
              placeholder="PAVO_ADMIN_API_KEY 或 PAVO_MEMORY_API_KEY"
              value={keyInput}
              onChange={(e) => setKeyInput(e.target.value)}
            />
            <button type="submit" className="btn-ink" disabled={connBusy}>
              {connBusy ? '握手中…' : source.kind === 'live' ? '更新 Key' : '连接 pavo'}
            </button>
          </form>
          {canRememberCredential() && (
            <label className="small">
              <input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} />
              在此浏览器保留凭据，下次打开时自动连接
            </label>
          )}
          {connErr && <p className="err">{connErr}</p>}
          {source.kind === 'live' && (
            <div className="drawer-row-end">
              <button type="button" className="link" onClick={() => {
                  try {
                    onSwitchSpecimen();
                    setRemember(false);
                  } catch {
                    setConnErr('浏览器无法移除已保存的凭据。');
                  }
                }}>
                断开并切回样本记忆
              </button>
            </div>
          )}
          </>}
        </section>

        {source.kind === 'live' && capabilities.isAdmin ? (
          <>
            {!tenantOverride && <ParticipantSettings client={client} onSaved={props.onNamesSaved} />}
            <ExtractionSettings client={client} />
          </>
        ) : (
          <section className="drawer-sec">
            <div className="sec-mini-h">记忆抽取</div>
            <p className="small">使用管理员凭据接入本机 pavo 后，可设置抽取模型与密钥。</p>
          </section>
        )}

        <section className="drawer-sec">
          <div className="sec-mini-h">
            <span>端点健康与多租户</span>
            <button type="button" className="link" onClick={onRefreshHealth}>
              重测 /healthz
            </button>
          </div>
          <div className="diag-grid">
            <div>
              <small>GET /healthz</small>
              <b className={health?.ok ? 'ok' : 'red'}>
                {health?.ok ? `ok · ${health.latencyMs}ms` : '不可达'}
              </b>
            </div>
            <div>
              <small>POST /mcp 握手</small>
              <b>
                {source.kind === 'live'
                  ? `${capabilities.init?.serverInfo?.name ?? 'pavo'} (${capabilities.init?.protocolVersion ?? '—'})`
                  : '样本模式未握手'}
              </b>
            </div>
          </div>

          <div className="legacy-probe">
            <button type="button" className="btn-ghost" onClick={probeLegacy}>
              探测 /mcp/legacy
            </button>
            <span className="mono small">{legacyStatus || '兼容有状态会话端点（Mcp-Session-Id）'}</span>
          </div>

          {source.kind === 'live' && (
            <div className="tenant-row">
              <label htmlFor="tenant-override">租户覆写 (仅管理员)</label>
              <div className="drawer-form">
                <input
                  id="tenant-override"
                  value={tenantDraft}
                  onChange={(e) => setTenantDraft(e.target.value)}
                  placeholder="默认服务端 PAVO_TENANT_ID"
                />
                <button
                  type="button"
                  className="btn-ghost"
                  onClick={() => onTenantChange(tenantDraft.trim())}
                >
                  应用
                </button>
              </div>
              <small className="hint">
                注：<code>resources/read</code>、<code>record_insight</code> 与 <code>memory_forget</code> 固定作用于服务端默认租户。
              </small>
            </div>
          )}

          {source.kind === 'live' && capabilities.tools.length > 0 && (
            <div className="tools-fold">
              <button type="button" className="link" onClick={() => setShowTools((v) => !v)}>
                {showTools ? '收起' : '展开'}已暴露工具与资源 ({capabilities.tools.length} 工具 · {capabilities.resources.length} 资源 · {capabilities.templates.length} 模板)
              </button>
              {showTools && (
                <div className="tools-chips">
                  {capabilities.tools.map((t) => (
                    <code key={t.name}>{t.name}</code>
                  ))}
                </div>
              )}
            </div>
          )}

          {onOpenCanon && (
            <div className="drawer-canon-links">
              <button type="button" className="btn-link-pill" onClick={() => onOpenCanon('masks')}>
                假面管理 →
              </button>
              <button type="button" className="btn-link-pill" onClick={() => onOpenCanon('persona')}>
                编辑人格与宪法 →
              </button>
              <button type="button" className="btn-link-pill" onClick={() => onOpenCanon('tools')}>
                MCP 工具管理 →
              </button>
            </div>
          )}
        </section>

        <section className="drawer-sec">
          <div className="sec-mini-h">
            <span>只读资源直读器 (resources/read)</span>
          </div>
          <div className="uri-presets">
            {presetUris.map((u) => (
              <button
                type="button"
                key={u}
                onClick={() => {
                  setResUri(u);
                  void readUri(u);
                }}
              >
                {u}
              </button>
            ))}
          </div>
          <div className="drawer-form">
            <input
              value={resUri}
              onChange={(e) => setResUri(e.target.value)}
              placeholder="memory://mental-models/slug 或 kb://records/TECH-0001"
            />
            <button type="button" className="btn-ink" disabled={resBusy} onClick={() => void readUri(resUri)}>
              {resBusy ? '读取中…' : '读取'}
            </button>
          </div>
          {resErr && <p className="err">{resErr}</p>}
          {resOut && (
            <div className="res-preview">
              <div className="res-meta">
                <code>{resOut.uri}</code>
                <span>{resOut.mime ?? 'text/plain'}</span>
              </div>
              <pre>{resOut.text}</pre>
            </div>
          )}
        </section>

        <section className="drawer-sec">
          <div className="sec-mini-h">
            <span>本机 CLI 能力边界</span>
          </div>
          <ul className="cli-notes">
            <li>管理台「01 回忆」支持<strong>记忆流水</strong>直改/删除与<strong>待审队列</strong>审批；</li>
            <li><code>pavo facts pending / approve / reject</code> · 命令行候选事实直审</li>
            <li><code>pavo facts alias --canonical … --alias …</code> · 实体别名消歧</li>
            <li><code>pavo dream rollback &lt;dream-run-id&gt;</code> · 做梦单事务回滚</li>
            <li><code>pavo reembed --dry-run / --apply</code> · 向量重嵌入切换</li>
            <li><code>pavo sync</code> · 人类 Git PR 修改 <code>persona-repo/</code> 后同步 L0</li>
          </ul>
        </section>
      </aside>
    </div>
  );
}
