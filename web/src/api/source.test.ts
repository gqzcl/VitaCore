import { describe, expect, it, vi } from 'vitest';
import {
  ANONYMOUS_MOTE_TEXT,
  describeCoreEmptyState,
  EXPLICIT_ASK_ONLY_MOTE_TEXT,
  LiveSource,
  resolveCoreEpisodeScopes,
  summarizeCoreTide,
} from './source';
import { VitaCoreMcpClient } from './mcpClient';
import type { AdminMemoryCounts, MemoryBriefing, MemoryEpisodeRecord } from './types';
import { defaultRange, searchOptions } from '../components/MemoryEvidence';

describe('memory analysis', () => {
  it('keeps the local calendar offset and rejects missing or inverted windows', () => {
    const anchor = '2026-12-12T00:10';
    const options = searchOptions({ ...defaultRange, period: 'anchor', anchor });
    expect(options.query_timestamp).toMatch(/^2026-12-12T00:10:00[+-]\d\d:\d\d$/);
    expect(Date.parse(options.query_timestamp!)).toBe(Date.parse(anchor));
    const range = { ...defaultRange, period: 'window', start: anchor };
    expect(() => searchOptions(range)).toThrow();
    expect(() => searchOptions({ ...range, end: anchor })).toThrow();
    expect(() => searchOptions({ ...range, end: '2026-11-12T00:10' })).toThrow();
    expect(searchOptions({ ...range, end: '2026-12-13T00:10', anchor })).not.toHaveProperty('query_timestamp');
  });

  it('forwards scope, window and trace and defaults to read-only reflection', async () => {
    const fetchImpl = vi.fn(async (_url: RequestInfo | URL, _options?: RequestInit) =>
      Response.json({ jsonrpc: '2.0', id: 1, result: { structuredContent: { observations: [], rounds: [{ strategy: 'topic', added: 0 }] } } }));
    const source = new LiveSource(new VitaCoreMcpClient({ fetchImpl }), 'test');
    const range = searchOptions({ ...defaultRange, scope: 'work', period: 'window', start: '2026-12-01T00:00', end: '2026-12-08T00:00' });
    await source.recall('部署', 'work_engineering', { ...range, trace: true });
    const report = await source.reflect('部署', 'work_engineering', range);
    await source.reflect('部署', 'work_engineering', { ...range, read_only: false });
    const calls = fetchImpl.mock.calls.map(([, init]) => JSON.parse(String(init?.body)).params);
    expect(calls[0].arguments).toMatchObject({ trace: true, scopes: ['work'], time_window: range.time_window });
    expect(calls[1]).toEqual({ name: 'reflect_synthesis', arguments: { ...range, read_only: true, topic: '部署', mode: 'work_engineering', tenant_id: 'test' } });
    expect(calls[2].arguments.read_only).toBe(false);
    expect(report.rounds?.[0].added).toBe(0);
  });
});

describe('live memory ledger', () => {
  it('preserves filters, tenant and admin credentials and normalizes null lists', async () => {
    const fetchImpl = vi.fn(async (_url: RequestInfo | URL, _options?: RequestInit) =>
      Response.json({ episodes: null, edges: [{ edge_id: 'e' }] }));
    const client = new VitaCoreMcpClient({ fetchImpl });
    client.setApiKey('test-admin');
    const source = new LiveSource(client, '租户');
    const snap = await source.adminMemories({ q: '中文 & Go', limit: 25, include_quarantined: true });
    const [path, options] = fetchImpl.mock.calls[0];
    const url = new URL(String(path), 'http://localhost');
    expect(Object.fromEntries(url.searchParams)).toEqual({
      q: '中文 & Go', tenant_id: '租户', limit: '25', include_quarantined: 'true',
    });
    expect(new Headers(options?.headers).get('X-Admin-Api-Key')).toBe('test-admin');
    expect(snap.episodes).toEqual([]);
    expect(snap.candidate_facts).toEqual([]);
    expect(snap.edges).toEqual([{ edge_id: 'e' }]);
    await source.adminReviewProposal('p', 'reject');
    expect(JSON.parse(String(fetchImpl.mock.calls[1][1]?.body))).toEqual({
      tenant_id: '租户', proposal_id: 'p', action: 'reject',
    });
    await source.adminDeleteEpisode('e', true, '更正');
    expect(fetchImpl.mock.calls[2][1]?.method).toBe('DELETE');
    expect(new URL(String(fetchImpl.mock.calls[2][0]), url).searchParams.get('reason')).toBe('更正');
  });
});

function makeEpisode(overrides: Partial<MemoryEpisodeRecord>): MemoryEpisodeRecord {
  const now = new Date().toISOString();
  return {
    episode_id: 'ep-default',
    scope_domain: 'general',
    thematic_scope: 'conversation',
    summary_text: '默认情景摘要',
    source_session_id: 's1',
    occurred_at: now,
    source_trust_tier: 'user_explicit',
    trust_state: 'verified',
    lifecycle_state: 'active',
    disclosure_channel: 'explicit',
    mention_policy: 'proactive_ok',
    importance_score: 0.7,
    arousal_score: 0.3,
    recall_count: 2,
    contradiction_cnt: 0,
    is_pinned: false,
    created_at: now,
    ...overrides,
  };
}

function makeCounts(overrides: Partial<AdminMemoryCounts> = {}): AdminMemoryCounts {
  return {
    episodes_total: 0,
    edges_total: 0,
    pending_edges: 0,
    pending_episodes: 0,
    pending_proposals: 0,
    quarantined_total: 0,
    ...overrides,
  };
}

function createCoreMockFetch(opts: {
  briefing?: MemoryBriefing | Error;
  adminResponse?: Response | (() => Response);
}) {
  const urls: string[] = [];
  const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    urls.push(path);
    if (path.startsWith('/admin/api/memories')) {
      if (typeof opts.adminResponse === 'function') return opts.adminResponse();
      if (opts.adminResponse) return opts.adminResponse;
      return Response.json({
        tenant_id: 'test',
        counts: makeCounts(),
        episodes: [],
        edges: [],
        candidate_facts: [],
        candidate_episodes: [],
        edit_proposals: [],
      });
    }
    const rpc = JSON.parse(String(init?.body));
    const toolName = rpc.params?.name;
    if (toolName === 'memory_briefing') {
      if (opts.briefing instanceof Error) {
        return Response.json({
          jsonrpc: '2.0',
          id: rpc.id,
          error: { code: -32000, message: opts.briefing.message },
        });
      }
      return Response.json({
        jsonrpc: '2.0',
        id: rpc.id,
        result: {
          structuredContent: opts.briefing ?? {
            tenant_id: 'test',
            active_scopes: ['general', 'personal_life', 'knowledge'],
            key_facts: [],
            mental_models: [],
            dead_ends: [],
          },
        },
      });
    }
    if (toolName === 'query_graph') {
      return Response.json({
        jsonrpc: '2.0',
        id: rpc.id,
        result: { structuredContent: { seed_entities: [], edges: [] } },
      });
    }
    if (toolName === 'check_dead_ends') {
      return Response.json({
        jsonrpc: '2.0',
        id: rpc.id,
        result: { structuredContent: { entries: [] } },
      });
    }
    throw new Error(`unexpected request: ${path} ${toolName}`);
  });
  return { fetchImpl, urls };
}

describe('core snapshot L2 episodes, privacy and empty states', () => {
  it('loads valid active L2 episodes for admin, enforces scopes & privacy, and keeps briefing compact', async () => {
    const counts = makeCounts({ episodes_total: 12, edges_total: 0, pending_episodes: 1 });
    const episodes: MemoryEpisodeRecord[] = [
      makeEpisode({
        episode_id: 'ep-ok-1',
        scope_domain: 'personal_life',
        summary_text: '周末去爬山看日出',
        trust_state: 'verified',
        lifecycle_state: 'active',
        disclosure_channel: 'explicit',
        mention_policy: 'proactive_ok',
        importance_score: 0.85,
        arousal_score: 0.6,
        recall_count: 4,
        contradiction_cnt: 1,
        is_pinned: true,
      }),
      makeEpisode({
        episode_id: 'ep-ok-2',
        scope_domain: 'general',
        summary_text: '偏好结论先行的回答风格',
        trust_state: 'corroborated',
        lifecycle_state: 'active',
        disclosure_channel: 'explicit',
        mention_policy: 'proactive_ok',
      }),
      makeEpisode({
        episode_id: 'ep-implicit',
        scope_domain: 'personal_life',
        summary_text: '秘密-implicit_only-绝不能泄露',
        trust_state: 'verified',
        lifecycle_state: 'active',
        disclosure_channel: 'explicit',
        mention_policy: 'implicit_only',
      }),
      makeEpisode({
        episode_id: 'ep-subconscious',
        scope_domain: 'general',
        summary_text: '秘密-subconscious-绝不能泄露',
        trust_state: 'corroborated',
        lifecycle_state: 'active',
        disclosure_channel: 'subconscious',
        mention_policy: 'proactive_ok',
      }),
      makeEpisode({
        episode_id: 'ep-ask-only',
        scope_domain: 'knowledge',
        summary_text: '秘密-explicit_ask_only-不能直接展示',
        trust_state: 'verified',
        lifecycle_state: 'active',
        disclosure_channel: 'explicit',
        mention_policy: 'explicit_ask_only',
      }),
      makeEpisode({
        episode_id: 'ep-dnm',
        scope_domain: 'general',
        summary_text: '秘密-do_not_mention-必须丢弃',
        trust_state: 'verified',
        lifecycle_state: 'active',
        disclosure_channel: 'explicit',
        mention_policy: 'do_not_mention',
      }),
      makeEpisode({
        episode_id: 'ep-candidate',
        scope_domain: 'general',
        summary_text: '候选-不应出现',
        trust_state: 'candidate',
        lifecycle_state: 'active',
      }),
      makeEpisode({
        episode_id: 'ep-quarantined',
        scope_domain: 'general',
        summary_text: '隔离-不应出现',
        trust_state: 'quarantined',
        lifecycle_state: 'active',
      }),
      makeEpisode({
        episode_id: 'ep-rejected',
        scope_domain: 'general',
        summary_text: '驳回-不应出现',
        trust_state: 'rejected',
        lifecycle_state: 'active',
      }),
      makeEpisode({
        episode_id: 'ep-deprioritised',
        scope_domain: 'general',
        summary_text: '退潮-非活动不应出现',
        trust_state: 'verified',
        lifecycle_state: 'deprioritised',
      }),
      makeEpisode({
        episode_id: 'ep-archived',
        scope_domain: 'general',
        summary_text: '归档-非活动不应出现',
        trust_state: 'verified',
        lifecycle_state: 'archived',
      }),
      makeEpisode({
        episode_id: 'ep-out-of-scope',
        scope_domain: 'work',
        summary_text: '越界工作域-不应在当前简报范围出现',
        trust_state: 'verified',
        lifecycle_state: 'active',
      }),
    ];

    const { fetchImpl, urls } = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: ['general', 'personal_life', 'knowledge'],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
      adminResponse: Response.json({
        tenant_id: 'test',
        counts,
        episodes,
        edges: [],
        candidate_facts: [],
        candidate_episodes: [],
        edit_proposals: [],
      }),
    });

    const client = new VitaCoreMcpClient({ fetchImpl });
    client.setApiKey('admin-key');
    const source = new LiveSource(client, 'test');
    const snap = await source.core('casual_chat');

    // Compact briefing must remain untouched
    expect(snap.briefing.key_facts).toEqual([]);
    expect(snap.briefing.mental_models).toEqual([]);
    expect(snap.adminCounts).toEqual(counts);
    expect(snap.briefingError).toBeUndefined();
    expect(urls.some((u) => u.startsWith('/admin/api/memories'))).toBe(true);

    expect(snap.motes.map((m) => m.id)).toEqual([
      'ep-ok-1',
      'ep-ok-2',
      'ep-implicit',
      'ep-subconscious',
      'ep-ask-only',
    ]);

    const ok1 = snap.motes.find((m) => m.id === 'ep-ok-1')!;
    expect(ok1).toMatchObject({
      kind: 'episode',
      text: '周末去爬山看日出',
      scope: 'personal_life',
      channel: 'explicit',
      importance: 0.85,
      arousal: 0.6,
      recallCount: 4,
      contradictions: 1,
      pinned: true,
      estimated: false,
    });

    const implicitMote = snap.motes.find((m) => m.id === 'ep-implicit')!;
    expect(implicitMote.channel).toBe('subconscious');
    expect(implicitMote.text).toBe(ANONYMOUS_MOTE_TEXT);

    const subMote = snap.motes.find((m) => m.id === 'ep-subconscious')!;
    expect(subMote.channel).toBe('subconscious');
    expect(subMote.text).toBe(ANONYMOUS_MOTE_TEXT);

    const askOnlyMote = snap.motes.find((m) => m.id === 'ep-ask-only')!;
    expect(askOnlyMote.channel).toBe('explicit');
    expect(askOnlyMote.text).toBe(EXPLICIT_ASK_ONLY_MOTE_TEXT);

    const serialized = JSON.stringify(snap.motes);
    expect(serialized).not.toContain('秘密-implicit_only-绝不能泄露');
    expect(serialized).not.toContain('秘密-subconscious-绝不能泄露');
    expect(serialized).not.toContain('秘密-explicit_ask_only-不能直接展示');
    expect(serialized).not.toContain('秘密-do_not_mention-必须丢弃');
    expect(serialized).not.toContain('越界工作域');
  });

  it('sanitizes briefing key_facts privacy policies and deduplicates overlapping IDs without mutating briefing', async () => {
    const { fetchImpl } = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: ['general'],
        key_facts: [
          {
            id: 'f-shared',
            kind: 'fact',
            content: '明示事实',
            scope_domain: 'general',
            disclosure_channel: 'explicit',
            mention_policy: 'proactive_ok',
            score: 0.9,
            token_estimate: 10,
          },
          {
            id: 'f-imp',
            kind: 'fact',
            content: '隐私事实-implicit',
            scope_domain: 'general',
            disclosure_channel: 'explicit',
            mention_policy: 'implicit_only',
            score: 0.8,
            token_estimate: 10,
          },
          {
            id: 'f-ask',
            kind: 'fact',
            content: '隐私事实-ask-only',
            scope_domain: 'general',
            disclosure_channel: 'explicit',
            mention_policy: 'explicit_ask_only',
            score: 0.8,
            token_estimate: 10,
          },
        ],
        mental_models: [],
        dead_ends: [],
      },
      adminResponse: Response.json({
        tenant_id: 'test',
        counts: makeCounts({ episodes_total: 1, edges_total: 3 }),
        episodes: [makeEpisode({ episode_id: 'f-shared', scope_domain: 'general', summary_text: '重复 ID 情景' })],
        edges: [],
        candidate_facts: [],
        candidate_episodes: [],
        edit_proposals: [],
      }),
    });

    const source = new LiveSource(new VitaCoreMcpClient({ fetchImpl }), 'test');
    const snap = await source.core('casual_chat');

    expect(snap.briefing.key_facts).toHaveLength(3);
    expect(snap.motes.map((m) => m.id)).toEqual(['f-shared', 'f-imp', 'f-ask']);
    expect(snap.motes[1]).toMatchObject({ channel: 'subconscious', text: ANONYMOUS_MOTE_TEXT });
    expect(snap.motes[2]).toMatchObject({ channel: 'explicit', text: EXPLICIT_ASK_ONLY_MOTE_TEXT });
    expect(JSON.stringify(snap.motes)).not.toContain('隐私事实-implicit');
    expect(JSON.stringify(snap.motes)).not.toContain('隐私事实-ask-only');
  });

  it('prevents cross-scope fallback in work mode, incognito mode, empty scopes, and briefing failures', async () => {
    // 1. Work mode: keeps work episodes, strictly drops personal_life/diary, no fallback when only personal_life exists
    const workMixed = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: ['work', 'project', 'general'],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
      adminResponse: Response.json({
        tenant_id: 'test',
        counts: makeCounts({ episodes_total: 3 }),
        episodes: [
          makeEpisode({ episode_id: 'wk-1', scope_domain: 'work', summary_text: '部署迁移到 PostgreSQL 18' }),
          makeEpisode({ episode_id: 'pl-1', scope_domain: 'personal_life', summary_text: '私域生活内容' }),
          makeEpisode({ episode_id: 'dy-1', scope_domain: 'diary', summary_text: '日记内容' }),
        ],
        edges: [],
        candidate_facts: [],
        candidate_episodes: [],
        edit_proposals: [],
      }),
    });
    const workMixedSnap = await new LiveSource(new VitaCoreMcpClient({ fetchImpl: workMixed.fetchImpl }), 'test').core(
      'work_engineering'
    );
    expect(workMixedSnap.motes.map((m) => m.id)).toEqual(['wk-1']);
    expect(JSON.stringify(workMixedSnap.motes)).not.toContain('私域生活内容');
    expect(JSON.stringify(workMixedSnap.motes)).not.toContain('日记内容');

    const workOnlyPersonal = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: ['work', 'project', 'general'],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
      adminResponse: Response.json({
        tenant_id: 'test',
        counts: makeCounts({ episodes_total: 2 }),
        episodes: [
          makeEpisode({ episode_id: 'pl-1', scope_domain: 'personal_life', summary_text: '私域生活内容' }),
          makeEpisode({ episode_id: 'dy-1', scope_domain: 'diary', summary_text: '日记内容' }),
        ],
        edges: [],
        candidate_facts: [],
        candidate_episodes: [],
        edit_proposals: [],
      }),
    });
    const workSnap = await new LiveSource(new VitaCoreMcpClient({ fetchImpl: workOnlyPersonal.fetchImpl }), 'test').core(
      'work_engineering'
    );
    expect(workSnap.motes).toEqual([]);
    expect(JSON.stringify(workSnap.motes)).not.toContain('私域生活内容');

    // Defense-in-depth: work mode strips personal_life/diary even if passed in active_scopes
    expect(resolveCoreEpisodeScopes('work_engineering', ['personal_life', 'diary'])).toEqual([]);
    expect(resolveCoreEpisodeScopes('work_analysis', ['work', 'personal_life', 'general'])).toEqual(['work', 'general']);

    // 2. Incognito mode: never calls /admin/api/memories and returns no motes
    const incMock = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: [],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
    });
    const incSnap = await new LiveSource(new VitaCoreMcpClient({ fetchImpl: incMock.fetchImpl }), 'test').core('incognito');
    expect(incSnap.motes).toEqual([]);
    expect(incMock.urls.some((u) => u.startsWith('/admin/api/memories'))).toBe(false);

    // 3. Empty active_scopes in any mode: never calls /admin/api/memories
    const emptyScopeMock = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: [],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
    });
    const emptyScopeSnap = await new LiveSource(
      new VitaCoreMcpClient({ fetchImpl: emptyScopeMock.fetchImpl }),
      'test'
    ).core('casual_chat');
    expect(emptyScopeSnap.motes).toEqual([]);
    expect(emptyScopeMock.urls.some((u) => u.startsWith('/admin/api/memories'))).toBe(false);

    // 4. Briefing read failure: never falls back to /admin/api/memories, records briefingError
    const errMock = createCoreMockFetch({
      briefing: new Error('database connection refused'),
    });
    const errSnap = await new LiveSource(new VitaCoreMcpClient({ fetchImpl: errMock.fetchImpl }), 'test').core('casual_chat');
    expect(errSnap.motes).toEqual([]);
    expect(errSnap.briefingError).toContain('database connection refused');
    expect(errMock.urls.some((u) => u.startsWith('/admin/api/memories'))).toBe(false);
  });

  it('degrades cleanly on 403 non-admin and surfaces admin 500 error without faking empty memory', async () => {
    const nonAdminMock = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: ['general'],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
      adminResponse: () => new Response(JSON.stringify({ error: 'admin key required' }), { status: 403 }),
    });
    const nonAdminSnap = await new LiveSource(
      new VitaCoreMcpClient({ fetchImpl: nonAdminMock.fetchImpl }),
      'test'
    ).core('casual_chat');
    expect(nonAdminSnap.briefingError).toBeUndefined();
    expect(nonAdminSnap.adminRestricted).toBe(true);
    expect(nonAdminSnap.adminCounts).toBeNull();
    const nonAdminNotice = describeCoreEmptyState({
      sourceKind: 'live',
      core: nonAdminSnap,
      mode: 'casual_chat',
      visibleCount: 0,
      isIncognito: false,
      isWorkIsolated: false,
      memCounts: null,
    });
    expect(nonAdminNotice?.title).not.toBe('她还没有记忆。');
    expect(nonAdminNotice?.tone).toBe('muted');

    const failAdminMock = createCoreMockFetch({
      briefing: {
        tenant_id: 'test',
        active_scopes: ['general'],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
      adminResponse: () => new Response(JSON.stringify({ error: 'pg timeout' }), { status: 500 }),
    });
    const failAdminSnap = await new LiveSource(
      new VitaCoreMcpClient({ fetchImpl: failAdminMock.fetchImpl }),
      'test'
    ).core('casual_chat');
    expect(failAdminSnap.adminError).toContain('pg timeout');
    const failAdminNotice = describeCoreEmptyState({
      sourceKind: 'live',
      core: failAdminSnap,
      mode: 'casual_chat',
      visibleCount: 0,
      isIncognito: false,
      isWorkIsolated: false,
      memCounts: null,
    });
    expect(failAdminNotice?.tone).toBe('error');
    expect(failAdminNotice?.canRetry).toBe(true);
    expect(failAdminNotice?.title).not.toBe('她还没有记忆。');
  });

  it('fixes the ||1 fake tide count and distinguishes empty, error, isolated, and stored-stock states', () => {
    // 0 motes must yield 0, never 1
    const emptyTide = summarizeCoreTide([]);
    expect(emptyTide.visibleCount).toBe(0);
    expect(emptyTide.ruleCount).toBe(0);
    expect(emptyTide.census).toEqual({ active: 0, deprioritised: 0, archived: 0, pinned: 0 });

    // Rules and blocked scopes are excluded from visible tide count
    const mixedTide = summarizeCoreTide(
      [
        {
          id: 'm1',
          kind: 'episode',
          text: '活跃工作记忆',
          scope: 'work',
          channel: 'explicit',
          ageDays: 1,
          importance: 0.8,
          arousal: 0.4,
          recallCount: 2,
          contradictions: 0,
          pinned: false,
        },
        {
          id: 'm2',
          kind: 'episode',
          text: '被隔离生活记忆',
          scope: 'personal_life',
          channel: 'subconscious',
          ageDays: 1,
          importance: 0.8,
          arousal: 0.4,
          recallCount: 2,
          contradictions: 0,
          pinned: true,
        },
        {
          id: 'r1',
          kind: 'rule',
          text: 'L3 规则',
          scope: 'work',
          channel: 'explicit',
          ageDays: 1,
          importance: 0.9,
          arousal: 0.2,
          recallCount: 3,
          contradictions: 0,
          pinned: true,
        },
      ],
      ['personal_life']
    );
    expect(mixedTide.visibleCount).toBe(1);
    expect(mixedTide.ruleCount).toBe(1);
    expect(mixedTide.census.active).toBe(1);
    expect(mixedTide.census.pinned).toBe(0);

    const baseCore = {
      mode: 'casual_chat',
      motes: [],
      graph: { seed_entities: [], edges: [] },
      graveyard: [],
      briefing: {
        tenant_id: 'default',
        active_scopes: ['general', 'personal_life'],
        key_facts: [],
        mental_models: [],
        dead_ends: [],
      },
    };

    // Error must NOT claim "她还没有记忆。"
    const errNotice = describeCoreEmptyState({
      sourceKind: 'live',
      core: { ...baseCore, briefingError: '503 service unavailable' },
      mode: 'casual_chat',
      visibleCount: 0,
      isIncognito: false,
      isWorkIsolated: false,
      memCounts: null,
    });
    expect(errNotice?.tone).toBe('error');
    expect(errNotice?.title).toBe('记忆核心读取失败');
    expect(errNotice?.canRetry).toBe(true);

    // Store has records (e.g. pending/archived) while visibleCount is 0 -> do NOT say "她还没有记忆。"
    const stockNotice = describeCoreEmptyState({
      sourceKind: 'live',
      core: baseCore,
      mode: 'casual_chat',
      visibleCount: 0,
      isIncognito: false,
      isWorkIsolated: false,
      memCounts: makeCounts({ episodes_total: 4, edges_total: 2, pending_episodes: 1 }),
    });
    expect(stockNotice?.tone).toBe('muted');
    expect(stockNotice?.title).toBe('当前视野暂无活跃记忆');
    expect(stockNotice?.detail).toContain('6');
    expect(stockNotice?.canOpenStream).toBe(true);

    // Truly empty store -> accurate empty message
    const trueEmpty = describeCoreEmptyState({
      sourceKind: 'live',
      core: baseCore,
      mode: 'casual_chat',
      visibleCount: 0,
      isIncognito: false,
      isWorkIsolated: false,
      memCounts: makeCounts(),
    });
    expect(trueEmpty?.tone).toBe('empty');
    expect(trueEmpty?.title).toBe('她还没有记忆。');

    // Incognito mode -> privacy notice
    const incNotice = describeCoreEmptyState({
      sourceKind: 'live',
      core: { ...baseCore, mode: 'incognito', briefing: { ...baseCore.briefing, active_scopes: [] } },
      mode: 'incognito',
      visibleCount: 0,
      isIncognito: true,
      isWorkIsolated: false,
      memCounts: null,
    });
    expect(incNotice?.title).toBe('无痕隐私模式');

    // Work isolated mode with 0 visible motes -> work-scoped notice
    const workNotice = describeCoreEmptyState({
      sourceKind: 'live',
      core: { ...baseCore, mode: 'work_engineering', briefing: { ...baseCore.briefing, active_scopes: ['work', 'general'] } },
      mode: 'work_engineering',
      visibleCount: 0,
      isIncognito: false,
      isWorkIsolated: true,
      memCounts: makeCounts({ episodes_total: 5 }),
    });
    expect(workNotice?.title).toBe('当前工作范围暂无可展示记忆');
    expect(workNotice?.canOpenStream).toBe(true);

    // Stale mode transition -> returns null instead of flashing stale notice
    const staleNotice = describeCoreEmptyState({
      sourceKind: 'live',
      core: { ...baseCore, mode: 'casual_chat' },
      mode: 'work_engineering',
      visibleCount: 0,
      isIncognito: false,
      isWorkIsolated: true,
      memCounts: null,
    });
    expect(staleNotice).toBeNull();
  });
});
