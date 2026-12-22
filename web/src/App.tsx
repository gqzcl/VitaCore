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
import type { PersonaContext, PersonaMode, PersonaOverview, RecallFuseTelemetry, RecallPacket } from './api/types';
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

export type RoomId = 'core' | 'recall' | 'time' | 'dream' | 'graveyard' | 'canon' | 'archive' | 'models';
export type CanonTab = 'masks' | 'overview' | 'persona' | 'tools' | 'oauth';
export type RecallTab = 'recall' | 'reflect' | 'stream' | 'pending';

export interface PersonaEditTarget {
  path: string;
  sectionKey?: string;
  nonce: number;
}

const ROOMS: { id: RoomId; n: string; zh: string; en: string }[] = [
  { id: 'core', n: '00', zh: '核', en: 'Core' },
  { id: 'recall', n: '01', zh: '回忆', en: 'Recall' },
  { id: 'time', n: '02', zh: '时间', en: 'Bi-temporal' },
  { id: 'dream', n: '03', zh: '梦', en: 'Dream' },
  { id: 'graveyard', n: '04', zh: '墓园', en: 'Dead ends' },
  { id: 'canon', n: '05', zh: '假面', en: 'Masks' },
  { id: 'archive', n: '06', zh: '档案', en: 'Archive' },
  { id: 'models', n: '07', zh: '心智模型', en: 'Models' },
];

export interface ArchiveIntent {
  code?: string;
  query?: string;
}

export interface VitaCtx {
  source: VitaSource;
  client: VitaCoreMcpClient;
  mode: PersonaMode;
  setMode: (m: PersonaMode) => void;
  persona: PersonaContext | null;
  personaOverview: PersonaOverview | null;
  setServerDefaultMode: (modeId: string) => Promise<void>;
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
  const [mode, setMode] = useState<PersonaMode>('casual_chat');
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
    document.querySelector('.rooms a.on')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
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
      meta.setAttribute('content', theme === 'dream' ? '#070b15' : '#eef3f9');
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
        if (ov.modes.length > 0 && !ov.modes.some((m) => m.id === mode)) {
          setMode(ov.active_default_mode || ov.default_mode || ov.modes[0].id);
        }
      })
      .catch(() => {
        if (alive) setPersonaOverview(null);
      });
    return () => {
      alive = false;
    };
  }, [source, coreTick, bootstrapping, connected, mode]);

  useEffect(() => {
    if (bootstrapping || !connected) return;
    let alive = true;
    source.persona(mode).then((p) => alive && setPersona(p)).catch(() => alive && setPersona(null));
    source.core(mode).then((c) => alive && setCore(c)).catch(() => alive && setCore(null));
    return () => {
      alive = false;
    };
  }, [source, mode, coreTick, bootstrapping, connected]);

  const setServerDefaultMode = useCallback(
    async (modeId: string) => {
      const res = await source.setRuntimeMode(modeId);
      setPersonaOverview(res.overview);
      setMode(res.effective_mode || modeId);
      if (res.recall_fuse) setRecallFuse(res.recall_fuse);
      setCoreTick((x) => x + 1);
    },
    [source]
  );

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
        .getRuntimeMode()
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
          .getRuntimeMode()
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
    const isAdmin = tools.some((t) => t.name === 'dream_decide' || t.name === 'kb_review_proposal');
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
    mode,
    setMode,
    persona,
    personaOverview,
    setServerDefaultMode,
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
      <header className="topbar">
        <div className="topbar-inner">
          <a className="brand" href="#/core" aria-label="Vita 首页">
            <Mark />
            <span className="brand-word">Vita</span>
            <span className="brand-sub">孑遗千星 · pavo</span>
          </a>
          <nav className="rooms" aria-label="房间">
            {ROOMS.map((r) => (
              <a key={r.id} href={`#/${r.id}`} className={room === r.id ? 'on' : ''} aria-current={room === r.id ? 'page' : undefined}>
                <span className="rn">{r.n}</span>
                <span className="rz">{r.zh}</span>
              </a>
            ))}
            <a href="/vault/"><span className="rn">08</span><span className="rz">密匣</span></a>
          </nav>
          <div className="top-right">
            <button
              type="button"
              className="cmd-btn"
              title="全局指令与档案检索 (Cmd/Ctrl+K)"
              onClick={() => setPaletteOpen(true)}
            >
              ⌘K
            </button>
            <button title="系统连接与记忆抽取" className={`src-pill ${connected ? 'live' : 'offline'}`} onClick={() => setDrawerOpen(true)}>
              <i className={health?.ok ? 'dot ok' : 'dot'} />
              {bootstrapping
                ? '同步中…'
                : connected
                  ? `pavo${tenantOverride ? ` (${tenantOverride})` : ''} · ${health?.latencyMs ?? '—'}ms`
                  : '未连接 pavo'}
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
            {room === 'models' && <ModelsRoom key={hash + ctx.mode} ctx={ctx} />}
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
        mode={mode}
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
