import {
  HealthCheckResult,
  HealthStatus,
  McpClientError,
  McpInitializeResult,
  McpResourceContent,
  McpResourceInfo,
  McpResourceTemplateInfo,
  McpToolInfo,
} from './types';

interface JsonRpcErrorPayload {
  code: number;
  message: string;
  data?: unknown;
}

interface JsonRpcEnvelope<T> {
  jsonrpc: string;
  id?: number | string | null;
  result?: T;
  error?: JsonRpcErrorPayload;
}

interface CallToolEnvelope<T> {
  content?: Array<{ type?: string; text?: string }>;
  structuredContent?: T;
  isError?: boolean;
}

interface ReadResourceEnvelope {
  contents?: Array<{
    uri?: string;
    mimeType?: string;
    text?: string;
  }>;
}

export interface McpClientOptions {
  basePath?: string;
  fetchImpl?: typeof fetch;
}

const MCP_PROTOCOL_VERSION = '2025-03-26';

export class VitaCoreMcpClient {
  private readonly basePath: string;
  private readonly fetchImpl: typeof fetch;
  // Runtime API key lives exclusively in JS heap memory; never persisted or logged.
  private apiKey = '';
  private nextId = 1;

  constructor(options: McpClientOptions = {}) {
    this.basePath = (options.basePath ?? '').replace(/\/+$/, '');
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
  }

  setApiKey(key: string): void {
    this.apiKey = key.trim();
  }

  hasApiKey(): boolean {
    return this.apiKey.length > 0;
  }

  clearApiKey(): void {
    this.apiKey = '';
  }

  async checkHealth(): Promise<HealthCheckResult> {
    const started = Date.now();
    try {
      const response = await this.fetchImpl(`${this.basePath}/healthz`, {
        method: 'GET',
        headers: { Accept: 'application/json' },
        cache: 'no-store',
      });
      const latencyMs = Math.max(0, Date.now() - started);
      if (!response.ok) {
        return {
          ok: false,
          statusText: `HTTP ${response.status}`,
          latencyMs,
          error: new McpClientError(
            'disconnected',
            `健康检查返回 HTTP ${response.status}`,
            { httpStatus: response.status }
          ),
        };
      }
      const payload = (await response.json()) as HealthStatus;
      return {
        ok: payload?.status === 'ok',
        statusText: payload?.status || 'unknown',
        latencyMs,
        payload,
      };
    } catch (err) {
      const latencyMs = Math.max(0, Date.now() - started);
      return {
        ok: false,
        statusText: 'unreachable',
        latencyMs,
        error: classifyTransportError(err),
      };
    }
  }

  async initialize(): Promise<McpInitializeResult> {
    return this.rpc<McpInitializeResult>('initialize', {
      protocolVersion: MCP_PROTOCOL_VERSION,
      capabilities: {},
      clientInfo: {
        name: 'vitacore-admin-web',
        version: '0.1.0',
      },
    });
  }

  async listTools(): Promise<McpToolInfo[]> {
    const res = await this.rpc<{ tools?: McpToolInfo[] }>('tools/list', {});
    return res.tools ?? [];
  }

  async listResources(): Promise<McpResourceInfo[]> {
    const res = await this.rpc<{ resources?: McpResourceInfo[] }>(
      'resources/list',
      {}
    );
    return res.resources ?? [];
  }

  async listResourceTemplates(): Promise<McpResourceTemplateInfo[]> {
    const res = await this.rpc<{
      resourceTemplates?: McpResourceTemplateInfo[];
    }>('resources/templates/list', {});
    return res.resourceTemplates ?? [];
  }

  async callTool<T>(
    name: string,
    args: Record<string, unknown> = {}
  ): Promise<{ result: T; summaryText?: string }> {
    const envelope = await this.rpc<CallToolEnvelope<T>>('tools/call', {
      name,
      arguments: compactArgs(args),
    });

    const summaryText = extractFirstText(envelope.content);
    if (envelope.isError) {
      throw classifyToolOrRpcError(summaryText || `工具 ${name} 调用失败`);
    }

    if (envelope.structuredContent !== undefined) {
      return { result: envelope.structuredContent, summaryText };
    }

    if (summaryText !== undefined) {
      try {
        return {
          result: JSON.parse(summaryText) as T,
          summaryText,
        };
      } catch {
        throw new McpClientError(
          'invalid_response',
          `工具 ${name} 未返回可解析的 JSON 结果`,
          { detail: summaryText }
        );
      }
    }

    throw new McpClientError(
      'invalid_response',
      `工具 ${name} 返回空响应`
    );
  }

  async readResource(uri: string): Promise<McpResourceContent> {
    const envelope = await this.rpc<ReadResourceEnvelope>('resources/read', {
      uri,
    });
    const item = envelope.contents?.[0];
    if (!item || typeof item.text !== 'string') {
      throw new McpClientError(
        'not_found',
        `资源 ${uri} 无内容或不存在`
      );
    }
    return {
      uri: item.uri ?? uri,
      mimeType: item.mimeType,
      text: item.text,
    };
  }

  async probeLegacyEndpoint(): Promise<{
    reachable: boolean;
    httpStatus?: number;
    sessionId?: string;
    detail: string;
  }> {
    try {
      const headers = this.buildHeaders();
      const response = await this.fetchImpl(`${this.basePath}/mcp/legacy`, {
        method: 'POST',
        headers,
        cache: 'no-store',
        body: JSON.stringify({
          jsonrpc: '2.0',
          id: this.nextId++,
          method: 'initialize',
          params: {
            protocolVersion: MCP_PROTOCOL_VERSION,
            capabilities: {},
            clientInfo: { name: 'vitacore-admin-web-probe', version: '0.1.0' },
          },
        }),
      });
      if (response.status === 401) {
        return {
          reachable: false,
          httpStatus: 401,
          detail: '需要有效的运行期 API Key (401)',
        };
      }
      if (response.status === 403) {
        return {
          reachable: false,
          httpStatus: 403,
          detail: 'Origin 未被后端允许 (403)',
        };
      }
      const sessionId = response.headers.get('Mcp-Session-Id') ?? undefined;
      return {
        reachable: response.ok,
        httpStatus: response.status,
        sessionId,
        detail: response.ok
          ? sessionId
            ? `有状态 /mcp/legacy 可用 (已分配会话 ID)`
            : `有状态 /mcp/legacy 返回 HTTP ${response.status}`
          : `/mcp/legacy 返回 HTTP ${response.status}`,
      };
    } catch (err) {
      const classified = classifyTransportError(err);
      return {
        reachable: false,
        detail: classified.message,
      };
    }
  }

  private buildHeaders(): Record<string, string> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
    };
    if (this.apiKey) {
      headers['X-Memory-Api-Key'] = this.apiKey;
    }
    return headers;
  }

  private async rpc<T>(
    method: string,
    params: Record<string, unknown>
  ): Promise<T> {
    let response: Response;
    try {
      response = await this.fetchImpl(`${this.basePath}/mcp`, {
        method: 'POST',
        headers: this.buildHeaders(),
        cache: 'no-store',
        body: JSON.stringify({
          jsonrpc: '2.0',
          id: this.nextId++,
          method,
          params,
        }),
      });
    } catch (err) {
      throw classifyTransportError(err);
    }

    if (response.status === 401) {
      throw new McpClientError(
        'unauthorized',
        '认证失败 (HTTP 401)：请在顶部输入有效的运行期 X-Memory-Api-Key。',
        { httpStatus: 401 }
      );
    }
    if (response.status === 403) {
      throw new McpClientError(
        'forbidden',
        '访问被拒绝 (HTTP 403)：请求 Origin 未通过后端校验或权限不足。',
        { httpStatus: 403 }
      );
    }
    if (!response.ok) {
      const text = await safeReadText(response);
      throw new McpClientError(
        'disconnected',
        `MCP 端点返回异常状态 HTTP ${response.status}`,
        { httpStatus: response.status, detail: text }
      );
    }

    const contentType = response.headers.get('content-type') || '';
    const rawBody = await safeReadText(response);
    const envelope = parseMcpPayload<T>(rawBody, contentType);

    if (envelope.error) {
      throw classifyToolOrRpcError(
        envelope.error.message || `JSON-RPC 错误 (${envelope.error.code})`,
        envelope.error.code
      );
    }
    if (envelope.result === undefined) {
      throw new McpClientError(
        'invalid_response',
        `方法 ${method} 返回缺少 result 字段`
      );
    }
    return envelope.result;
  }
}

function compactArgs(args: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(args)) {
    if (v === undefined || v === '') continue;
    if (Array.isArray(v) && v.length === 0) continue;
    out[k] = v;
  }
  return out;
}

function extractFirstText(
  content?: Array<{ type?: string; text?: string }>
): string | undefined {
  if (!content) return undefined;
  for (const item of content) {
    if (typeof item.text === 'string') {
      return item.text;
    }
  }
  return undefined;
}

function parseMcpPayload<T>(
  rawBody: string,
  contentType: string
): JsonRpcEnvelope<T> {
  if (contentType.includes('text/event-stream')) {
    const lines = rawBody.split(/\r?\n/);
    const dataLines: string[] = [];
    for (const line of lines) {
      if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trimStart());
      }
    }
    const candidate = dataLines.reverse().find((l) => l.startsWith('{'));
    if (candidate) {
      return JSON.parse(candidate) as JsonRpcEnvelope<T>;
    }
  }
  try {
    return JSON.parse(rawBody) as JsonRpcEnvelope<T>;
  } catch {
    throw new McpClientError(
      'invalid_response',
      '服务端返回的响应不是合法的 JSON-RPC 载荷',
      { detail: rawBody.slice(0, 240) }
    );
  }
}

function classifyTransportError(err: unknown): McpClientError {
  const msg = err instanceof Error ? err.message : String(err);
  return new McpClientError(
    'disconnected',
    `无法连接本地 VitaCore 服务（请确认 pavo serve 与前端代理目标正在运行）：${msg}`,
    { detail: msg }
  );
}

function classifyToolOrRpcError(
  message: string,
  rpcCode?: number
): McpClientError {
  const lower = message.toLowerCase();
  if (
    lower.includes('no rows in result set') ||
    lower.includes('resource not found') ||
    lower.includes('not found') ||
    rpcCode === -32002
  ) {
    return new McpClientError('not_found', message, {
      rpcCode,
      detail: message,
    });
  }
  return new McpClientError(
    rpcCode !== undefined ? 'rpc_error' : 'tool_error',
    message,
    { rpcCode, detail: message }
  );
}

async function safeReadText(response: Response): Promise<string> {
  try {
    return await response.text();
  } catch {
    return '';
  }
}
