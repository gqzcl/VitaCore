import type { VitaCoreMcpClient } from './mcpClient';
import type { DreamDecisionResult, DreamInspectResult } from './types';

export function inspectDream(client: VitaCoreMcpClient, runId: string, tenantOverride: string) {
  return client.callTool<DreamInspectResult>('dream_inspect', {
    dream_run_id: runId.trim() || undefined,
    tenant_id: tenantOverride.trim() || undefined,
    include_human_diary: true,
  });
}

export function decideDream(
  client: VitaCoreMcpClient,
  runId: string,
  tenantOverride: string,
  action: 'accept' | 'partial_accept' | 'reject',
  excludeIds: string[]
) {
  return client.callTool<DreamDecisionResult>('dream_decide', {
    dream_run_id: runId,
    tenant_id: tenantOverride.trim() || undefined,
    action,
    exclude_proposal_ids: action === 'partial_accept' ? excludeIds : undefined,
  });
}
