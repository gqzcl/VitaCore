import React, { useState } from 'react';
import { VitaCoreMcpClient } from '../api/mcpClient';
import {
  HealthCheckResult,
  McpInitializeResult,
  McpResourceInfo,
  McpResourceTemplateInfo,
  McpToolInfo,
} from '../api/types';
import { ContractGapBanner, ContractGapItem } from '../components/ContractGapBanner';
import { ErrorNotice } from '../components/ErrorNotice';
import { StatusBadge } from '../components/StatusBadge';

export interface HealthPageProps {
  client: VitaCoreMcpClient;
  health: HealthCheckResult | null;
  initInfo: McpInitializeResult | null;
  tools: McpToolInfo[];
  resources: McpResourceInfo[];
  templates: McpResourceTemplateInfo[];
  mcpError: unknown;
  loading: boolean;
  onRefresh: () => void;
}

const CAPABILITY_GAPS: ContractGapItem[] = [
  {
    capability: '数据库与 Embedding 后端运行态明细',
    missingContract: 'GET /healthz 仅返回 {"status":"ok"}',
    note: '可通过 recall_memory 的 degraded / latency_ms 间接观察 200ms 熔断情况',
  },
  {
    capability: '候选事实人工队列与直接审核/别名注册',
    missingContract: 'ListCandidateFacts / ReviewCandidateFact / RegisterAlias 未暴露 HTTP/MCP 接口',
    cliCommand: 'pavo facts pending | approve | reject | alias',
    note: '做梦引擎触发后可在“离线做梦”页面审阅 promote_l1_edge 提案',
  },
  {
    capability: '做梦历史运行列表与可审计回滚',
    missingContract: '无 dream_list；Rollback 未暴露 MCP 工具',
    cliCommand: 'pavo dream rollback <dream-run-id>',
  },
  {
    capability: '记忆修订提案列表与审批',
    missingContract: 'propose_memory_edit 可提交，但 ListPendingEditProposals 暂未暴露 MCP/HTTP 接口',
    note: '需要直接查询或由后续治理入口审批',
  },
  {
    capability: '受控历史向量回填与模型空间切换',
    missingContract: 'Reembed 未暴露 HTTP/MCP 接口（防止浏览器误触发全库批量操作）',
    cliCommand: 'pavo reembed --dry-run / --apply',
  },
  {
    capability: 'L0 Git 人格同步',
    missingContract: 'L0 物理只读；SyncFromGit 仅在 CLI 执行',
    cliCommand: 'pavo sync --repo ./persona-repo',
  },
];

export const HealthPage: React.FC<HealthPageProps> = ({
  client,
  health,
  initInfo,
  tools,
  resources,
  templates,
  mcpError,
  loading,
  onRefresh,
}) => {
  const [legacyProbe, setLegacyProbe] = useState<{
    busy: boolean;
    result?: { reachable: boolean; httpStatus?: number; sessionId?: string; detail: string };
  }>({ busy: false });

  const handleProbeLegacy = async () => {
    setLegacyProbe({ busy: true });
    const res = await client.probeLegacyEndpoint();
    setLegacyProbe({ busy: false, result: res });
  };

  const readOnlyCount = tools.filter((t) => t.annotations?.readOnlyHint).length;
  const destructiveCount = tools.filter((t) => t.annotations?.destructiveHint).length;

  return (
    <div className="vc-list">
      <div className="vc-page-head">
        <div>
          <h2>服务健康与连接状态</h2>
          <p>
            探测同源代理后的 <code>/healthz</code>、无状态 <code>/mcp</code> 握手、已注册工具/资源以及接口边界。
          </p>
        </div>
        <div className="vc-actions">
          <button
            type="button"
            className="vc-btn vc-btn--secondary"
            onClick={handleProbeLegacy}
            disabled={legacyProbe.busy}
          >
            {legacyProbe.busy ? '探测中…' : '探测 /mcp/legacy'}
          </button>
          <button
            type="button"
            className="vc-btn vc-btn--primary"
            onClick={onRefresh}
            disabled={loading}
          >
            {loading ? '检查中…' : '重新检查健康与 MCP'}
          </button>
        </div>
      </div>

      {health?.error && <ErrorNotice error={health.error} title="/healthz 健康检查失败" />}
      {Boolean(mcpError) && <ErrorNotice error={mcpError} title="/mcp 握手或清单拉取受限" />}

      {legacyProbe.result && (
        <div
          className={`vc-alert ${legacyProbe.result.reachable ? 'vc-alert--ok' : 'vc-alert--warn'}`}
          role="status"
        >
          <div className="vc-alert__title">/mcp/legacy 有状态兼容端点探测结果</div>
          <div className="vc-alert__body">
            {legacyProbe.result.detail}
            {legacyProbe.result.sessionId && (
              <>
                {' '}
                · Session: <code className="vc-code-inline">{legacyProbe.result.sessionId}</code>
              </>
            )}
          </div>
        </div>
      )}

      <section className="vc-grid vc-grid--4" aria-label="连接概览">
        <div className="vc-stat">
          <div className="vc-stat__label">/healthz HTTP 状态</div>
          <div className="vc-stat__value">
            {loading && !health ? (
              <StatusBadge status="loading" />
            ) : health?.ok ? (
              <StatusBadge status="ok" customLabel={`ok (${health.latencyMs} ms)`} />
            ) : (
              <StatusBadge status="disconnected" customLabel={health?.statusText || '不可达'} />
            )}
          </div>
        </div>

        <div className="vc-stat">
          <div className="vc-stat__label">MCP 服务实例</div>
          <div className="vc-stat__value">
            {initInfo?.serverInfo
              ? `${initInfo.serverInfo.name} v${initInfo.serverInfo.version}`
              : '未握手'}
          </div>
          <div className="vc-muted vc-small">
            协议版本：{initInfo?.protocolVersion ?? '—'}
          </div>
        </div>

        <div className="vc-stat">
          <div className="vc-stat__label">已注册 MCP 工具</div>
          <div className="vc-stat__value">{tools.length} 个</div>
          <div className="vc-muted vc-small">
            只读 {readOnlyCount} · 高危破坏性 {destructiveCount} · L0 写入 0
          </div>
        </div>

        <div className="vc-stat">
          <div className="vc-stat__label">已注册只读资源</div>
          <div className="vc-stat__value">
            {resources.length + templates.length} 个
          </div>
          <div className="vc-muted vc-small">
            固定资源 {resources.length} · 模板 {templates.length}
          </div>
        </div>
      </section>

      <section className="vc-card">
        <div className="vc-card__head">
          <h3 className="vc-card__title">已注册 MCP 工具清单 ({tools.length})</h3>
          <span className="vc-muted vc-small">来源：POST /mcp → tools/list</span>
        </div>
        {loading && tools.length === 0 ? (
          <div className="vc-empty">正在拉取 MCP 工具清单…</div>
        ) : tools.length === 0 ? (
          <div className="vc-empty">
            尚未获取到工具列表。若后端配置了 <code>PAVO_MEMORY_API_KEY</code>，请先在顶部应用运行期 Key。
          </div>
        ) : (
          <div className="vc-table-wrap">
            <table className="vc-table">
              <thead>
                <tr>
                  <th>工具名称</th>
                  <th>权限分级</th>
                  <th>说明</th>
                </tr>
              </thead>
              <tbody>
                {tools.map((tool) => {
                  const isReadOnly = Boolean(tool.annotations?.readOnlyHint);
                  const isDestructive = Boolean(tool.annotations?.destructiveHint);
                  const permKey = isDestructive
                    ? 'tool_destructive'
                    : isReadOnly
                      ? 'tool_readonly'
                      : 'tool_write';
                  return (
                    <tr key={tool.name}>
                      <td className="vc-mono">
                        <strong>{tool.name}</strong>
                      </td>
                      <td>
                        <StatusBadge status={permKey} />
                      </td>
                      <td>{tool.description || '—'}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="vc-card">
        <div className="vc-card__head">
          <h3 className="vc-card__title">
            已注册 MCP 只读资源与模板 ({resources.length + templates.length})
          </h3>
          <span className="vc-muted vc-small">
            来源：resources/list + resources/templates/list
          </span>
        </div>
        {resources.length + templates.length === 0 ? (
          <div className="vc-empty">尚未获取到 MCP 资源定义。</div>
        ) : (
          <div className="vc-table-wrap">
            <table className="vc-table">
              <thead>
                <tr>
                  <th>类型</th>
                  <th>名称</th>
                  <th>URI / 模板</th>
                  <th>MIME 类型</th>
                </tr>
              </thead>
              <tbody>
                {resources.map((res) => (
                  <tr key={res.uri}>
                    <td>
                      <StatusBadge status="tool_readonly" customLabel="固定资源" />
                    </td>
                    <td>{res.name}</td>
                    <td className="vc-mono vc-small">{res.uri}</td>
                    <td className="vc-mono vc-small">{res.mimeType || 'text/plain'}</td>
                  </tr>
                ))}
                {templates.map((tpl) => (
                  <tr key={tpl.uriTemplate}>
                    <td>
                      <StatusBadge status="readonly" customLabel="资源模板" />
                    </td>
                    <td>{tpl.name}</td>
                    <td className="vc-mono vc-small">{tpl.uriTemplate}</td>
                    <td className="vc-mono vc-small">{tpl.mimeType || 'text/plain'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <ContractGapBanner
        title="当前服务端接口覆盖范围与能力限制"
        summary="本前端严格对接 Go 后端实际挂载的 /healthz、/mcp 与 /mcp/legacy；下表能力未暴露 HTTP/MCP 接口，请使用本机 pavo CLI 执行。"
        items={CAPABILITY_GAPS}
      />
    </div>
  );
};
