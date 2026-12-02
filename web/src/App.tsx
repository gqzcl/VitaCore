import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { VitaCoreMcpClient } from './api/mcpClient';
import {
  HealthCheckResult,
  McpClientError,
  McpInitializeResult,
  McpResourceInfo,
  McpResourceTemplateInfo,
  McpToolInfo,
} from './api/types';
import { ErrorBoundary } from './components/ErrorBoundary';
import { Layout, NavTab } from './components/Layout';
import { DreamPage } from './pages/DreamPage';
import { HealthPage } from './pages/HealthPage';
import { KnowledgeBasePage } from './pages/KnowledgeBasePage';
import { MemoryGraphPage } from './pages/MemoryGraphPage';
import { PersonaGraveyardPage } from './pages/PersonaGraveyardPage';

export const App: React.FC = () => (
  <ErrorBoundary>
    <AdminConsole />
  </ErrorBoundary>
);

const AdminConsole: React.FC = () => {
  const client = useMemo(() => new VitaCoreMcpClient(), []);

  const [activeTab, setActiveTab] = useState<NavTab>('health');
  const [tenantOverride, setTenantOverride] = useState('');
  const [hasApiKey, setHasApiKey] = useState(false);
  const [paletteRequest, setPaletteRequest] = useState(0);

  const openCommandPalette = useCallback(() => {
    setActiveTab('kb');
    setPaletteRequest((request) => request + 1);
  }, []);

  const changeTab = (tab: NavTab) => {
    setPaletteRequest(0);
    setActiveTab(tab);
  };

  const [loading, setLoading] = useState(false);
  const [health, setHealth] = useState<HealthCheckResult | null>(null);
  const [initInfo, setInitInfo] = useState<McpInitializeResult | null>(null);
  const [tools, setTools] = useState<McpToolInfo[]>([]);
  const [resources, setResources] = useState<McpResourceInfo[]>([]);
  const [templates, setTemplates] = useState<McpResourceTemplateInfo[]>([]);
  const [mcpError, setMcpError] = useState<unknown>(null);

  const refreshConnection = useCallback(async () => {
    setLoading(true);
    setMcpError(null);

    const healthRes = await client.checkHealth();
    setHealth(healthRes);

    try {
      const [initRes, toolsRes, resList, tplList] = await Promise.all([
        client.initialize(),
        client.listTools(),
        client.listResources(),
        client.listResourceTemplates(),
      ]);
      setInitInfo(initRes);
      setTools(toolsRes);
      setResources(resList);
      setTemplates(tplList);
    } catch (err) {
      setInitInfo(null);
      setTools([]);
      setResources([]);
      setTemplates([]);
      setMcpError(err);
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void refreshConnection();
  }, [refreshConnection]);

  const handleApplyApiKey = (key: string) => {
    client.setApiKey(key);
    setHasApiKey(client.hasApiKey());
    void refreshConnection();
  };

  const handleClearApiKey = () => {
    client.clearApiKey();
    setHasApiKey(false);
    void refreshConnection();
  };

  const healthStatus: 'loading' | 'ok' | 'disconnected' =
    loading && !health ? 'loading' : health?.ok ? 'ok' : 'disconnected';

  let mcpStatus:
    | 'loading'
    | 'connected'
    | 'unauthorized'
    | 'forbidden'
    | 'disconnected' = 'connected';
  if (loading && !initInfo && !mcpError) {
    mcpStatus = 'loading';
  } else if (mcpError instanceof McpClientError) {
    if (mcpError.kind === 'unauthorized') mcpStatus = 'unauthorized';
    else if (mcpError.kind === 'forbidden') mcpStatus = 'forbidden';
    else mcpStatus = 'disconnected';
  } else if (mcpError) {
    mcpStatus = 'disconnected';
  } else if (!initInfo) {
    mcpStatus = 'loading';
  }

  return (
    <Layout
      activeTab={activeTab}
      onTabChange={changeTab}
      healthStatus={healthStatus}
      mcpStatus={mcpStatus}
      tenantOverride={tenantOverride}
      onTenantOverrideChange={setTenantOverride}
      hasApiKey={hasApiKey}
      onApplyApiKey={handleApplyApiKey}
      onClearApiKey={handleClearApiKey}
      onRefreshAll={() => void refreshConnection()}
      onOpenCommandPalette={openCommandPalette}
    >
      {activeTab === 'health' && (
        <HealthPage
          client={client}
          health={health}
          initInfo={initInfo}
          tools={tools}
          resources={resources}
          templates={templates}
          mcpError={mcpError}
          loading={loading}
          onRefresh={() => void refreshConnection()}
        />
      )}
      {activeTab === 'kb' && (
        <KnowledgeBasePage
          key={tenantOverride.trim()}
          client={client}
          tenantOverride={tenantOverride}
          paletteRequest={paletteRequest}
          onPaletteClose={() => setPaletteRequest(0)}
          tools={tools}
        />
      )}
      {activeTab === 'memory' && (
        <MemoryGraphPage client={client} tenantOverride={tenantOverride} />
      )}
      {activeTab === 'dream' && (
        <DreamPage
          key={tenantOverride.trim()}
          client={client}
          tenantOverride={tenantOverride}
        />
      )}
      {activeTab === 'persona' && (
        <PersonaGraveyardPage client={client} tenantOverride={tenantOverride} />
      )}
    </Layout>
  );
};
