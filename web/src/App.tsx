import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { VitaCoreMcpClient } from './api/mcpClient';
import { LiveSource, SpecimenSource, type CoreSnapshot, type VitaSource } from './api/source';
import type { PersonaContext, PersonaMode } from './api/types';
import { Mark } from './components/Mark';
import { isDreamHour } from './lib/voice';
import { CoreRoom } from './rooms/CoreRoom';
import { RecallRoom } from './rooms/RecallRoom';
import { TimeRoom } from './rooms/TimeRoom';
import { DreamRoom } from './rooms/DreamRoom';
import { GraveyardRoom } from './rooms/GraveyardRoom';
import { CanonRoom } from './rooms/CanonRoom';

export type RoomId = 'core' | 'recall' | 'time' | 'dream' | 'graveyard' | 'canon';

const ROOMS: { id: RoomId; n: string; zh: string; en: string }[] = [
  { id: 'core', n: '00', zh: '核', en: 'Core' },
  { id: 'recall', n: '01', zh: '回忆', en: 'Recall' },
  { id: 'time', n: '02', zh: '时间', en: 'Bi-temporal' },
  { id: 'dream', n: '03', zh: '梦', en: 'Dream' },
  { id: 'graveyard', n: '04', zh: '墓园', en: 'Dead ends' },
  { id: 'canon', n: '05', zh: '宪法', en: 'L0' },
];

export interface VitaCtx {
  source: VitaSource;
  mode: PersonaMode;
  setMode: (m: PersonaMode) => void;
  persona: PersonaContext | null;
  core: CoreSnapshot | null;
  health: { ok: boolean; latencyMs: number } | null;
  theme: 'day' | 'dream';
  go: (r: RoomId) => void;
  reloadCore: () => void;
}

type ThemePref = 'auto' | 'day' | 'dream';

function roomFromHash(): RoomId {
  const h = window.location.hash.replace(/^#\/?/, '') as RoomId;
  return ROOMS.some((r) => r.id === h) ? h : 'core';
}

export default function App() {
  // 运行期 Key 只活在这个 client 实例的内存字段里，刷新即清空。
  const client = useMemo(() => new VitaCoreMcpClient(), []);
  const specimen = useMemo(() => new SpecimenSource(), []);
  const [source, setSource] = useState<VitaSource>(specimen);
  const [room, setRoom] = useState<RoomId>(roomFromHash);
  const [mode, setMode] = useState<PersonaMode>('casual_chat');
  const [persona, setPersona] = useState<PersonaContext | null>(null);
  const [core, setCore] = useState<CoreSnapshot | null>(null);
  const [health, setHealth] = useState<{ ok: boolean; latencyMs: number } | null>(null);
  const [themePref, setThemePref] = useState<ThemePref>('auto');
  const [clockDream, setClockDream] = useState(isDreamHour());
  const [keyOpen, setKeyOpen] = useState(false);
  const [coreTick, setCoreTick] = useState(0);

  useEffect(() => {
    const onHash = () => setRoom(roomFromHash());
    window.addEventListener('hashchange', onHash);
    const timer = setInterval(() => setClockDream(isDreamHour()), 60_000);
    return () => {
      window.removeEventListener('hashchange', onHash);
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
    source.persona(mode).then((p) => alive && setPersona(p)).catch(() => alive && setPersona(null));
    source.core(mode).then((c) => alive && setCore(c)).catch(() => alive && setCore(null));
    return () => {
      alive = false;
    };
  }, [source, mode, coreTick]);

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

  const go = useCallback((r: RoomId) => {
    window.location.hash = `/${r}`;
  }, []);

  const ctx: VitaCtx = {
    source,
    mode,
    setMode,
    persona,
    core,
    health,
    theme,
    go,
    reloadCore: () => setCoreTick((x) => x + 1),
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
          <button className={`src-pill ${source.kind}`} onClick={() => setKeyOpen((v) => !v)}>
            <i className={health?.ok ? 'dot ok' : 'dot'} />
            {source.kind === 'live' ? `pavo · ${health?.latencyMs ?? '—'}ms` : '样本记忆'}
          </button>
          <button
            className="theme-btn"
            title="昼 / 夜 / 跟随时间"
            onClick={() => setThemePref((p) => (p === 'auto' ? (theme === 'day' ? 'dream' : 'day') : p === 'day' ? 'dream' : 'auto'))}
          >
            {themePref === 'auto' ? '自动' : themePref === 'day' ? '昼' : '夜'}
          </button>
        </div>
        {keyOpen && (
          <KeyPopover
            client={client}
            live={source.kind === 'live'}
            onLive={() => {
              setSource(new LiveSource(client));
              setKeyOpen(false);
            }}
            onSpecimen={() => {
              client.clearApiKey();
              setSource(specimen);
              setKeyOpen(false);
            }}
            onClose={() => setKeyOpen(false)}
          />
        )}
      </header>

      {source.kind === 'specimen' && room !== 'canon' && (
        <div className="specimen-ribbon">
          <span>样本</span>你看到的是一段虚构的记忆，用来展示她如何记得、遗忘与做梦。
          <button onClick={() => setKeyOpen(true)}>接入我的 pavo →</button>
        </div>
      )}

      <main className="stage" key={room}>
        {room === 'core' && <CoreRoom ctx={ctx} />}
        {room === 'recall' && <RecallRoom ctx={ctx} />}
        {room === 'time' && <TimeRoom ctx={ctx} />}
        {room === 'dream' && <DreamRoom ctx={ctx} />}
        {room === 'graveyard' && <GraveyardRoom ctx={ctx} />}
        {room === 'canon' && <CanonRoom ctx={ctx} />}
      </main>
    </div>
  );
}

function KeyPopover(props: {
  client: VitaCoreMcpClient;
  live: boolean;
  onLive: () => void;
  onSpecimen: () => void;
  onClose: () => void;
}) {
  const [key, setKey] = useState('');
  const [state, setState] = useState<'idle' | 'busy' | 'error'>('idle');
  const [msg, setMsg] = useState('');
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    inputRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') props.onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [props]);

  const connect = async () => {
    setState('busy');
    props.client.setApiKey(key);
    setKey('');
    try {
      const h = await props.client.checkHealth({ timeoutMs: 4000 });
      if (!h.ok) throw new Error(`/healthz 不可达（${h.statusText}）`);
      await props.client.callTool('get_persona_context', {});
      props.onLive();
    } catch (e) {
      props.client.clearApiKey();
      setState('error');
      setMsg(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="key-pop" role="dialog" aria-label="接入 pavo">
      <h4>接入本机 pavo</h4>
      <p>通过同源 <code>/healthz</code> 与 <code>/mcp</code> 连接。Key 只留在这一页的内存里，刷新即忘——她对你的钥匙也很守口如瓶。</p>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void connect();
        }}
      >
        <input
          ref={inputRef}
          type="password"
          autoComplete="off"
          placeholder="PAVO_ADMIN_API_KEY 或 PAVO_MEMORY_API_KEY"
          value={key}
          onChange={(e) => setKey(e.target.value)}
        />
        <button type="submit" disabled={state === 'busy'}>
          {state === 'busy' ? '握手中…' : '连接'}
        </button>
      </form>
      {state === 'error' && <p className="err">{msg}</p>}
      <div className="key-foot">
        {props.live ? (
          <button className="link" onClick={props.onSpecimen}>断开并回到样本记忆</button>
        ) : (
          <span>当前：样本记忆</span>
        )}
        <button className="link" onClick={props.onClose}>关闭</button>
      </div>
    </div>
  );
}
