import {
  type AdminMemoriesSnapshot,
  type ManagedModel,
  type ModelEdit,
  type AdminTimelinePage,
  type ExtractionConfig,
  type ExtractionEdit,
  type ForgetResult,
  HealthCheckResult,
  HealthStatus,
  type MaskLessonReviewRequest,
  type MaskLessonReviewResponse,
  type MaskLessonsResponse,
  type MasksConfig,
  McpClientError,
  McpInitializeResult,
  McpResourceContent,
  McpResourceInfo,
  McpResourceTemplateInfo,
  McpToolCatalog,
  McpToolInfo,
  McpToolTestResult,
  type MemoryEditProposalRecord,
  type MemoryEpisodeRecord,
  type MemoryUpdateResult,
  PersonaOverview,
  PersonaRepoState,
  RuntimeModeState,
  SavePersonaResult,
  type TimelineNodeKind,
  type TimelineOrder,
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

export interface McpRequestOptions {
  signal?: AbortSignal;
  timeoutMs?: number;
}

export interface McpClientOptions extends McpRequestOptions {
  basePath?: string;
  fetchImpl?: typeof fetch;
}

const MCP_PROTOCOL_VERSION = '2025-03-26';
const DEFAULT_TIMEOUT_MS = 15_000;

export class VitaCoreMcpClient {
  private readonly basePath: string;
  private readonly fetchImpl: typeof fetch;
  private readonly timeoutMs: number;
  private readonly signal?: AbortSignal;
  // Runtime API key lives exclusively in JS heap memory; never persisted or logged.
  private apiKey = '';
  private nextId = 1;

  constructor(options: McpClientOptions = {}) {
    this.basePath = (options.basePath ?? '').replace(/\/+$/, '');
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS;
    this.signal = options.signal;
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

  async checkHealth(options?: McpRequestOptions): Promise<HealthCheckResult> {
    const started = Date.now();
    const elapsed = () => Math.max(0, Date.now() - started);
    try {
      return await this.request(
        '/healthz',
        { method: 'GET', headers: { Accept: 'application/json' } },
        async (response) => {
          if (!response.ok) {
            void response.body?.cancel().catch(() => {});
            return {
              ok: false,
              statusText: `HTTP ${response.status}`,
              latencyMs: elapsed(),
              error: new McpClientError(
                'disconnected',
                `健康检查返回 HTTP ${response.status}`,
                { httpStatus: response.status }
              ),
            };
          }
          const payload = (await response.json()) as HealthStatus;
          const status = typeof payload?.status === 'string' ? payload.status : 'unknown';
          return {
            ok: status === 'ok',
            statusText: status || 'unknown',
            latencyMs: elapsed(),
            payload,
          };
        },
        options
      );
    } catch (err) {
      return {
        ok: false,
        statusText: 'unreachable',
        latencyMs: elapsed(),
        error: classifyTransportError(err),
      };
    }
  }

  async initialize(options?: McpRequestOptions): Promise<McpInitializeResult> {
    return this.rpc<McpInitializeResult>(
      'initialize',
      {
        protocolVersion: MCP_PROTOCOL_VERSION,
        capabilities: {},
        clientInfo: {
          name: 'vitacore-vita',
          version: '0.1.0',
        },
      },
      options
    );
  }

  async listTools(options?: McpRequestOptions): Promise<McpToolInfo[]> {
    const res = await this.rpc<{ tools?: McpToolInfo[] }>('tools/list', {}, options);
    return Array.isArray(res.tools) ? res.tools : [];
  }

  async listResources(options?: McpRequestOptions): Promise<McpResourceInfo[]> {
    const res = await this.rpc<{ resources?: McpResourceInfo[] }>(
      'resources/list',
      {},
      options
    );
    return Array.isArray(res.resources) ? res.resources : [];
  }

  async listResourceTemplates(options?: McpRequestOptions): Promise<McpResourceTemplateInfo[]> {
    const res = await this.rpc<{
      resourceTemplates?: McpResourceTemplateInfo[];
    }>('resources/templates/list', {}, options);
    return Array.isArray(res.resourceTemplates) ? res.resourceTemplates : [];
  }

  async callTool<T>(
    name: string,
    args: Record<string, unknown> = {},
    options?: McpRequestOptions & { keepEmptyArgs?: readonly string[] }
  ): Promise<{ result: T; summaryText?: string }> {
    const envelope = await this.rpc<CallToolEnvelope<T>>(
      'tools/call',
      { name, arguments: compactArgs(args, options?.keepEmptyArgs) },
      options
    );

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

  async callToolRaw(
    name: string,
    args: Record<string, unknown> = {},
    options?: McpRequestOptions
  ): Promise<McpToolTestResult> {
    const started = performance.now();
    const envelope = await this.rpc<CallToolEnvelope<unknown>>(
      'tools/call',
      { name, arguments: args },
      options
    );
    const durationMs = Math.max(0, Math.round(performance.now() - started));
    const content = Array.isArray(envelope.content) ? envelope.content : [];
    const summaryText = extractFirstText(content);
    const isError = Boolean(envelope.isError);
    return {
      toolName: name,
      mode: 'live',
      durationMs,
      isError,
      content,
      structuredContent: envelope.structuredContent,
      rawEnvelope: envelope,
      errorMessage: isError ? summaryText || `工具 ${name} 返回错误` : undefined,
    };
  }

  async readResource(uri: string, options?: McpRequestOptions): Promise<McpResourceContent> {
    const envelope = await this.rpc<ReadResourceEnvelope>('resources/read', { uri }, options);
    const item = Array.isArray(envelope.contents) ? envelope.contents[0] : undefined;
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

  async probeLegacyEndpoint(options?: McpRequestOptions): Promise<{
    reachable: boolean;
    httpStatus?: number;
    sessionId?: string;
    detail: string;
  }> {
    try {
      const response = await this.request(
        '/mcp/legacy',
        {
          method: 'POST',
          headers: this.buildHeaders(),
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
        },
        (response) => {
          // The probe only needs status and headers, even for a streaming response.
          void response.body?.cancel().catch(() => {});
          return response;
        },
        options
      );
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

  async getPersonaRepo(options?: McpRequestOptions): Promise<PersonaRepoState> {
    return this.adminJson<PersonaRepoState>('/admin/api/persona', { method: 'GET' }, options);
  }

  async getPersonaOverview(options?: McpRequestOptions): Promise<PersonaOverview> {
    return this.adminJson<PersonaOverview>('/admin/api/persona/overview', { method: 'GET' }, options);
  }

  bindEventPerson(edit: {event_id:string; expected:string; start:number; end:number; person:string}) {
    return this.adminJson<{ok:boolean}>('/admin/api/participants/event', { method:'PUT', body: JSON.stringify(edit) });
  }

  getParticipants(options?: McpRequestOptions) {
    return this.adminJson<import('./types').Participants>('/admin/api/participants', { method: 'GET' }, options);
  }

  saveParticipants(value: import('./types').Participants) {
    return this.adminJson<import('./types').Participants>('/admin/api/participants', { method: 'PUT', body: JSON.stringify(value) });
  }

  getExtraction(options?: McpRequestOptions) {
    return this.adminJson<ExtractionConfig>('/admin/api/extraction', { method: 'GET' }, options);
  }

  saveExtraction(edit: ExtractionEdit) {
    return this.adminJson<ExtractionConfig>('/admin/api/extraction', { method: 'PUT', body: JSON.stringify(edit) });
  }

  testExtraction(edit: ExtractionEdit) {
    return this.adminJson<{ ok: boolean; latency_ms: number }>(
      '/admin/api/extraction/test', { method: 'PUT', body: JSON.stringify(edit) }, { timeoutMs: 23000 }
    );
  }

  async getRuntimeMode(options?: McpRequestOptions, tenantId?: string): Promise<RuntimeModeState> {
    const cleanTenant = tenantId?.trim();
    const path = cleanTenant
      ? `/admin/api/runtime-mode?tenant_id=${encodeURIComponent(cleanTenant)}`
      : '/admin/api/runtime-mode';
    return this.adminJson<RuntimeModeState>(path, { method: 'GET' }, options);
  }

  async setRuntimeMode(mode: string, options?: McpRequestOptions): Promise<RuntimeModeState> {
    return this.adminJson<RuntimeModeState>(
      '/admin/api/runtime-mode',
      { method: 'PUT', body: JSON.stringify({ mode }) },
      options
    );
  }

  async savePersonaRepo(
    payload: { files: Record<string, string>; sync_from_disk?: boolean; git_commit: boolean; commit_message?: string },
    options?: McpRequestOptions
  ): Promise<SavePersonaResult> {
    return this.adminJson<SavePersonaResult>(
      '/admin/api/persona',
      { method: 'PUT', body: JSON.stringify(payload) },
      options
    );
  }

  async oauthOwner(change?: {username: string; password: string} | null) {
    return this.adminJson<{username: string; issuer: string}>('/admin/api/oauth-owner',
      change === undefined ? {method: 'GET'} : change === null ? {method: 'DELETE'} :
      {method: 'PUT', body: JSON.stringify(change)});
  }

  async getMcpToolCatalog(options?: McpRequestOptions): Promise<McpToolCatalog> {
    return this.adminJson<McpToolCatalog>('/admin/api/mcp-tools', { method: 'GET' }, options);
  }

  async setMcpToolOverride(
    targetKey: string,
    description: string,
    options?: McpRequestOptions
  ): Promise<McpToolCatalog> {
    return this.adminJson<McpToolCatalog>(
      '/admin/api/mcp-tools',
      { method: 'PUT', body: JSON.stringify({ target_key: targetKey, description }) },
      options
    );
  }

  async resetMcpToolOverride(targetKey: string, options?: McpRequestOptions): Promise<McpToolCatalog> {
    const qs = new URLSearchParams({ target_key: targetKey });
    return this.adminJson<McpToolCatalog>(
      `/admin/api/mcp-tools?${qs.toString()}`,
      { method: 'DELETE' },
      options
    );
  }

  async getMasks(options?: McpRequestOptions): Promise<MasksConfig> {
    return this.adminJson<MasksConfig>('/admin/api/masks', { method: 'GET' }, options);
  }

  async saveMasks(payload: MasksConfig, options?: McpRequestOptions): Promise<MasksConfig> {
    return this.adminJson<MasksConfig>(
      '/admin/api/masks',
      { method: 'PUT', body: JSON.stringify(payload) },
      options
    );
  }

  async getMaskLessons(options?: McpRequestOptions): Promise<MaskLessonsResponse> {
    return this.adminJson<MaskLessonsResponse>('/admin/api/mask-lessons', { method: 'GET' }, options);
  }

  async reviewMaskLesson(
    payload: MaskLessonReviewRequest,
    options?: McpRequestOptions
  ): Promise<MaskLessonReviewResponse> {
    return this.adminJson<MaskLessonReviewResponse>(
      '/admin/api/mask-lessons',
      { method: 'PUT', body: JSON.stringify(payload) },
      options
    );
  }

  getModels(mode: string, tenant?: string, run?: string) {
    const query = new URLSearchParams({ mode });
    if (tenant) query.set('tenant_id', tenant);
    if (run) query.set('dream_run_id', run);
    return this.adminJson<{ items: ManagedModel[] }>(`/admin/api/mental-models?${query}`, { method: 'GET' });
  }

  editModel(edit: ModelEdit, mode: string, tenant?: string) {
    const query = new URLSearchParams({ mode });
    if (tenant) query.set('tenant_id', tenant);
    return this.adminJson<{ ok: boolean }>(`/admin/api/mental-models?${query}`, {
      method: 'PUT', body: JSON.stringify(edit),
    });
  }

  async getAdminMemories(
    params: {
      tenant_id?: string;
      scope?: string;
      channel?: string;
      trust_state?: string;
      q?: string;
      limit?: number;
      include_quarantined?: boolean;
    } = {},
    options?: McpRequestOptions
  ): Promise<AdminMemoriesSnapshot> {
    const qs = new URLSearchParams();
    if (params.tenant_id) qs.set('tenant_id', params.tenant_id);
    if (params.scope) qs.set('scope', params.scope);
    if (params.channel) qs.set('channel', params.channel);
    if (params.trust_state) qs.set('trust_state', params.trust_state);
    if (params.q) qs.set('q', params.q);
    if (params.limit) qs.set('limit', String(params.limit));
    if (params.include_quarantined) qs.set('include_quarantined', 'true');
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return this.adminJson<AdminMemoriesSnapshot>(`/admin/api/memories${suffix}`, { method: 'GET' }, options);
  }

  async getAdminTimeline(
    params: {
      mode?: string;
      q?: string;
      anchor_id?: string;
      kind?: TimelineNodeKind | '';
      order?: TimelineOrder;
      limit?: number;
      cursor_at?: string;
      cursor_id?: string;
    } = {},
    options?: McpRequestOptions
  ): Promise<AdminTimelinePage> {
    const qs = new URLSearchParams();
    if (params.mode) qs.set('mode', params.mode);
    if (params.q) qs.set('q', params.q);
    if (params.anchor_id) qs.set('anchor_id', params.anchor_id);
    if (params.kind) qs.set('kind', params.kind);
    if (params.order) qs.set('order', params.order);
    if (params.limit) qs.set('limit', String(params.limit));
    if (params.cursor_at) qs.set('cursor_at', params.cursor_at);
    if (params.cursor_id) qs.set('cursor_id', params.cursor_id);
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return this.adminJson<AdminTimelinePage>(`/admin/api/timeline${suffix}`, { method: 'GET' }, options);
  }

  async updateAdminEpisode(
    payload: {
      tenant_id?: string;
      episode_id: string;
      action?: 'update' | 'approve' | 'reject';
      summary_text?: string;
      scope_domain?: string;
      disclosure_channel?: string;
      importance_score?: number;
      arousal_score?: number;
      is_pinned?: boolean;
      reason?: string;
      create_tombstone?: boolean;
    },
    options?: McpRequestOptions
  ): Promise<MemoryEpisodeRecord> {
    return this.adminJson<MemoryEpisodeRecord>(
      '/admin/api/memories/episode',
      { method: 'PUT', body: JSON.stringify(payload) },
      options
    );
  }

  async deleteAdminEpisode(
    episodeId: string,
    tombstone: boolean,
    tenantId?: string,
    reason?: string,
    options?: McpRequestOptions
  ): Promise<ForgetResult> {
    const qs = new URLSearchParams({ episode_id: episodeId });
    if (tombstone) qs.set('tombstone', 'true');
    if (tenantId) qs.set('tenant_id', tenantId);
    if (reason) qs.set('reason', reason);
    return this.adminJson<ForgetResult>(`/admin/api/memories/episode?${qs.toString()}`, { method: 'DELETE' }, options);
  }

  async updateAdminEdge(
    payload: {
      tenant_id?: string;
      edge_id: string;
      action: 'approve' | 'reject' | 'update';
    allow_untrusted_bypass?: boolean;
      reason?: string;
      fact_sentence?: string;
      object_value?: string;
      is_object_entity?: boolean;
      scope_domain?: string;
    },
    options?: McpRequestOptions
  ): Promise<MemoryUpdateResult | Record<string, unknown>> {
    return this.adminJson<MemoryUpdateResult | Record<string, unknown>>(
      '/admin/api/memories/edge',
      { method: 'PUT', body: JSON.stringify(payload) },
      options
    );
  }

  async reviewAdminProposal(
    payload: { tenant_id?: string; proposal_id: string; action: 'approve' | 'reject' },
    options?: McpRequestOptions
  ): Promise<MemoryEditProposalRecord> {
    return this.adminJson<MemoryEditProposalRecord>(
      '/admin/api/memories/proposal',
      { method: 'PUT', body: JSON.stringify(payload) },
      options
    );
  }

  private async adminJson<T>(
    path: string,
    init: RequestInit,
    options?: McpRequestOptions
  ): Promise<T> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      Accept: 'application/json',
    };
    if (this.apiKey) {
      headers['X-Admin-Api-Key'] = this.apiKey;
    }
    return this.request(
      path,
      { ...init, headers },
      async (response) => {
        const raw = await safeReadText(response);
        let parsed: Record<string, unknown> | null = null;
        try {
          const val: unknown = raw ? JSON.parse(raw) : null;
          if (val && typeof val === 'object' && !Array.isArray(val)) {
            parsed = val as Record<string, unknown>;
          }
        } catch {
          parsed = null;
        }
        const serverMsg = typeof parsed?.error === 'string' ? parsed.error : raw.trim();
        if (response.status === 401) {
          throw new McpClientError('unauthorized', serverMsg || '认证失败 (HTTP 401)：需要 PAVO_ADMIN_API_KEY。', {
            httpStatus: 401,
          });
        }
        if (response.status === 403) {
          throw new McpClientError('forbidden', serverMsg || '权限不足 (HTTP 403)：仅限人类管理员 Key (PAVO_ADMIN_API_KEY)。', {
            httpStatus: 403,
          });
        }
        if (!response.ok) {
          throw new McpClientError('tool_error', serverMsg || `管理接口返回 HTTP ${response.status}`, {
            httpStatus: response.status,
            detail: raw,
          });
        }
        if (!parsed) {
          throw new McpClientError('invalid_response', '管理接口未返回有效 JSON 对象', { detail: raw });
        }
        return parsed as unknown as T;
      },
      options
    );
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

  private async request<T>(
    path: string,
    init: RequestInit,
    readResponse: (response: Response) => T | Promise<T>,
    options?: McpRequestOptions
  ): Promise<T> {
    const controller = new AbortController();
    const signals = [controller.signal];
    if (this.signal) signals.push(this.signal);
    if (options?.signal) signals.push(options.signal);
    const signal = signals.length === 1 ? controller.signal : AbortSignal.any(signals);
    const timeoutMs = options?.timeoutMs ?? this.timeoutMs;
    const timeoutError = new McpClientError('disconnected', `请求超时（${timeoutMs} ms）`);
    const timer = setTimeout(() => controller.abort(timeoutError), timeoutMs);
    try {
      signal.throwIfAborted();
      const response = await this.fetchImpl(`${this.basePath}${path}`, {
        ...init,
        cache: 'no-store',
        signal,
      });
      const result = await readResponse(response);
      signal.throwIfAborted();
      return result;
    } catch (err) {
      if (signal.aborted) {
        if (signal.reason === timeoutError) throw timeoutError;
        throw new McpClientError('disconnected', '请求已取消');
      }
      throw classifyTransportError(err);
    } finally {
      clearTimeout(timer);
    }
  }

  private async rpc<T>(
    method: string,
    params: Record<string, unknown>,
    options?: McpRequestOptions
  ): Promise<T> {
    return this.request(
      '/mcp',
      {
        method: 'POST',
        headers: this.buildHeaders(),
        body: JSON.stringify({
          jsonrpc: '2.0',
          id: this.nextId++,
          method,
          params,
        }),
      },
      (response) => this.readRpcResponse<T>(response, method),
      options
    );
  }

  private async readRpcResponse<T>(response: Response, method: string): Promise<T> {
    if (response.status === 401) {
      void response.body?.cancel().catch(() => {});
      throw new McpClientError(
        'unauthorized',
        '认证失败 (HTTP 401)：请在顶部输入有效的运行期 X-Memory-Api-Key。',
        { httpStatus: 401 }
      );
    }
    if (response.status === 403) {
      void response.body?.cancel().catch(() => {});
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
    const rawBody = await response.text();
    const envelope = parseMcpPayload<T>(rawBody, contentType);

    if (envelope.error) {
      throw classifyToolOrRpcError(
        envelope.error.message || `JSON-RPC 错误 (${envelope.error.code})`,
        envelope.error.code
      );
    }
    if (envelope.result === undefined || envelope.result === null) {
      throw new McpClientError(
        'invalid_response',
        `方法 ${method} 返回缺少 result 字段`
      );
    }
    return envelope.result;
  }
}

function compactArgs(args: Record<string, unknown>, keepEmpty: readonly string[] = []): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(args)) {
    if (v === undefined) continue;
    if (!keepEmpty.includes(k) && (v === '' || (Array.isArray(v) && v.length === 0))) continue;
    out[k] = v;
  }
  return out;
}

function extractFirstText(
  content?: Array<{ type?: string; text?: string }>
): string | undefined {
  if (!Array.isArray(content)) return undefined;
  for (const item of content) {
    if (typeof item?.text === 'string') {
      return item.text;
    }
  }
  return undefined;
}

function parseMcpPayload<T>(
  rawBody: string,
  contentType: string
): JsonRpcEnvelope<T> {
  try {
    let candidate: string | undefined;
    if (contentType.includes('text/event-stream')) {
      for (const line of rawBody.split(/\r?\n/)) {
        if (!line.startsWith('data:')) continue;
        const data = line.slice(5).trimStart();
        if (data.startsWith('{')) candidate = data;
      }
    }
    const envelope: unknown = JSON.parse(candidate ?? rawBody);
    if (envelope === null || typeof envelope !== 'object' || Array.isArray(envelope)) {
      throw new Error('Invalid JSON-RPC envelope');
    }
    return envelope as JsonRpcEnvelope<T>;
  } catch {
    throw new McpClientError(
      'invalid_response',
      '服务端返回的响应不是合法的 JSON-RPC 载荷',
      { detail: rawBody.slice(0, 240) }
    );
  }
}

function classifyTransportError(err: unknown): McpClientError {
  if (err instanceof McpClientError) return err;
  if (err instanceof Error && err.name === 'AbortError') {
    return new McpClientError('disconnected', '请求已取消');
  }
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
