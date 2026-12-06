import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { loadRememberedCredential, saveRememberedCredential } from './api/localCredential';
import { VitaCoreMcpClient } from './api/mcpClient';
import { LiveSource, SpecimenSource, type CoreSnapshot, type VitaSource } from './api/source';
import type { PersonaContext, PersonaMode, PersonaOverview } from './api/types';
import { CommandPalette } from './components/CommandPalette';
import { Mark } from './components/Mark';
import { SystemDrawer, type McpCapabilities } from './components/SystemDrawer';
import { isDreamHour } from './lib/voice';
import { ArchiveRoom } from './rooms/ArchiveRoom';
import { CanonRoom } from './rooms/CanonRoom';
import { CoreRoom } from './rooms/CoreRoom';
import { DreamRoom } from './rooms/DreamRoom';
import { GraveyardRoom } from './rooms/GraveyardRoom';
import { RecallRoom } from './rooms/RecallRoom';
import { TimeRoom } from './rooms/TimeRoom';

export type RoomId = 'core' | 'recall' | 'time' | 'dream' | 'graveyard' | 'canon' | 'archive';
export type CanonTab = 'overview' | 'persona' | 'tools';

const ROOMS: { id: RoomId; n: string; zh: string; en: string }[] = [
  { id: 'core', n: '00', zh: '核', en: 'Core' },
  { id: 'recall', n: '01', zh: '回忆', en: 'Recall' },
  { id: 'time', n: '02', zh: '时间', en: 'Bi-temporal' },
  { id: 'dream', n: '03', zh: '梦', en: 'Dream' },
  { id: 'graveyard', n: '04', zh: '墓园', en: 'Dead ends' },
  { id: 'canon', n: '05', zh: '宪法', en: 'L0' },
  { id: 'archive', n: '06', zh: '档案', en: 'Archive' },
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
  theme: 'day' | 'dream';
  capabilities: McpCapabilities;
  tenantOverride: string;
  pendingArchiveIntent: ArchiveIntent | null;
  clearArchiveIntent: () => void;
  pendingCanonTab: CanonTab | null;
  clearCanonTab: () => void;
  openPalette: () => void;
  go: (r: RoomId) => void;
  reloadCore: () => void;
}

type ThemePref = 'auto' | 'day' | 'dream';

const EMPTY_CAPS: McpCapabilities = {
  init: null,
  tools: [],
  resources: [],
  templates: [],
  isAdmin: false,
};

function roomFromHash(): RoomId {
  const h = window.location.hash.replace(/^#\/?/, '') as RoomId;
  return ROOMS.some((r) => r.id === h) ? h : 'core';
}

export default function App() {
  const client = useMemo(() => new VitaCoreMcpClient(), []);
  const specimen = useMemo(() => new SpecimenSource(), []);
  const [liveMode, setLiveMode] = useState(false);
  const [tenantOverride, setTenantOverride] = useState('');
  const source: VitaSource = useMemo(
    () => (liveMode ? new LiveSource(client, tenantOverride) : specimen),
    [liveMode, client, tenantOverride, specimen]
  );

  const [room, setRoom] = useState<RoomId>(roomFromHash);
  const [mode, setMode] = useState<PersonaMode>('casual_chat');
  const [persona, setPersona] = useState<PersonaContext | null>(null);
  const [personaOverview, setPersonaOverview] = useState<PersonaOverview | null>(null);
  const [core, setCore] = useState<CoreSnapshot | null>(null);
  const [health, setHealth] = useState<{ ok: boolean; latencyMs: number } | null>(null);
  const [capabilities, setCapabilities] = useState<McpCapabilities>(EMPTY_CAPS);
  const [themePref, setThemePref] = useState<ThemePref>('auto');
  const [clockDream, setClockDream] = useState(isDreamHour());
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [pendingArchiveIntent, setPendingArchiveIntent] = useState<ArchiveIntent | null>(null);
  const [pendingCanonTab, setPendingCanonTab] = useState<CanonTab | null>(null);
  const [coreTick, setCoreTick] = useState(0);

  useEffect(() => {
    const onHash = () => setRoom(roomFromHash());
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

  const theme: 'day' | 'dream' =
    room === 'dream' ? 'dream' : themePref === 'auto' ? (clockDream ? 'dream' : 'day') : themePref;

  useLayoutEffect(() => {
    document.documentElement.dataset.theme = theme;
  }, [theme]);

  useEffect(() => {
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
  }, [source, coreTick]);

  useEffect(() => {
    let alive = true;
    source.persona(mode).then((p) => alive && setPersona(p)).catch(() => alive && setPersona(null));
    source.core(mode).then((c) => alive && setCore(c)).catch(() => alive && setCore(null));
    return () => {
      alive = false;
    };
  }, [source, mode, coreTick]);

  const setServerDefaultMode = useCallback(
    async (modeId: string) => {
      const res = await source.setRuntimeMode(modeId);
      setPersonaOverview(res.overview);
      setMode(res.effective_mode || modeId);
      setCoreTick((x) => x + 1);
    },
    [source]
  );

  const refreshHealth = useCallback(() => {
    source.health().then(setHealth).catch(() => setHealth({ ok: false, latencyMs: 0 }));
  }, [source]);

  useEffect(() => {
    let alive = true;
    const ping = () => source.health().then((h) => alive && setHealth(h));
    ping();
    const t = setInterval(ping, 15_000);
    return () => {
      alive = false;
      clearInterval(t);
    };
  }, [source]);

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

  const connectLive = useCallback(async (key: string, remember?: boolean) => {
    client.setApiKey(key);
    try {
      const health = await client.checkHealth({ timeoutMs: 4000 });
      if (!health.ok) throw new Error(`/healthz 不可达（${health.statusText}）`);
      await client.callTool('get_persona_context', {});
    } catch (err) {
      client.clearApiKey();
      setLiveMode(false);
      setCapabilities(EMPTY_CAPS);
      throw err;
    }
    setLiveMode(true);
    await loadCapabilities();
    if (remember !== undefined) {
      try {
        saveRememberedCredential(remember ? key : '');
      } catch {
        throw new Error('已连接，但浏览器无法更新已保存的凭据。');
      }
    }
  }, [client, loadCapabilities]);

  const triedRememberedCredential = useRef(false);
  useEffect(() => {
    if (triedRememberedCredential.current) return;
    triedRememberedCredential.current = true;
    const key = loadRememberedCredential();
    if (key) void connectLive(key).catch(() => {});
  }, [connectLive]);

  const go = useCallback((r: RoomId) => {
    window.location.hash = `/${r}`;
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
    theme,
    capabilities,
    tenantOverride,
    pendingArchiveIntent,
    clearArchiveIntent: useCallback(() => setPendingArchiveIntent(null), []),
    pendingCanonTab,
    clearCanonTab: useCallback(() => setPendingCanonTab(null), []),
    openPalette: useCallback(() => setPaletteOpen(true), []),
    go,
    reloadCore: useCallback(() => setCoreTick((x) => x + 1), []),
  };

  return (
    <div className={`shell room-${room}`}>
      <header className="topbar">
        <a className="brand" href="#/core" aria-label="Vita 首页">
          <Mark />
          <span className="brand-word">Vita</span>
          <span className="brand-sub">Core · pavo</span>
        </a>
        <nav className="rooms" aria-label="房间">
          {ROOMS.map((r) => (
            <a key={r.id} href={`#/${r.id}`} className={room === r.id ? 'on' : ''} aria-current={room === r.id ? 'page' : undefined}>
              <span className="rn">{r.n}</span>
              <span className="rz">{r.zh}</span>
            </a>
          ))}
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
          <button className={`src-pill ${source.kind}`} onClick={() => setDrawerOpen(true)}>
            <i className={health?.ok ? 'dot ok' : 'dot'} />
            {source.kind === 'live'
              ? `pavo${tenantOverride ? ` (${tenantOverride})` : ''} · ${health?.latencyMs ?? '—'}ms`
              : '样本记忆'}
          </button>
          <button
            className="theme-btn"
            title="昼 / 夜 / 跟随时间"
            onClick={() => setThemePref((p) => (p === 'auto' ? (theme === 'day' ? 'dream' : 'day') : p === 'day' ? 'dream' : 'auto'))}
          >
            {themePref === 'auto' ? '自动' : themePref === 'day' ? '昼' : '夜'}
          </button>
        </div>
      </header>

      {source.kind === 'specimen' && room !== 'canon' && (
        <div className="specimen-ribbon">
          <span>样本</span>你看到的是一段虚构的记忆与知识档案，用来展示她如何记得、归档、遗忘与做梦。
          <button onClick={() => setDrawerOpen(true)}>接入我的 pavo →</button>
        </div>
      )}

      <main className="stage" key={room}>
        {room === 'core' && <CoreRoom ctx={ctx} />}
        {room === 'recall' && <RecallRoom ctx={ctx} />}
        {room === 'time' && <TimeRoom ctx={ctx} />}
        {room === 'dream' && <DreamRoom ctx={ctx} />}
        {room === 'graveyard' && <GraveyardRoom ctx={ctx} />}
        {room === 'canon' && <CanonRoom ctx={ctx} />}
        {room === 'archive' && <ArchiveRoom ctx={ctx} />}
      </main>

      <SystemDrawer
        open={drawerOpen}
        client={client}
        source={source}
        mode={mode}
        health={health}
        tenantOverride={tenantOverride}
        capabilities={capabilities}
        onTenantChange={(t) => setTenantOverride(t)}
        onConnectLive={connectLive}
        onSwitchSpecimen={() => {
          saveRememberedCredential('');
          client.clearApiKey();
          setLiveMode(false);
          setTenantOverride('');
          setCapabilities(EMPTY_CAPS);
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
