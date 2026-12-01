import React from 'react';

export interface ContractGapItem {
  capability: string;
  missingContract: string;
  cliCommand?: string;
  note?: string;
}

export interface ContractGapBannerProps {
  title: string;
  summary: string;
  items: ContractGapItem[];
}

export const ContractGapBanner: React.FC<ContractGapBannerProps> = ({
  title,
  summary,
  items,
}) => {
  return (
    <section className="vc-gap-banner" aria-label={title}>
      <div className="vc-gap-banner__head">
        <span className="vc-badge vc-badge--neutral">接口边界 / 仅 CLI 可用</span>
        <h3 className="vc-gap-banner__title">{title}</h3>
      </div>
      <p className="vc-gap-banner__summary">{summary}</p>
      <div className="vc-table-wrap">
        <table className="vc-table vc-table--compact">
          <thead>
            <tr>
              <th>交互能力</th>
              <th>当前 HTTP / MCP 契约状态</th>
              <th>本机 CLI 替代命令</th>
            </tr>
          </thead>
          <tbody>
            {items.map((item, idx) => (
              <tr key={idx}>
                <td>
                  <strong>{item.capability}</strong>
                  {item.note && <div className="vc-muted vc-small">{item.note}</div>}
                </td>
                <td className="vc-mono vc-small">{item.missingContract}</td>
                <td>
                  {item.cliCommand ? (
                    <code className="vc-code-inline">{item.cliCommand}</code>
                  ) : (
                    <span className="vc-muted">—</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
};
