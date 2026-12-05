import { VitaCoreMcpClient } from './mcpClient';
import type {
  DreamInspectResult,
  GraphQueryResult,
  GraveyardEntry,
  InsightResult,
  MemoryBriefing,
  MemoryItem,
  PersonaContext,
  PersonaMode,
  RecallPacket,
} from './types';
import { MODE_FACES, type Mote } from '../data/model';
import {
  SPECIMEN_DREAM,
  SPECIMEN_EDGES,
  SPECIMEN_GRAVEYARD,
  SPECIMEN_MENTAL_MODELS,
  SPECIMEN_MOTES,
  SPECIMEN_NODES,
} from '../data/specimen';
import { retention, strengthDays } from '../lib/forgetting';

export type SourceKind = 'live' | 'specimen';

export interface CoreSnapshot {
  motes: Mote[];
  graph: GraphQueryResult;
  graveyard: GraveyardEntry[];
  briefing: MemoryBriefing;
}

export interface VitaSource {
  kind: SourceKind;
  health(): Promise<{ ok: boolean; latencyMs: number }>;
  persona(mode: PersonaMode): Promise<PersonaContext>;
  core(mode: PersonaMode): Promise<CoreSnapshot>;
  recall(query: string, mode: PersonaMode): Promise<RecallPacket>;
  graph(query: string, mode: PersonaMode, asOf?: string): Promise<GraphQueryResult>;
  deadEnds(query: string): Promise<GraveyardEntry[]>;
  dream(): Promise<DreamInspectResult | null>;
  decideDream(runId: string, action: 'accept' | 'partial_accept' | 'reject', exclude: string[]): Promise<void>;
  triggerDream(): Promise<string>;
  remember(summary: string, channel: 'explicit' | 'subconscious', scope: string): Promise<InsightResult>;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const arr = <T,>(v: T[] | null | undefined): T[] => (Array.isArray(v) ? v : []);

/* ---------------------------------------------------------------- live -- */

export class LiveSource implements VitaSource {
  kind: SourceKind = 'live';
  constructor(private client: VitaCoreMcpClient) {}

  async health() {
    const h = await this.client.checkHealth({ timeoutMs: 4000 });
    return { ok: h.ok, latencyMs: h.latencyMs };
  }

  async persona(mode: PersonaMode) {
    const { result } = await this.client.callTool<PersonaContext>('get_persona_context', { mode });
    return result;
  }

  async core(mode: PersonaMode): Promise<CoreSnapshot> {
    const [b, g, d] = await Promise.allSettled([
      this.client.callTool<MemoryBriefing>('memory_briefing', { mode }),
      this.client.callTool<GraphQueryResult>('query_graph', { query_text: '我', mode, max_results: 40 }),
      this.client.callTool<{ entries: GraveyardEntry[] | null }>('check_dead_ends', { query: '', max_results: 12 }),
    ]);
    const briefing: MemoryBriefing =
      b.status === 'fulfilled'
        ? b.value.result
        : { tenant_id: 'default', active_scopes: [], key_facts: [], mental_models: [], dead_ends: [] };
    const graph: GraphQueryResult = g.status === 'fulfilled' ? g.value.result : { seed_entities: [], edges: [] };
    const graveyard = d.status === 'fulfilled' ? arr(d.value.result.entries) : arr(briefing.dead_ends);
    const motes: Mote[] = [
      ...arr(briefing.key_facts).map((f, i) => itemToMote(f, i)),
      ...arr(briefing.mental_models).map<Mote>((mm) => ({
        id: mm.model_page_id,
        kind: 'mental_model',
        text: mm.title,
        scope: mm.scope_domain,
        channel: 'explicit',
        ageDays: (Date.now() - Date.parse(mm.updated_at)) / 86_400_000 || 0,
        importance: 0.8,
        arousal: 0.2,
        recallCount: mm.evidence_count,
        contradictions: 0,
        pinned: mm.is_pinned_briefing,
      })),
    ];
    return { motes, graph, graveyard, briefing };
  }

  async recall(query: string, mode: PersonaMode) {
    const { result } = await this.client.callTool<RecallPacket>('recall_memory', {
      query,
      mode,
      include_graveyard: true,
    });
    return {
      ...result,
      explicit_facts: arr(result.explicit_facts),
      subconscious_hints: arr(result.subconscious_hints),
      graveyard_warnings: arr(result.graveyard_warnings),
      pinned_mental_models: arr(result.pinned_mental_models),
    };
  }

  async graph(query: string, mode: PersonaMode, asOf?: string) {
    const { result } = await this.client.callTool<GraphQueryResult>('query_graph', {
      query_text: query,
      mode,
      as_of: asOf,
      max_depth: 2,
      max_results: 60,
    });
    return { ...result, seed_entities: arr(result.seed_entities), edges: arr(result.edges) };
  }

  async deadEnds(query: string) {
    const { result } = await this.client.callTool<{ entries: GraveyardEntry[] | null }>('check_dead_ends', {
      query,
      max_results: 20,
    });
    return arr(result.entries);
  }

  async dream() {
    try {
      const { result } = await this.client.callTool<DreamInspectResult>('dream_inspect', { include_human_diary: true });
      return result?.run ? result : null;
    } catch {
      return null;
    }
  }

  async decideDream(runId: string, action: 'accept' | 'partial_accept' | 'reject', exclude: string[]) {
    await this.client.callTool('dream_decide', {
      dream_run_id: runId,
      action,
      exclude_proposal_ids: action === 'partial_accept' ? exclude : undefined,
    });
  }

  async triggerDream() {
    const { result } = await this.client.callTool<{ job_id: string }>('dream_trigger', {});
    return result.job_id;
  }

  async remember(summary: string, channel: 'explicit' | 'subconscious', scope: string) {
    const { result } = await this.client.callTool<InsightResult>('record_insight', {
      summary,
      disclosure_channel: channel,
      scope_domain: scope,
    });
    return result;
  }
}

function itemToMote(f: MemoryItem, i: number): Mote {
  // MCP 不暴露情景的时间与强度，用召回分数近似：分数越高越靠近核心。
  const score = Math.max(0, Math.min(1, f.score || 0.5));
  return {
    id: f.id || `live-${i}`,
    kind: (f.kind as Mote['kind']) || 'fact',
    text: f.content,
    scope: f.scope_domain,
    channel: f.disclosure_channel === 'subconscious' ? 'subconscious' : 'explicit',
    ageDays: (1 - score) * 60,
    importance: score,
    arousal: 0.3,
    recallCount: 1,
    contradictions: 0,
    pinned: false,
    estimated: true,
  };
}

/* ------------------------------------------------------------ specimen -- */

function allowedFor(mode: PersonaMode) {
  const face = MODE_FACES.find((f) => f.id === mode) ?? MODE_FACES[0];
  return (scope: string) => {
    if (face.blocked.includes('*')) return false;
    if (face.blocked.includes(scope)) return false;
    return true;
  };
}

function tokenize(s: string) {
  const lower = s.toLowerCase();
  const words = lower.match(/[a-z0-9_.]+/g) ?? [];
  const han = (lower.match(/[\u4e00-\u9fff]/g) ?? []).join('');
  const bigrams: string[] = [];
  for (let i = 0; i < han.length - 1; i++) bigrams.push(han.slice(i, i + 2));
  return new Set([...words, ...bigrams, ...(han.length === 1 ? [han] : [])]);
}

function overlap(q: Set<string>, text: string) {
  if (q.size === 0) return 0;
  const t = tokenize(text);
  let hit = 0;
  q.forEach((w) => t.has(w) && hit++);
  return hit / q.size;
}

export class SpecimenSource implements VitaSource {
  kind: SourceKind = 'specimen';

  async health() {
    await sleep(60);
    return { ok: true, latencyMs: 18 + Math.round(Math.random() * 30) };
  }

  async persona(mode: PersonaMode): Promise<PersonaContext> {
    const face = MODE_FACES.find((f) => f.id === mode) ?? MODE_FACES[0];
    return {
      persona_id: 'vitacore-vita-desensitized',
      display_name: '薇塔',
      playful_short_name: '小薇',
      git_commit_sha: '8b12bda2c288a5acdeb12f2bde8e15d127458447',
      canonical_hash: 'baf517518a890435e8167242cff78f6cba8485faa4e81e9efc229e5677d34920',
      active_mode: mode,
      mode_label: face.label,
      style_directive: face.directive,
      allowed_domains: face.allowed,
      blocked_domains: face.blocked,
      tilde_allowed: mode !== 'work_engineering',
      playful_self_allowed: mode === 'casual_chat',
      static_shell: '## L0 人格\n（样本模式：连接 pavo 后显示真实编译壳）',
      immutable_rule_ids: ['IR-001', 'IR-002', 'IR-003', 'IR-004', 'IR-005'],
      read_only_l0: true,
    };
  }

  async core(mode: PersonaMode): Promise<CoreSnapshot> {
    await sleep(120);
    const ok = allowedFor(mode);
    return {
      motes: SPECIMEN_MOTES,
      graph: { seed_entities: SPECIMEN_NODES, edges: SPECIMEN_EDGES.filter((e) => ok(e.scope_domain)) },
      graveyard: SPECIMEN_GRAVEYARD,
      briefing: {
        tenant_id: 'default',
        active_scopes: MODE_FACES.find((f) => f.id === mode)?.allowed ?? [],
        key_facts: [],
        mental_models: SPECIMEN_MENTAL_MODELS.filter((x) => ok(x.scope_domain)),
        dead_ends: SPECIMEN_GRAVEYARD,
      },
    };
  }

  async recall(query: string, mode: PersonaMode): Promise<RecallPacket> {
    const started = performance.now();
    await sleep(25 + Math.random() * 50);
    const q = tokenize(query);
    const ok = allowedFor(mode);
    const omitted: Record<string, number> = {};
    const scored = SPECIMEN_MOTES.filter((x) => x.kind !== 'graveyard')
      .map((x) => {
        const r = retention(x.ageDays, strengthDays(x));
        const rel = overlap(q, x.text);
        return { x, r, score: rel * (0.55 + 0.45 * r) };
      })
      .filter((s) => s.score > 0.04)
      .sort((a, b) => b.score - a.score);
    const items: MemoryItem[] = [];
    for (const s of scored) {
      if (!ok(String(s.x.scope))) {
        omitted.scope_blocked = (omitted.scope_blocked ?? 0) + 1;
        continue;
      }
      if (s.r < 0.08 && !s.x.pinned) {
        omitted.archived = (omitted.archived ?? 0) + 1;
        continue;
      }
      items.push({
        id: s.x.id,
        kind: s.x.kind,
        content: s.x.text,
        scope_domain: String(s.x.scope),
        disclosure_channel: s.x.channel,
        mention_policy: s.x.channel === 'subconscious' ? 'silent_calibration' : 'may_mention',
        score: Math.min(0.99, s.score),
        token_estimate: Math.ceil(s.x.text.length * 0.9),
      });
    }
    const top = items.slice(0, 9);
    const graveyard: MemoryItem[] = SPECIMEN_GRAVEYARD.map((g) => ({
      g,
      s: overlap(q, `${g.title} ${g.trigger_condition} ${g.abandoned_approach} ${g.working_alternative}`),
    }))
      .filter((v) => v.s > 0.05)
      .slice(0, 2)
      .map((v) => ({
        id: v.g.rule_id,
        kind: 'graveyard',
        content: `${v.g.title} —— ${v.g.failure_reason}。改用：${v.g.working_alternative}`,
        scope_domain: 'work',
        disclosure_channel: 'explicit',
        mention_policy: 'warn',
        score: v.s,
        token_estimate: 60,
      }));
    if (items.length > top.length) omitted.budget = items.length - top.length;
    const explicit = top.filter((i) => i.disclosure_channel === 'explicit');
    const sub = top.filter((i) => i.disclosure_channel === 'subconscious');
    const included = [...top, ...graveyard].reduce((a, i) => a + i.token_estimate, 0);
    return {
      explicit_facts: mode === 'incognito' ? [] : explicit,
      subconscious_hints: mode === 'incognito' ? [] : sub,
      graveyard_warnings: mode === 'incognito' ? [] : graveyard,
      pinned_mental_models: SPECIMEN_MENTAL_MODELS.filter((x) => ok(x.scope_domain)).map((x) => x.title),
      included_tokens: mode === 'incognito' ? 0 : included,
      omitted_diagnostics: omitted,
      latency_ms: Math.round(performance.now() - started),
      degraded: false,
    };
  }

  async graph(query: string, mode: PersonaMode, asOf?: string): Promise<GraphQueryResult> {
    await sleep(80);
    const ok = allowedFor(mode);
    const t = asOf ? Date.parse(asOf) : Date.now();
    const q = query.trim();
    const edges = SPECIMEN_EDGES.filter((e) => ok(e.scope_domain)).filter((e) => {
      const from = Date.parse(e.valid_from);
      const to = e.valid_to ? Date.parse(e.valid_to) : Infinity;
      return from <= t && t < to;
    }).filter((e) => !q || q === '我' || `${e.src_name}${e.dst_name}${e.fact_sentence}`.includes(q));
    return { seed_entities: SPECIMEN_NODES, edges };
  }

  async deadEnds(query: string) {
    await sleep(70);
    const q = tokenize(query);
    if (q.size === 0) return SPECIMEN_GRAVEYARD;
    return SPECIMEN_GRAVEYARD.map((g) => ({
      ...g,
      similarity: overlap(q, `${g.title}${g.trigger_condition}${g.abandoned_approach}${g.failure_reason}`),
    }))
      .filter((g) => g.similarity > 0)
      .sort((a, b) => b.similarity - a.similarity);
  }

  async dream() {
    await sleep(100);
    return SPECIMEN_DREAM;
  }

  async decideDream() {
    await sleep(500);
  }

  async triggerDream() {
    await sleep(400);
    return 'specimen-job';
  }

  async remember(): Promise<InsightResult> {
    await sleep(300);
    return { trust_state: 'candidate', blocked_by_tombstone: false, redacted_secrets: 0 };
  }
}

/** 规范化后的完整时间线（实时模式下 query_graph 只返回当前活跃切片）。 */
export const SPECIMEN_TIMELINE = SPECIMEN_EDGES;
