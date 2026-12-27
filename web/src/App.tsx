import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  canRememberCredential,
  usesAccessSession,
  loadRememberedCredential,
  loadSessionCredential,
  loadThemePref,
  saveRememberedCredential,
  saveSessionCredential,
  saveThemePref,
  type ThemePref,
} from './api/localCredential';
import { VitaCoreMcpClient } from './api/mcpClient';
import { LiveSource, type CoreSnapshot, type VitaSource } from './api/source';
import type { PersonaContext, PersonaOverview, RecallFuseTelemetry, RecallPacket } from './api/types';
import { CommandPalette } from './components/CommandPalette';
import { Mark } from './components/Mark';
import { SystemDrawer, type McpCapabilities } from './components/SystemDrawer';
import { isDreamHour } from './lib/voice';
import { ArchiveRoom } from './rooms/ArchiveRoom';
import { CanonRoom } from './rooms/CanonRoom';
import { CoreRoom } from './rooms/CoreRoom';
import { ModelsRoom } from './rooms/ModelsRoom';
import { DreamRoom } from './rooms/DreamRoom';
import { GraveyardRoom } from './rooms/GraveyardRoom';
import { RecallRoom } from './rooms/RecallRoom';
import { TimeRoom } from './rooms/TimeRoom';

import { Search, Vault, Settings2 } from 'lucide-react';
import { ROOMS, type RoomId } from './data/navigation';
export type { RoomId } from './data/navigation';
export type CanonTab = 'masks' | 'overview' | 'persona' | 'tools' | 'oauth';
export type RecallTab = 'recall' | 'reflect' | 'stream' | 'pending';

export interface PersonaEditTarget {
  path: string;
  sectionKey?: string;
  nonce: number;
}

export interface ArchiveIntent {
  code?: string;
  query?: string;
}

export interface VitaCtx {
  source: VitaSource;
  client: VitaCoreMcpClient;
  persona: PersonaContext | null;
  personaOverview: PersonaOverview | null;
  core: CoreSnapshot | null;
  health: { ok: boolean; latencyMs: number } | null;
  recallFuse: RecallFuseTelemetry | null;
  reportRecallTelemetry: (packet: RecallPacket) => void;
  theme: 'day' | 'dream';
  capabilities: McpCapabilities;
  refreshCapabilities: () => Promise<void>;
  tenantOverride: string;
  pendingArchiveIntent: ArchiveIntent | null;
  clearArchiveIntent: () => void;
  pendingCanonTab: CanonTab | null;
  clearCanonTab: () => void;
  pendingRecallTab: RecallTab | null;
  openRecallTab: (tab: RecallTab) => void;
  clearRecallTab: () => void;
  pendingPersonaTarget: PersonaEditTarget | null;
  openPersonaEditor: (path: string, sectionKey?: string) => void;
  clearPersonaTarget: () => void;
  openPalette: () => void;
  go: (r: RoomId) => void;
  reloadCore: () => void;
}

const EMPTY_CAPS: McpCapabilities = {
  init: null,
  tools: [],
  resources: [],
  templates: [],
  isAdmin: false,
};

function roomFromHash(): RoomId {
  const h = window.location.hash.replace(/^#\/?/, '').split('?')[0] as RoomId;
  return ROOMS.some((r) => r.id === h) ? h : 'core';
}

function shouldAttemptAutoConnect(): boolean {
  return (
    usesAccessSession() ||
    Boolean(loadRememberedCredential()) ||
    Boolean(loadSessionCredential()) ||
    canRememberCredential()
  );
}

export default function App() {
  const client = useMemo(() => new VitaCoreMcpClient(), []);
  const [connected, setConnected] = useState(false);
  const [bootstrapping, setBootstrapping] = useState(() => shouldAttemptAutoConnect());
  const [tenantOverride, setTenantOverride] = useState('');
  const source: VitaSource = useMemo(
    () => new LiveSource(client, tenantOverride),
    [client, tenantOverride]
  );

  const [hash, setHash] = useState(window.location.hash);
  const [room, setRoom] = useState<RoomId>(roomFromHash);
  const [persona, setPersona] = useState<PersonaContext | null>(null);
  const [personaOverview, setPersonaOverview] = useState<PersonaOverview | null>(null);
  const [core, setCore] = useState<CoreSnapshot | null>(null);
  const [health, setHealth] = useState<{ ok: boolean; latencyMs: number } | null>(null);
  const [recallFuse, setRecallFuse] = useState<RecallFuseTelemetry | null>(null);
  const [capabilities, setCapabilities] = useState<McpCapabilities>(EMPTY_CAPS);
  const [themePref, setThemePref] = useState<ThemePref>(() => loadThemePref());
  const [clockDream, setClockDream] = useState(isDreamHour());
  const [drawerOpen, setDrawerOpen] = useState(() => ['participants','extraction'].includes(new URLSearchParams(window.location.search).get('settings') ?? ''));
  useEffect(() => {
    const url = new URL(window.location.href);
    if (!drawerOpen && ['participants','extraction'].includes(url.searchParams.get('settings') ?? '')) {
      url.searchParams.delete('settings');
      history.replaceState(history.state, '', url);
    }
  }, [drawerOpen]);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [pendingArchiveIntent, setPendingArchiveIntent] = useState<ArchiveIntent | null>(null);
  const [pendingCanonTab, setPendingCanonTab] = useState<CanonTab | null>(null);
  const [pendingRecallTab, setPendingRecallTab] = useState<RecallTab | null>(null);
  const [pendingPersonaTarget, setPendingPersonaTarget] = useState<PersonaEditTarget | null>(null);
  const [namesVersion, setNamesVersion] = useState(0);
  const [coreTick, setCoreTick] = useState(0);

  useEffect(() => {
    const onHash = () => { setHash(window.location.hash); setRoom(roomFromHash()); };
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      }
    };
    window.addEventListener('hashchange', onHash);
    window.addEventListener('keydown', onKey);
    const timer = setInterval(() => setClockDream(isDreamHour()), 60_000);
    return () => {
      window.removeEventListener('hashchange', onHash);
      window.removeEventListener('keydown', onKey);
      clearInterval(timer);
    };
  }, []);

  useLayoutEffect(() => {
    window.scrollTo(0, 0);
    document.querySelector('.nav-pages a[aria-current]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [hash]);

  const updateThemePref = useCallback((next: ThemePref) => {
    setThemePref(next);
    saveThemePref(next);
  }, []);

  const theme: 'day' | 'dream' =
    themePref === 'day'
      ? 'day'
      : themePref === 'dream'
        ? 'dream'
        : room === 'dream' || clockDream
          ? 'dream'
          : 'day';

  useLayoutEffect(() => {
    document.documentElement.dataset.theme = theme;
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute('content', theme === 'dream' ? '#0b141e' : '#f4f7f8');
    }
  }, [theme]);

  useEffect(() => {
    if (bootstrapping || !connected) return;
    let alive = true;
    source
      .getPersonaOverview()
      .then((ov) => {
        if (!alive) return;
        setPersonaOverview(ov);
      })
      .catch(() => {
        if (alive) setPersonaOverview(null);
      });
    return () => {
      alive = false;
    };
  }, [source, coreTick, bootstrapping, connected]);

  useEffect(() => {
    if (bootstrapping || !connected) return;
    let alive = true;
    source.persona().then((p) => alive && setPersona(p)).catch(() => alive && setPersona(null));
    source.core().then((c) => alive && setCore(c)).catch(() => alive && setCore(null));
    return () => {
      alive = false;
    };
  }, [source, coreTick, bootstrapping, connected]);


  const reportRecallTelemetry = useCallback((packet: RecallPacket) => {
    setRecallFuse((prev) => ({
      limit_ms: prev?.limit_ms && prev.limit_ms > 0 ? prev.limit_ms : 200,
      last_latency_ms: packet.latency_ms,
      last_degraded: packet.degraded,
      last_observed_at: new Date().toISOString(),
      last_access_track: 'mcp',
    }));
  }, []);

  const refreshHealth = useCallback(() => {
    source.health().then(setHealth).catch(() => setHealth({ ok: false, latencyMs: 0 }));
    if (connected) {
      source
        .getRuntimeStatus()
        .then((rt) => setRecallFuse(rt.recall_fuse ?? null))
        .catch(() => {});
    }
  }, [source, connected]);

  useEffect(() => {
    setRecallFuse(null);
  }, [source]);

  useEffect(() => {
    if (bootstrapping) return;
    let alive = true;
    const ping = () => {
      source.health().then((h) => alive && setHealth(h)).catch(() => alive && setHealth({ ok: false, latencyMs: 0 }));
      if (connected) {
        source
          .getRuntimeStatus()
          .then((rt) => alive && setRecallFuse(rt.recall_fuse ?? null))
          .catch(() => {});
      }
    };
    ping();
    const t = setInterval(ping, 15_000);
    return () => {
      alive = false;
      clearInterval(t);
    };
  }, [source, bootstrapping, connected, coreTick]);

  const loadCapabilities = useCallback(async () => {
    const [initRes, toolsRes, resRes, tplRes] = await Promise.allSettled([
      client.initialize(),
      client.listTools(),
      client.listResources(),
      client.listResourceTemplates(),
    ]);
    const tools = toolsRes.status === 'fulfilled' ? toolsRes.value : [];
    const isAdmin = tools.some((t) => t.name === 'kb_review_proposal');
    setCapabilities({
      init: initRes.status === 'fulfilled' ? initRes.value : null,
      tools,
      resources: resRes.status === 'fulfilled' ? resRes.value : [],
      templates: tplRes.status === 'fulfilled' ? tplRes.value : [],
      isAdmin,
    });
  }, [client]);

  const refreshCapabilities = useCallback(async () => {
    if (!connected) return;
    await loadCapabilities();
  }, [connected, loadCapabilities]);

  const connectLive = useCallback(async (key: string, remember?: boolean, timeoutMs = 4000) => {
    const cleanKey = key.trim();
    client.setApiKey(cleanKey);
    try {
      const h = await client.checkHealth({ timeoutMs });
      if (!h.ok) throw new Error(`/healthz 不可达（${h.statusText}）`);
      await client.callTool('bootstrap_session', { include_shell: false, include_memory: false }, { timeoutMs });
      setHealth({ ok: h.ok, latencyMs: h.latencyMs });
    } catch (err) {
      client.clearApiKey();
      setConnected(false);
      setCapabilities(EMPTY_CAPS);
      throw err;
    }
    setConnected(true);
    saveSessionCredential(cleanKey);
    await loadCapabilities();
    if (remember !== undefined) {
      try {
        saveRememberedCredential(remember ? cleanKey : '');
      } catch {
        throw new Error('已连接，但浏览器无法更新已保存的凭据。');
      }
    }
  }, [client, loadCapabilities]);

  const triedAutoConnect = useRef(false);
  useEffect(() => {
    if (triedAutoConnect.current) return;
    triedAutoConnect.current = true;
    if (!shouldAttemptAutoConnect()) {
      setBootstrapping(false);
      return;
    }
    const candidateKey = loadRememberedCredential() || loadSessionCredential() || '';
    void connectLive(candidateKey, undefined, usesAccessSession() ? 12000 : 2500)
      .catch(() => {
        // Stay in disconnected state and let the user sign in or enter a credential.
      })
      .finally(() => {
        setBootstrapping(false);
      });
  }, [connectLive]);

  const go = useCallback((r: RoomId) => {
    window.location.hash = `/${r}`;
  }, []);

  const openPersonaEditor = useCallback((path: string, sectionKey?: string) => {
    setPendingCanonTab('persona');
    setPendingPersonaTarget({ path, sectionKey, nonce: Date.now() });
    window.location.hash = '/canon';
  }, []);

  const openRecallTab = useCallback((tab: RecallTab) => {
    setPendingRecallTab(tab);
    window.location.hash = '/recall';
  }, []);

  const ctx: VitaCtx = {
    source,
    client,
    persona,
    personaOverview,
    core,
    health,
    recallFuse,
    reportRecallTelemetry,
    theme,
    capabilities,
    refreshCapabilities,
    tenantOverride,
    pendingArchiveIntent,
    clearArchiveIntent: useCallback(() => setPendingArchiveIntent(null), []),
    pendingCanonTab,
    clearCanonTab: useCallback(() => setPendingCanonTab(null), []),
    pendingRecallTab,
    openRecallTab,
    clearRecallTab: useCallback(() => setPendingRecallTab(null), []),
    pendingPersonaTarget,
    openPersonaEditor,
    clearPersonaTarget: useCallback(() => setPendingPersonaTarget(null), []),
    openPalette: useCallback(() => setPaletteOpen(true), []),
    go,
    reloadCore: useCallback(() => setCoreTick((x) => x + 1), []),
  };

  return (
    <div className={`shell room-${room}`}>
      <header className="console-nav">
        <div className="console-inner">
          <a className="brand" href="#/core" aria-label="Vita 首页">
            <Mark />
            <span className="brand-word">VitaCore</span>

          </a>
          <button className="nav-search" title="搜索档案与页面 (Cmd/Ctrl+K)" onClick={() => setPaletteOpen(true)}>
            <Search size={17} /><span>搜索档案与页面</span><kbd>⌘K</kbd>
          </button>
          <nav className="nav-pages" aria-label="管理页面">
            {ROOMS.map(({ id, icon: Icon, zh }) => (
              <a key={id} href={`#/${id}`} aria-current={room === id ? 'page' : undefined} title={zh}>
                <Icon size={18} /><span>{zh}</span>
              </a>
            ))}
            <a href="/vault/" title="密匣"><Vault size={18} /><span>密匣</span></a>
          </nav>
          <div className="top-right">
            <button title="系统连接与记忆抽取" aria-label="系统连接与记忆抽取" className={`src-pill ${connected ? 'live' : 'offline'}`} onClick={() => setDrawerOpen(true)}>
              <i className={health?.ok ? 'dot ok' : 'dot'} />
              {bootstrapping
                ? '同步中…'
                : connected
                  ? `pavo${tenantOverride ? ` (${tenantOverride})` : ''} · ${health?.latencyMs ?? '—'}ms`
                  : '未连接 pavo'}
              <Settings2 size={16} />
            </button>
            <div className="theme-seg" role="radiogroup" aria-label="主题切换">
              {(
                [
                  ['day', '昼'],
                  ['dream', '夜'],
                  ['auto', '自动'],
                ] as const
              ).map(([pref, label]) => (
                <button
                  key={pref}
                  type="button"
                  role="radio"
                  aria-checked={themePref === pref}
                  className={themePref === pref ? 'on' : ''}
                  onClick={() => updateThemePref(pref)}
                  title={pref === 'auto' ? '跟随昼夜时辰自动切换' : `锁定为${label}主题`}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
        </div>
      </header>

      <main className="stage" key={`${room}-${connected ? 'live' : 'offline'}-${tenantOverride}-${namesVersion}`}>
        {bootstrapping ? (
          <div className="boot-stage panel">
            <Mark size={44} />
            <div>
              <h2>正在同步 pavo 记忆核心…</h2>
              <p className="small">验证 MCP 与管理员通道连接状态。</p>
            </div>
          </div>
        ) : !connected ? (
          <div className="boot-stage panel">
            <Mark size={44} />
            <div>
              <h2>未连接 pavo</h2>
              {usesAccessSession() ? (
                <>
                  <p className="small">请刷新页面并检查 Cloudflare Access 登录状态。</p>
                  <button type="button" className="btn-ink" onClick={() => window.location.reload()}>
                    重新连接
                  </button>
                </>
              ) : (
                <>
                  <p className="small">请输入 PAVO_ADMIN_API_KEY 或 PAVO_MEMORY_API_KEY 连接实时服务。</p>
                  <button type="button" className="btn-ink" onClick={() => setDrawerOpen(true)}>
                    连接 pavo
                  </button>
                </>
              )}
            </div>
          </div>
        ) : (
          <>
            {room === 'core' && <CoreRoom ctx={ctx} />}
            {room === 'recall' && <RecallRoom key={tenantOverride} ctx={ctx} />}
            {room === 'time' && <TimeRoom ctx={ctx} />}
            {room === 'dream' && <DreamRoom key={hash} ctx={ctx} />}
            {room === 'models' && <ModelsRoom key={hash} ctx={ctx} />}
            {room === 'graveyard' && <GraveyardRoom ctx={ctx} />}
            {room === 'canon' && <CanonRoom ctx={ctx} />}
            {room === 'archive' && <ArchiveRoom ctx={ctx} />}
          </>
        )}
      </main>

      <SystemDrawer
        open={drawerOpen}
        client={client}
        source={source}
        connected={connected}
        health={health}
        tenantOverride={tenantOverride}
        capabilities={capabilities}
        onNamesSaved={() => { setNamesVersion(v => v + 1); ctx.reloadCore(); }}
        onTenantChange={(t) => setTenantOverride(t)}
        onConnectLive={connectLive}
        onDisconnect={() => {
          saveRememberedCredential('');
          saveSessionCredential('');
          client.clearApiKey();
          setConnected(false);
          setTenantOverride('');
          setRecallFuse(null);
          setCapabilities(EMPTY_CAPS);
          setPersona(null);
          setPersonaOverview(null);
          setCore(null);
          setDrawerOpen(false);
        }}
        onRefreshHealth={refreshHealth}
        onOpenCanon={(tab) => {
          setPendingCanonTab(tab);
          setDrawerOpen(false);
          go('canon');
        }}
        onClose={() => setDrawerOpen(false)}
      />

      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        onGoRoom={go}
        onJumpArchive={(intent) => {
          setPendingArchiveIntent(intent);
          go('archive');
        }}
      />
    </div>
  );
}
