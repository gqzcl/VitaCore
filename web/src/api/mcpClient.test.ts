import { afterEach, describe, expect, it, vi } from 'vitest';
import viteConfig from '../../vite.config';
import { VitaCoreMcpClient } from './mcpClient';
import { collectPendingDreams, reviewCounts } from './maintenance';
import { LiveSource } from './source';
import { McpClientError, RecallPacket } from './types';

function jsonResponse(body: unknown, status = 200, headers?: Record<string, string>): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      'Content-Type': 'application/json',
      ...headers,
    },
  });
}

describe('VitaCoreMcpClient', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('reads all pending batches and supports agent review without requesting the human diary', async () => {
    const calls: string[] = [];
    const source = new LiveSource(new VitaCoreMcpClient({
      fetchImpl: async (url, init) => {
        expect(String(url)).toBe('/mcp');
        const { name, arguments: args } = JSON.parse(String(init?.body)).params;
        calls.push(name);
        const page = args.after_run_id ? 'b' : 'a';
        const responses: Record<string, unknown> = {
          maintenance_status: { dream_runs: 2, candidate_facts: 1, candidate_episodes: 2, memory_edits: 1,
            mask_lessons: 1, archive_proposals: 1, next_reads: [], needs_admin_review: true },
          dream_list_pending: { runs: [{ dream_run_id: page, pending_count: 0 }], next_after_run_id: page === 'a' ? 'a' : undefined },
          dream_inspect: { run: { dream_run_id: args.dream_run_id } },
          mask_list_lessons: { items: [] },
          mask_review_lesson: { id: args.id, status: args.status },
        };
        expect(args).not.toHaveProperty('include_human_diary');
        return jsonResponse({ jsonrpc: '2.0', id: 1, result: { structuredContent: responses[name] } });
      },
    }), '');
    expect(reviewCounts(await source.maintenance())).toEqual({ total: 8, memory: 4 });
    expect((await source.pendingDreams()).map(r => r.dream_run_id)).toEqual(['a', 'b']);
    expect((await source.dream('b'))?.run.dream_run_id).toBe('b');
    expect((await source.getMaskLessons(true)).items).toEqual([]);
    expect(await source.reviewMaskLesson({ id: 'x', status: 'rejected', lesson: '' }, true)).toEqual({ ok: true });
    expect(calls).toEqual(['maintenance_status', 'dream_list_pending', 'dream_list_pending', 'dream_inspect',
      'mask_list_lessons', 'mask_review_lesson']);
  });

  it('reports stalled pagination instead of returning a partial list', async () => {
    await expect(collectPendingDreams(async () => ({
      runs: [{ dream_run_id: 'a', pending_count: 0, started_at: '' }], next_after_run_id: 'a',
    }))).rejects.toThrow('分页异常');
  });

  it('checks /healthz and handles unreachable backend cleanly', async () => {
    const okClient = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async () => jsonResponse({ status: 'ok' })),
    });
    const okRes = await okClient.checkHealth();
    expect(okRes.ok).toBe(true);
    expect(okRes.statusText).toBe('ok');

    const failClient = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async () => {
        throw new TypeError('Failed to fetch');
      }),
    });
    const failRes = await failClient.checkHealth();
    expect(failRes.ok).toBe(false);
    expect(failRes.error?.kind).toBe('disconnected');
  });

  it('sends required Accept header, X-Memory-Api-Key only when set, and parses structuredContent', async () => {
    const calls: Array<{ url: string; init?: RequestInit }> = [];
    const packet: RecallPacket = {
      explicit_facts: [],
      subconscious_hints: [],
      graveyard_warnings: [],
      pinned_mental_models: ['pg18-architecture'],
      included_tokens: 42,
      omitted_diagnostics: { budget: 0 },
      latency_ms: 14,
      degraded: false,
    };

    const client = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async (input, init) => {
        calls.push({ url: String(input), init });
        return jsonResponse({
          jsonrpc: '2.0',
          id: 1,
          result: {
            content: [{ type: 'text', text: 'Recalled 0 explicit facts.' }],
            structuredContent: packet,
          },
        });
      }),
    });

    client.setApiKey('  secret-test-key  ');
    const res = await client.callTool<RecallPacket>('recall_memory', {
      query: 'pg18',
      scopes: ['work'],
      mode: 'work_engineering',
    });

    expect(res.result.pinned_mental_models).toEqual(['pg18-architecture']);
    expect(calls).toHaveLength(1);
    const headers = calls[0].init?.headers as Record<string, string>;
    expect(headers['Accept']).toBe('application/json, text/event-stream');
    expect(headers['X-Memory-Api-Key']).toBe('secret-test-key');

    client.clearApiKey();
    expect(client.hasApiKey()).toBe(false);
  });

  it('lets a caller clear selected fields while still omitting other empty arguments', async () => {
    let requestArgs: unknown;
    const fetchImpl: typeof fetch = async (_input, init) => {
      requestArgs = JSON.parse(String(init?.body)).params.arguments;
      return jsonResponse({ jsonrpc: '2.0', id: 1, result: { structuredContent: {} } });
    };
    const client = new VitaCoreMcpClient({ fetchImpl });
    await client.callTool('kb_update_record', {
      record_code: 'TECH-0001', tags: [], summary: '', unused: '', optional: undefined,
    }, { keepEmptyArgs: ['tags', 'summary', 'optional'] });
    expect(requestArgs).toEqual({ record_code: 'TECH-0001', tags: [], summary: '' });
  });

  it('maps 401, 403, tool isError, and no rows in result set accurately', async () => {
    const client401 = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async () => new Response('Unauthorized', { status: 401 })),
    });
    await expect(client401.listTools()).rejects.toMatchObject({
      kind: 'unauthorized',
      httpStatus: 401,
    });

    const client403 = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async () => new Response('Forbidden', { status: 403 })),
    });
    await expect(client403.listTools()).rejects.toMatchObject({
      kind: 'forbidden',
      httpStatus: 403,
    });

    const clientNotFound = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async () =>
        jsonResponse({
          jsonrpc: '2.0',
          id: 1,
          result: {
            isError: true,
            content: [{ type: 'text', text: 'no rows in result set' }],
          },
        })
      ),
    });
    await expect(clientNotFound.callTool('dream_inspect', {})).rejects.toMatchObject({
      kind: 'not_found',
    });

    const clientRpcErr = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async () =>
        jsonResponse({
          jsonrpc: '2.0',
          id: 1,
          error: { code: -32602, message: 'query_text must not be blank' },
        })
      ),
    });
    try {
      await clientRpcErr.callTool('query_graph', {});
      expect.unreachable('should have thrown');
    } catch (err) {
      expect(err).toBeInstanceOf(McpClientError);
      expect((err as McpClientError).kind).toBe('rpc_error');
    }
  });

  it('reads resources without accessing browser storage', async () => {
    const access = vi.fn(() => { throw new Error('Unexpected browser storage access'); });
    const keys = ['localStorage', 'sessionStorage'] as const;
    const descriptors = keys.map((key) => Object.getOwnPropertyDescriptor(globalThis, key));
    for (const key of keys) {
      Object.defineProperty(globalThis, key, { configurable: true, get: access });
    }

    try {
      const client = new VitaCoreMcpClient({
        fetchImpl: vi.fn(async () =>
          jsonResponse({
            jsonrpc: '2.0',
            id: 1,
            result: {
              contents: [
                {
                  uri: 'memory://dreams/latest-diary',
                  mimeType: 'text/markdown',
                  text: '# Dream Diary\nAll calm.',
                },
              ],
            },
          })
        ),
      });
      client.setApiKey('ephemeral-runtime-key');
      const doc = await client.readResource('memory://dreams/latest-diary');
      expect(doc.text).toContain('# Dream Diary');
      client.clearApiKey();
      expect(access).not.toHaveBeenCalled();
    } finally {
      keys.forEach((key, index) => {
        const descriptor = descriptors[index];
        if (descriptor) Object.defineProperty(globalThis, key, descriptor);
        else Reflect.deleteProperty(globalThis, key);
      });
    }
  });

  it('aborts at the default 15s deadline and clears the timer', async () => {
    vi.useFakeTimers();
    const fetchImpl = vi.fn((_input: RequestInfo | URL, init?: RequestInit) =>
      new Promise<Response>((_resolve, reject) => {
        const signal = init?.signal;
        signal?.addEventListener('abort', () => reject(signal.reason), { once: true });
      }));
    const request = new VitaCoreMcpClient({ fetchImpl }).listTools();
    const failure = expect(request).rejects.toMatchObject({
      kind: 'disconnected',
      message: '请求超时（15000 ms）',
    });
    await vi.advanceTimersByTimeAsync(14_999);
    expect(fetchImpl.mock.calls[0][1]?.signal?.aborted).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    await failure;
    expect(fetchImpl.mock.calls[0][1]?.signal?.aborted).toBe(true);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('applies the per-request deadline while reading a streaming response', async () => {
    vi.useFakeTimers();
    const client = new VitaCoreMcpClient({
      timeoutMs: 500,
      fetchImpl: async (_input, init) => new Response(new ReadableStream({
        start(controller) {
          init?.signal?.addEventListener('abort', () => {
            controller.error(new DOMException('Aborted', 'AbortError'));
          }, { once: true });
        },
      }), { headers: { 'Content-Type': 'text/event-stream' } }),
    });
    const request = client.callTool('dream_inspect', {}, { timeoutMs: 25 });
    const failure = expect(request).rejects.toMatchObject({
      kind: 'disconnected',
      message: '请求超时（25 ms）',
    });
    await vi.advanceTimersByTimeAsync(25);
    await failure;
    expect(vi.getTimerCount()).toBe(0);
  });

  it.each(['client', 'request'])('honors cancellation from the %s signal', async (source) => {
    vi.useFakeTimers();
    const clientController = new AbortController();
    const requestController = new AbortController();
    const client = new VitaCoreMcpClient({
      signal: clientController.signal,
      fetchImpl: (_input, init) => new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true });
      }),
    });
    const request = client.checkHealth({ signal: requestController.signal });
    const controller = source === 'client' ? clientController : requestController;
    controller.abort(new Error('caller stopped the request'));
    await expect(request).resolves.toMatchObject({
      ok: false,
      error: { kind: 'disconnected', message: '请求已取消' },
    });
    expect(vi.getTimerCount()).toBe(0);
  });

  it('skips fetch if already cancelled and clears successful request timers', async () => {
    vi.useFakeTimers();
    const fetchImpl = vi.fn(async () => jsonResponse({ status: 'ok' }));
    const client = new VitaCoreMcpClient({ fetchImpl });
    const controller = new AbortController();
    controller.abort();
    await expect(client.checkHealth({ signal: controller.signal })).resolves.toMatchObject({
      error: { kind: 'disconnected', message: '请求已取消' },
    });
    expect(fetchImpl).not.toHaveBeenCalled();
    await expect(client.checkHealth()).resolves.toMatchObject({ ok: true });
    expect(vi.getTimerCount()).toBe(0);
  });

  it('handles omitted and malformed optional lists', async () => {
    const client = new VitaCoreMcpClient({
      fetchImpl: async () => jsonResponse({
        jsonrpc: '2.0',
        result: {
          resources: null,
          resourceTemplates: {},
          contents: { 0: { text: 'not an array' } },
          content: { text: 'not an array' },
          structuredContent: { ok: true },
        },
      }),
    });
    await expect(client.listTools()).resolves.toEqual([]);
    await expect(client.listResources()).resolves.toEqual([]);
    await expect(client.listResourceTemplates()).resolves.toEqual([]);
    await expect(client.readResource('memory://test')).rejects.toMatchObject({ kind: 'not_found' });
    await expect(client.callTool('test')).resolves.toEqual({ result: { ok: true } });
  });

  it('uses relative asset base with root-relative health and MCP routes', async () => {
    const fetchImpl = vi.fn(async (_input: RequestInfo | URL) =>
      jsonResponse({ status: 'ok', jsonrpc: '2.0', result: {} }));
    const client = new VitaCoreMcpClient({ fetchImpl });

    await client.checkHealth();
    await client.listTools();
    await client.probeLegacyEndpoint();

    expect(viteConfig.base).toBe('./');
    expect(Object.keys(viteConfig.server?.proxy ?? {})).toEqual(['/healthz', '/mcp', '/admin/api']);
    expect(fetchImpl.mock.calls.map(([input]) => input)).toEqual(['/healthz', '/mcp', '/mcp/legacy']);
  });

  it('calls /admin/api/* with X-Admin-Api-Key in memory only', async () => {
    const calls: Array<{ url: string; method?: string; headers?: Record<string, string> }> = [];
    const client = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async (input, init) => {
        calls.push({
          url: String(input),
          method: init?.method,
          headers: init?.headers as Record<string, string>,
        });
        return jsonResponse({ writable: true, files: [], tools: [] });
      }),
    });
    client.setApiKey('admin-key-xyz');
    await client.getPersonaRepo();
    await client.getPersonaOverview();
    await client.getRuntimeMode();
    await client.setRuntimeMode('work_engineering');
    const extraction = { enabled: true, base_url: 'https://example.org/v1', model: 'test', api_key: 'sample' };
    await client.getExtraction();
    await client.testExtraction(extraction);
    await client.saveExtraction(extraction);
    await client.setMcpToolOverride('recall_memory', '自定义描述');
    await client.resetMcpToolOverride('recall_memory');

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'GET /admin/api/persona',
      'GET /admin/api/persona/overview',
      'GET /admin/api/runtime-mode',
      'PUT /admin/api/runtime-mode',
      'GET /admin/api/extraction',
      'PUT /admin/api/extraction/test',
      'PUT /admin/api/extraction',
      'PUT /admin/api/mcp-tools',
      'DELETE /admin/api/mcp-tools?target_key=recall_memory',
    ]);
    expect(calls[0].headers?.['X-Admin-Api-Key']).toBe('admin-key-xyz');
    client.clearApiKey();
  });

  it('opts in to the human diary and excludes proposals only on partial_accept via LiveSource', async () => {
    const requests: unknown[] = [];
    const client = new VitaCoreMcpClient({
      fetchImpl: async (_input, init) => {
        requests.push(JSON.parse(String(init?.body)).params);
        return jsonResponse({ jsonrpc: '2.0', result: { structuredContent: { run: { dream_run_id: 'run-1' } } } });
      },
    });
    const source = new LiveSource(client);

    await source.dream(undefined, true);
    await source.decideDream('run-1', 'partial_accept', ['proposal-1']);
    await source.decideDream('run-1', 'reject', ['proposal-1']);

    expect(requests).toEqual([
      { name: 'dream_inspect', arguments: { include_human_diary: true } },
      {
        name: 'dream_decide',
        arguments: {
          dream_run_id: 'run-1',
          action: 'partial_accept',
          exclude_proposal_ids: ['proposal-1'],
        },
      },
      {
        name: 'dream_decide',
        arguments: {
          dream_run_id: 'run-1',
          action: 'reject',
        },
      },
    ]);
  });

  it('returns full envelope and timing from callToolRaw without dropping empty args', async () => {
    let sentArgs: unknown;
    const client = new VitaCoreMcpClient({
      fetchImpl: async (_input, init) => {
        sentArgs = JSON.parse(String(init?.body)).params.arguments;
        return jsonResponse({
          jsonrpc: '2.0',
          id: 1,
          result: {
            isError: true,
            content: [{ type: 'text', text: 'invalid query' }],
            structuredContent: { detail: 'query_text required' },
          },
        });
      },
    });
    const res = await client.callToolRaw('query_graph', { query_text: '', max_results: 10 });
    expect(sentArgs).toEqual({ query_text: '', max_results: 10 });
    expect(res.toolName).toBe('query_graph');
    expect(res.mode).toBe('live');
    expect(res.isError).toBe(true);
    expect(res.errorMessage).toBe('invalid query');
    expect(res.content).toEqual([{ type: 'text', text: 'invalid query' }]);
    expect(res.structuredContent).toEqual({ detail: 'query_text required' });
  });

  it('supports sync_from_disk in savePersonaRepo', async () => {
    let capturedBody: unknown = null;
    const client = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async (_input, init) => {
        capturedBody = JSON.parse(String(init?.body));
        return jsonResponse({
          git_commit_sha: 'abc1234567',
          canonical_hash: 'deadbeef',
          synced: true,
          git_committed: false,
          state: { writable: true, disk_out_of_sync: false, disk_changed_files: [], files: [] },
        });
      }),
    });
    client.setApiKey('admin-key');
    const res = await client.savePersonaRepo({ files: {}, sync_from_disk: true, git_commit: false });
    expect(res.synced).toBe(true);
    expect(capturedBody).toEqual({ files: {}, sync_from_disk: true, git_commit: false });
    client.clearApiKey();
  });

  it('calls /admin/api/masks and /admin/api/mask-lessons with X-Admin-Api-Key and normalizes payloads', async () => {
    const calls: Array<{ url: string; method?: string; body?: unknown; adminKey?: string }> = [];
    const sampleMasks = {
      revision: 'rev-1',
      masks: [
        { id: 'vita', name: '薇塔', style: '核心假面', enabled: true, capture: true, dream: true },
        { id: 'dafeiyu', name: '大肥鱼', style: '群聊假面', enabled: true, capture: false, dream: false },
        { id: 'hakimi', name: '哈基米', style: '猫系假面', enabled: true, capture: false, dream: false },
      ],
      bindings: { aurabot: 'dafeiyu', hakimipara: 'hakimi' },
    };
    const client = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async (input, init) => {
        const url = String(input);
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({
          url,
          method: init?.method,
          body,
          adminKey: (init?.headers as Record<string, string>)?.['X-Admin-Api-Key'],
        });
        if (url === '/admin/api/masks') {
          return jsonResponse(init?.method === 'PUT' ? { ...sampleMasks, revision: 'rev-2' } : sampleMasks);
        }
        if (url === '/admin/api/mask-lessons') {
          return jsonResponse(
            init?.method === 'PUT'
              ? { ok: true }
              : {
                  items: [
                    {
                      id: 'lesson-1',
                      mask_id: 'vita',
                      kind: 'preference',
                      summary: '私聊原文',
                      status: 'pending',
                      lesson: '',
                    },
                  ],
                }
          );
        }
        throw new Error(`unexpected path: ${url}`);
      }),
    });

    client.setApiKey('admin-key-masks');
    const source = new LiveSource(client);

    const got = await source.getMasks();
    expect(got).toEqual(sampleMasks);

    const saved = await source.saveMasks(sampleMasks);
    expect(saved.revision).toBe('rev-2');

    const lessons = await source.getMaskLessons();
    expect(lessons.items).toHaveLength(1);

    const reviewed = await source.reviewMaskLesson({
      id: 'lesson-1',
      status: 'approved',
      lesson: '在架构讨论时优先呈现结论与风险提示，减少铺垫。',
    });
    expect(reviewed).toEqual({ ok: true });

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'GET /admin/api/masks',
      'PUT /admin/api/masks',
      'GET /admin/api/mask-lessons',
      'PUT /admin/api/mask-lessons',
    ]);
    expect(calls.every((c) => c.adminKey === 'admin-key-masks')).toBe(true);
    expect(calls[1].body).toEqual(sampleMasks);
    expect(calls[3].body).toEqual({
      id: 'lesson-1',
      status: 'approved',
      lesson: '在架构讨论时优先呈现结论与风险提示，减少铺垫。',
    });
    client.clearApiKey();
  });

  it('serializes getAdminTimeline query params', async () => {
    const seen: string[] = [];
    const client = new VitaCoreMcpClient({
      fetchImpl: vi.fn(async (input) => {
        seen.push(String(input));
        return jsonResponse({ nodes: [], links: [], total: 0, has_more: false, order: 'desc' });
      }),
    });
    client.setApiKey('admin-key-tl');
    await client.getAdminTimeline({
      mode: 'casual_chat',
      q: '蓝月',
      kind: 'event',
      order: 'desc',
      limit: 15,
      cursor_at: '2026-12-20T12:00:00.123456Z',
      cursor_id: '00000000-0000-0000-0000-000000000001',
    });
    expect(seen).toHaveLength(1);
    const parsed = new URL(seen[0], 'http://127.0.0.1:8080');
    expect(parsed.pathname).toBe('/admin/api/timeline');
    expect(parsed.searchParams.get('mode')).toBe('casual_chat');
    expect(parsed.searchParams.get('q')).toBe('蓝月');
    expect(parsed.searchParams.get('kind')).toBe('event');
    expect(parsed.searchParams.get('order')).toBe('desc');
    expect(parsed.searchParams.get('limit')).toBe('15');
    expect(parsed.searchParams.get('cursor_at')).toBe('2026-12-20T12:00:00.123456Z');
    expect(parsed.searchParams.get('cursor_id')).toBe('00000000-0000-0000-0000-000000000001');
    client.clearApiKey();
  });
});
