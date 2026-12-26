export type PersonaMode = string;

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

export interface EvidenceTime {
  occurred_at?: string;
  valid_from?: string;
  valid_to?: string;
}

export interface SearchRange {
  scopes?: string[];
  time_window?: { start: string; end: string };
}

export interface RecallOptions extends SearchRange {
  budget_tokens?: number;
  trace?: boolean;
  query_timestamp?: string;
}

export interface ReflectionOptions extends SearchRange {
  read_only?: boolean;
}

export interface Observation {
  topic?: string;
  confidence?: number;
  basis?: string;
  steps?: { date: string; label: string; text: string; evidence_id: string }[];
  scope_domain: string;
  summary: string;
  evidence_ids: string[];
}

export interface MemoryItem extends EvidenceTime {
  has_correction?: boolean;
  is_lesson?: boolean;
  trace?: {
    lexical_rank?: number;
    semantic_rank?: number;
    graph_rank?: number;
    temporal_rank?: number;
    rrf: number;
    modulation: number;
  };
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
  practice_links?: { from: string; to: string; relation: string }[];
  archives?: { record_code: string; title: string; scope_domain: string; version: number; semantic?: boolean }[];
  time_window?: SearchRange['time_window'];
  observations?: Observation[];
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

export interface ModelRevision extends Pick<MentalModelPage,
  'title' | 'markdown_content' | 'version_no' | 'is_pinned_briefing' | 'updated_at'> {
  origin: 'dream' | 'admin' | 'prior';
  dream_run_id?: string | null;
}

export interface ManagedModel extends MentalModelPage, ModelRevision {
  masks: string[];
  history: ModelRevision[];
}

export interface ModelEdit {
  model_page_id: string;
  expected_version: number;
  title?: string;
  markdown_content?: string;
  is_pinned_briefing?: boolean;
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
  disclosure_channel?: string;
  mention_policy?: string;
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
  source_masks?: string[];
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

export interface InsightResult {
  episode_id?: string;
  edge_id?: string;
  trust_state: string;
  conflict_flag?: boolean;
  conflicting_edge_ids?: string[];
  blocked_by_tombstone: boolean;
  tombstone_reason?: string;
  redacted_secrets: number;
}

export interface MemoryUpdateResult {
  memory_id: string;
  previous_id?: string;
  kind: 'episode' | 'fact' | string;
  trust_state: string;
  superseded_count?: number;
  redacted_secrets: number;
  blocked_by_tombstone?: boolean;
  tombstone_reason?: string;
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

export interface EvidenceRelation {
  kind: string;
  scope_domain: string;
  from: string;
  via?: string;
  to: string;
  evidence_ids: string[];
}

export interface ReflectSynthesisResult {
  time_window?: SearchRange['time_window'];
  rounds?: { strategy: string; added: number }[];
  evidence?: (EvidenceTime & { id: string; scope_domain: string; kind: string; content: string; source_trust_tier: string })[];
  observations?: Observation[];
  relations?: EvidenceRelation[];
  conflicts?: EvidenceRelation[];
  topic: string;
  synthesized: string;
  evidence_ids?: string[];
  staged_proposal_id?: string;
}

export type KBEntryKind = 'log' | 'note' | 'milestone' | 'incident';
export type KBWritePolicy = 'direct' | 'pending_review';
export type KBSearchMode = 'hybrid' | 'lexical' | 'semantic' | 'exact_code';
export type KBProposalStatus = 'pending' | 'approved' | 'rejected';

export interface KBSearchReq {
  query?: string;
  search_mode?: KBSearchMode;
  category_slug?: string;
  tags?: string[];
  status?: string;
  scope_domain?: string;
  metadata_filters?: Record<string, string>;
  deleted_mode?: 'active' | 'only_deleted' | 'all';
  include_body?: boolean;
  mode?: PersonaMode;
  sort_by?: string;
  limit?: number;
  offset?: number;
}

export interface KBFieldSchema {
  key: string;
  label: string;
  type: 'text' | 'enum' | 'url' | 'date' | 'number';
  options?: string[];
  required?: boolean;
  placeholder?: string;
}

export interface KBCategory {
  category_id: string;
  slug: string;
  code_prefix: string;
  name: string;
  description: string;
  field_schema: KBFieldSchema[] | null;
  agent_write_policy: KBWritePolicy;
  next_seq: number;
  record_count: number;
  created_at: string;
  updated_at: string;
}

export interface KBTagCount {
  tag: string;
  count: number;
}

export interface KBTaxonomyResult {
  tenant_id: string;
  categories: KBCategory[];
  top_tags: KBTagCount[];
}

export interface KBRecord {
  record_id: string;
  tenant_id: string;
  record_code: string;
  category_slug: string;
  title: string;
  summary: string;
  body_markdown?: string;
  tags: string[];
  status: 'draft' | 'active' | 'archived' | 'deprecated' | string;
  scope_domain: string;
  source_actor: string;
  source_trust_tier: string;
  current_version: number;
  metadata: Record<string, unknown>;
  embedding_model: string;
  has_embedding: boolean;
  created_at: string;
  updated_at: string;
  deleted_at?: string;
}

export interface KBRecordEntry {
  entry_id: string;
  record_id: string;
  entry_kind: KBEntryKind;
  entry_text: string;
  author_actor: string;
  source_trust_tier: string;
  created_at: string;
}

export interface KBRecordLink {
  link_id: string;
  direction: 'outgoing' | 'incoming' | string;
  relation_type: string;
  note: string;
  peer_record_id: string;
  peer_record_code: string;
  peer_title: string;
  peer_category_slug: string;
  peer_status: string;
  created_at: string;
}

export interface KBRecordVersion {
  version_id: string;
  record_id: string;
  version_no: number;
  category_slug: string;
  title: string;
  summary: string;
  body_markdown: string;
  tags: string[];
  status: string;
  scope_domain: string;
  metadata: Record<string, unknown>;
  change_note: string;
  editor_actor: string;
  source_trust_tier: string;
  rolled_back_from_version?: number;
  created_at: string;
}

export interface KBRecordDetail {
  record: KBRecord;
  outgoing_links: KBRecordLink[];
  incoming_links: KBRecordLink[];
  entries: KBRecordEntry[] | null;
  versions?: KBRecordVersion[];
  code_aliases?: string[];
  redirected_from?: string;
}

export interface KBSearchHit {
  record: KBRecord;
  score: number;
  match_source: string;
  snippet: string;
}

export interface KBSearchResult {
  tenant_id: string;
  query: string;
  search_mode_used: string;
  degraded_semantic: boolean;
  total_count: number;
  total_is_exact?: boolean;
  has_more?: boolean;
  latency_ms: number;
  items: KBSearchHit[];
}

export interface KBRecordWriteResult {
  record: KBRecord;
  redacted_secrets: number;
  embedded: boolean;
  links_created?: number;
  pending_review?: boolean;
  staged_proposal_id?: string;
}

export interface KBAppendEntryResult {
  record_code: string;
  entry?: KBRecordEntry;
  redacted_secrets: number;
  pending_review?: boolean;
  staged_proposal_id?: string;
}

export type KBProposalActionType = 'create' | 'update' | 'append' | 'rollback' | 'delete' | 'link';

export interface KBWriteProposal {
  proposal_id: string;
  tenant_id: string;
  action_type: KBProposalActionType;
  target_record_id?: string;
  target_record_code?: string;
  category_slug: string;
  proposed_payload: unknown;
  change_note: string;
  proposer_actor: string;
  source_trust_tier: string;
  status: KBProposalStatus;
  review_note?: string;
  created_at: string;
  decided_at?: string;
}

export interface KBListProposalsResult {
  tenant_id: string;
  proposals: KBWriteProposal[] | null;
}

export interface KBReviewProposalResult {
  proposal: KBWriteProposal;
  applied?: KBRecordWriteResult;
  applied_log?: KBAppendEntryResult;
  applied_link?: KBLinkResult;
}

export interface KBDeleteRecordResult {
  record_id: string;
  record_code: string;
  hard_delete: boolean;
  deleted_at?: string;
  pending_review?: boolean;
  staged_proposal_id?: string;
}

export interface KBDeleteCategoryResult {
  deleted_slug: string;
  target_slug?: string;
  migrated_records: number;
  aliases_created: number;
}

export interface KBGraphNode {
  record_id: string;
  record_code: string;
  category_slug: string;
  title: string;
  status: string;
  scope_domain: string;
}

export interface KBGraphEdge {
  link_id: string;
  src_code: string;
  dst_code: string;
  relation_type: string;
  note?: string;
}

export interface KBGraphResult {
  tenant_id: string;
  nodes: KBGraphNode[] | null;
  edges: KBGraphEdge[] | null;
}

export interface KBExportRecord {
  record: KBRecord;
  entries?: KBRecordEntry[];
  outgoing_links?: KBRecordLink[];
  markdown_file?: string;
}

export interface KBExportBundle {
  schema_version: string;
  tenant_id: string;
  format: 'json' | 'markdown';
  exported_at: string;
  categories: KBCategory[] | null;
  records: KBExportRecord[] | null;
}

export interface KBImportResult {
  tenant_id: string;
  dry_run: boolean;
  categories_upserted: number;
  created: number;
  updated: number;
  skipped: number;
  failed: number;
  items: Array<{
    index: number;
    record_code: string;
    action: 'created' | 'updated' | 'skipped' | 'error';
    error?: string;
  }> | null;
}

export interface KBRecordHistoryResult {
  record_id: string;
  record_code: string;
  current_version: number;
  versions: KBRecordVersion[];
  compare_from?: number;
  compare_to?: number;
  unified_diff?: string;
}

export interface KBLinkResult {
  action: string;
  src_code: string;
  dst_code: string;
  relation_type: string;
  affected: number;
  pending_review?: boolean;
  staged_proposal_id?: string;
}

export interface PersonaFileEntry {
  path: string;
  label: string;
  description: string;
  content: string;
  disk_changed?: boolean;
}

export interface ImmutableRuleView {
  id: string;
  title: string;
  statement: string;
}

export interface PersonaTraitView {
  key: string;
  label: string;
  text: string;
}

export interface PersonaSectionView {
  key: string;
  title: string;
  items: PersonaTraitView[];
}

export interface PersonaModeView {
  id: string;
  label: string;
  description?: string;
  isolation_policy: 'full' | 'work_isolated' | 'incognito' | string;
  is_default: boolean;
  allowed_domains: string[];
  blocked_domains: string[];
  max_warmth?: number;
  tilde_allowed?: boolean;
  playful_self_allowed?: boolean;
  style_directive: string;
}

export interface PersonaAnchorView {
  id: string;
  mode_tag: string;
  mode_label: string;
  is_static_prefix: boolean;
  is_a_anchor_pair: boolean;
  reminder?: string;
  user_utterance: string;
  assistant_exemplar: string;
  rationale?: string;
}

export interface PersonaPatchView {
  model_family: string;
  model_pattern: string;
  api_wire_format: string;
  prompt_syntax: string;
  calibration_rules?: string[];
}

export interface PersonaOverview {
  persona_id: string;
  display_name: string;
  playful_short_name?: string;
  description?: string;
  archetype?: string;
  relationship_stance?: string;
  git_commit_sha: string;
  canonical_hash: string;
  default_mode: string;
  active_default_mode: string;
  sections: PersonaSectionView[];
  rules: ImmutableRuleView[];
  modes: PersonaModeView[];
  patches: PersonaPatchView[];
  anchors: PersonaAnchorView[];
  banned_slop: string[];
}

export interface RecallFuseTelemetry {
  limit_ms: number;
  last_latency_ms?: number;
  last_degraded?: boolean;
  last_observed_at?: string;
  last_access_track?: string;
}

export interface RuntimeModeState {
  configured_mode: string;
  effective_mode: string;
  modes: PersonaModeView[];
  overview: PersonaOverview;
  recall_fuse?: RecallFuseTelemetry;
}

export interface PersonaRepoState {
  repo_dir: string;
  writable: boolean;
  git_commit_sha: string;
  canonical_hash: string;
  disk_canonical_hash?: string;
  disk_out_of_sync?: boolean;
  disk_changed_files?: string[];
  disk_validation_error?: string;
  persona_id: string;
  display_name: string;
  playful_short_name: string;
  rules: ImmutableRuleView[];
  overview?: PersonaOverview;
  files: PersonaFileEntry[];
}

export interface SavePersonaResult {
  git_commit_sha: string;
  canonical_hash: string;
  synced: boolean;
  git_committed: boolean;
  git_note?: string;
  state: PersonaRepoState;
}

export interface McpToolDescriptor {
  agent_entry?: string;
  agent_input_schema?: Record<string, unknown>;
  name: string;
  title_zh?: string;
  group?: string;
  access_mode?: 'read' | 'write' | 'destructive' | string;
  function_summary_zh?: string;
  when_to_use_zh?: string;
  params_summary_zh?: string;
  default_description: string;
  effective_description: string;
  overridden: boolean;
  admin_only: boolean;
  updated_at?: string;
}

export interface McpToolCatalog {
  agent_instructions?: string;
  default_instructions: string;
  effective_instructions: string;
  instructions_guide_zh?: string;
  instructions_overridden: boolean;
  instructions_updated_at?: string;
  tools: McpToolDescriptor[];
}

export interface McpToolTestResult {
  toolName: string;
  mode: 'live';
  durationMs: number;
  isError: boolean;
  content: Array<{ type?: string; text?: string }>;
  structuredContent?: unknown;
  rawEnvelope: unknown;
  errorMessage?: string;
}

export interface MemoryEpisodeRecord {
  summary_template?: string;
  episode_id: string;
  scope_domain: string;
  thematic_scope: string;
  summary_text: string;
  source_session_id: string;
  occurred_at: string;
  source_trust_tier: string;
  trust_state: string;
  lifecycle_state: string;
  disclosure_channel: 'explicit' | 'subconscious' | string;
  mention_policy: string;
  importance_score: number;
  arousal_score: number;
  recall_count: number;
  contradiction_cnt: number;
  is_pinned: boolean;
  created_at: string;
}

export interface CandidateFact extends GraphEdgeDetail {
  conflicting_edges?: GraphEdgeDetail[];
}

export interface MemoryEditProposalRecord {
  proposal_id: string;
  scope_domain: string;
  target_table: string;
  target_id?: string;
  proposed_change: unknown;
  reason: string;
  source_trust_tier: string;
  status: string;
  created_at: string;
  decided_at?: string;
}

export interface AdminMemoryCounts {
  episodes_total: number;
  edges_total: number;
  pending_edges: number;
  pending_episodes: number;
  pending_proposals: number;
  quarantined_total: number;
}

export type MemoryRoutingKind = 'skip' | 'fact' | 'event' | 'lesson' | 'archive' | 'blocked';
export type MemoryRoutingMethod = 'llm' | 'rules' | 'gate';

export interface MemoryRoutingRecord {
  job_id: string;
  created_at: string;
  scope_domain: string;
  kind: MemoryRoutingKind;
  reason: string;
  method: MemoryRoutingMethod;
  episode_id?: string;
  preview?: string;
}

export interface AdminMemoriesSnapshot {
  tenant_id: string;
  counts: AdminMemoryCounts;
  episodes: MemoryEpisodeRecord[];
  edges: GraphEdgeDetail[];
  candidate_facts: CandidateFact[];
  candidate_episodes: MemoryEpisodeRecord[];
  edit_proposals: MemoryEditProposalRecord[];
  routing?: MemoryRoutingRecord[];
}

export type TimelineNodeKind = 'event' | 'memory' | 'lesson' | 'fact' | 'rule';
export type TimelineLinkRelation =
  | 'derived_from'
  | 'related'
  | 'corrects'
  | 'reported_cause'
  | 'continues'
  | 'supports'
  | 'challenges';
export type TimelineOrder = 'desc' | 'asc';

export interface TimelineNode {
  id: string;
  kind: TimelineNodeKind;
  summary: string;
  scope: string;
  occurred_at: string;
  recorded_at: string;
  time_basis?: string;
  supporting_events?: number;
  challenging_events?: number;
}

export interface TimelineLink {
  from: string;
  to: string;
  relation: TimelineLinkRelation;
}

export interface TimelineCursor {
  occurred_at: string;
  id: string;
}

export interface AdminTimelinePage {
  nodes: TimelineNode[];
  links: TimelineLink[];
  total: number;
  has_more: boolean;
  next_cursor?: TimelineCursor;
  order: TimelineOrder;
}

export interface ExtractionConfig {
  enabled: boolean;
  base_url: string;
  model: string;
  has_key: boolean;
  source: 'database' | 'environment' | 'locked';
}

export interface ExtractionEdit {
  enabled: boolean;
  base_url: string;
  model: string;
  api_key?: string;
  clear_key?: boolean;
}

export interface Participant {
  id: string;
  name: string;
  context: string;
  scope: string;
}
export interface Participants {
  owner: string;
  agent: string;
  people: Participant[];
  revision: number;
}

export interface MaskItem {
  id: string;
  name: string;
  style: string;
  enabled: boolean;
  capture: boolean;
  dream: boolean;
}

export interface MaskBindings {
  aurabot: string;
  hakimipara: string;
}

export interface MasksConfig {
  revision: string;
  masks: MaskItem[];
  bindings: MaskBindings;
}

export type MaskLessonStatus = 'pending' | 'approved' | 'rejected';

export interface MaskLessonItem {
  id: string;
  mask_id: string;
  kind: string;
  summary: string;
  status: MaskLessonStatus | string;
  lesson: string;
}

export interface MaskLessonsResponse {
  items: MaskLessonItem[];
}

export interface MaskLessonReviewRequest {
  id: string;
  status: 'approved' | 'rejected';
  lesson: string;
}

export interface MaskLessonReviewResponse {
  ok: boolean;
}
