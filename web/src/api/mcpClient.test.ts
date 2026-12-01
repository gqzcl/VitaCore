import { describe, expect, it, vi } from 'vitest';
import { VitaCoreMcpClient } from './mcpClient';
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

  it('reads resources and never writes to global browser storage', async () => {
    const setItemSpy = vi.fn();
    Object.defineProperty(globalThis, 'localStorage', {
      value: { setItem: setItemSpy },
      configurable: true,
    });
    Object.defineProperty(globalThis, 'sessionStorage', {
      value: { setItem: setItemSpy },
      configurable: true,
    });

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
    expect(setItemSpy).not.toHaveBeenCalled();
  });
});
