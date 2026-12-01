export type PersonaMode =
  | 'work_engineering'
  | 'work_analysis'
  | 'casual_chat'
  | 'incognito';

export type ApiErrorKind =
  | 'unauthorized'
  | 'forbidden'
  | 'disconnected'
  | 'not_found'
  | 'rpc_error'
  | 'tool_error'
  | 'invalid_response';

export class McpClientError extends Error {
  readonly kind: ApiErrorKind;
  readonly httpStatus?: number;
  readonly rpcCode?: number;
  readonly detail?: string;

  constructor(
    kind: ApiErrorKind,
    message: string,
    opts?: { httpStatus?: number; rpcCode?: number; detail?: string }
  ) {
    super(message);
    this.name = 'McpClientError';
    this.kind = kind;
    this.httpStatus = opts?.httpStatus;
    this.rpcCode = opts?.rpcCode;
    this.detail = opts?.detail;
  }
}

export interface HealthStatus {
  status: string;
}

export interface HealthCheckResult {
  ok: boolean;
  statusText: string;
  latencyMs: number;
  payload?: HealthStatus;
  error?: McpClientError;
}

export interface McpInitializeResult {
  protocolVersion: string;
  capabilities?: Record<string, unknown>;
  serverInfo?: {
    name: string;
    version: string;
  };
}

export interface McpToolAnnotations {
  readOnlyHint?: boolean;
  destructiveHint?: boolean;
}

export interface McpToolInfo {
  name: string;
  description?: string;
  annotations?: McpToolAnnotations;
  inputSchema?: Record<string, unknown>;
  outputSchema?: Record<string, unknown>;
}

export interface McpResourceInfo {
  name: string;
  uri: string;
  mimeType?: string;
  description?: string;
}

export interface McpResourceTemplateInfo {
  name: string;
  uriTemplate: string;
  mimeType?: string;
  description?: string;
}

export interface McpResourceContent {
  uri: string;
  mimeType?: string;
  text: string;
}

export type DisclosureChannel = 'explicit' | 'subconscious';

export interface MemoryItem {
  id: string;
  kind: 'fact' | 'episode' | 'rule' | 'graveyard' | 'mental_model' | string;
  content: string;
  scope_domain: string;
  disclosure_channel: DisclosureChannel | string;
  mention_policy: string;
  score: number;
  token_estimate: number;
}

export interface RecallPacket {
  explicit_facts: MemoryItem[];
  subconscious_hints: MemoryItem[];
  graveyard_warnings: MemoryItem[];
  pinned_mental_models: string[];
  included_tokens: number;
  omitted_diagnostics: Record<string, number>;
  latency_ms: number;
  degraded: boolean;
}

export interface PersonaContext {
  persona_id: string;
  display_name: string;
  playful_short_name: string;
  git_commit_sha: string;
  canonical_hash: string;
  active_mode: PersonaMode | string;
  mode_label: string;
  style_directive: string;
  allowed_domains: string[] | null;
  blocked_domains: string[] | null;
  tilde_allowed: boolean;
  playful_self_allowed: boolean;
  static_shell: string;
  immutable_rule_ids: string[] | null;
  read_only_l0: boolean;
}

export interface GraveyardEntry {
  rule_id: string;
  title: string;
  trigger_condition: string;
  guidance_body: string;
  abandoned_approach: string;
  failure_reason: string;
  effort_burned: number;
  working_alternative: string;
  similarity: number;
}

export interface MentalModelPage {
  model_page_id: string;
  scope_domain: string;
  topic_slug: string;
  title: string;
  markdown_content: string;
  evidence_count: number;
  version_no: number;
  is_pinned_briefing: boolean;
  updated_at: string;
}

export interface MemoryBriefing {
  tenant_id: string;
  active_scopes: string[] | null;
  mental_models: MentalModelPage[] | null;
  key_facts: MemoryItem[] | null;
  dead_ends: GraveyardEntry[] | null;
}

export interface GraphNode {
  entity_id: string;
  scope_domain: string;
  entity_type: string;
  canonical_name: string;
  aliases?: string[];
  mention_count?: number;
}

export interface GraphEdgeDetail {
  edge_id: string;
  scope_domain: string;
  src_entity_id: string;
  src_name: string;
  predicate: string;
  dst_entity_id?: string;
  dst_name?: string;
  literal_value?: string;
  fact_sentence: string;
  is_exclusive: boolean;
  valid_from: string;
  valid_to?: string;
  valid_upper_inf: boolean;
  system_from: string;
  source_session_id: string;
  source_turn_ids?: string[];
  source_quotes?: string[];
  source_trust_tier: string;
  trust_state: string;
  confidence: number;
  conflict_flag: boolean;
  stance_delta?: string;
  depth: number;
}

export interface GraphQueryResult {
  seed_entities: GraphNode[] | null;
  edges: GraphEdgeDetail[] | null;
  cooccurring?: string[];
}

export interface DreamProposalView {
  proposal_id: string;
  phase: string;
  action_type: string;
  risk_level: string;
  target_table: string;
  target_id?: string;
  before_state?: unknown;
  after_state: unknown;
  evidence_quotes: string[] | null;
  decision: string;
}

export interface DreamRunSummary {
  dream_run_id: string;
  tenant_id: string;
  watermark_from: string;
  watermark_to: string;
  status: string;
  started_at: string;
  decided_at?: string;
}

export interface DreamInspectResult {
  run: DreamRunSummary;
  narrative_diary?: string;
  unified_diff_md: string;
  proposals: DreamProposalView[] | null;
}

export interface DreamTriggerResult {
  job_id: string;
  idempotency_key: string;
  from: string;
  to: string;
}

export interface DreamDecisionResult {
  dream_run_id: string;
  action: 'accept' | 'partial_accept' | 'reject' | string;
}

export interface InsightResult {
  episode_id?: string;
  edge_id?: string;
  trust_state: string;
  blocked_by_tombstone: boolean;
  tombstone_reason?: string;
  redacted_secrets: number;
}

export interface ForgetResult {
  episodes_forgotten: number;
  edges_rejected: number;
  rules_quarantined: number;
  turns_erased: number;
  jobs_cancelled: number;
  tombstone_id?: string;
  session_forgotten: boolean;
}

export interface MemoryEditProposalResult {
  proposal_id: string;
  status: string;
  created_at: string;
}

export interface ReflectSynthesisResult {
  topic: string;
  synthesized: string;
  evidence_ids?: string[];
  staged_proposal_id?: string;
}

export interface CheckDeadEndsResult {
  entries: GraveyardEntry[] | null;
}
