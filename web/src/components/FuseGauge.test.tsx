import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { FuseGauge } from './FuseGauge';

describe('FuseGauge', () => {
  it('shows server recall within limit as healthy without tripping', () => {
    const html = renderToStaticMarkup(<FuseGauge latency={39} ok limit={200} />);
    expect(html).toContain('39');
    expect(html).toContain('在线内');
    expect(html).not.toContain('tripped');
  });

  it('shows idle state instead of tripped when connected but no server recall sample yet', () => {
    const html = renderToStaticMarkup(
      <FuseGauge latency={null} ok limit={200} idleLabel="待首次召回采样" />
    );
    expect(html).toContain('待首次召回采样');
    expect(html).not.toContain('已熔断');
    expect(html).not.toContain('tripped');
  });

  it('shows tripped state when server recall degrades or exceeds limit', () => {
    const byFlag = renderToStaticMarkup(<FuseGauge latency={180} ok degraded limit={200} />);
    expect(byFlag).toContain('已熔断 · 降级');
    expect(byFlag).toContain('g-read tripped');

    const byLatency = renderToStaticMarkup(<FuseGauge latency={215} ok limit={200} />);
    expect(byLatency).toContain('已熔断 · 降级');
    expect(byLatency).toContain('g-read tripped');
  });

  it('shows unreachable state when gateway health check fails', () => {
    const html = renderToStaticMarkup(<FuseGauge latency={null} ok={false} waiting={false} limit={200} />);
    expect(html).toContain('不可达 · 透传 L0 壳');
    expect(html).toContain('g-read tripped');
  });
});
