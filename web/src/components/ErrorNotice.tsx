import React from 'react';
import { McpClientError } from '../api/types';

export interface ErrorNoticeProps {
  error: unknown;
  title?: string;
}

export const ErrorNotice: React.FC<ErrorNoticeProps> = ({ error, title }) => {
  if (!error) return null;

  const isClientErr = error instanceof McpClientError;
  const kind = isClientErr ? error.kind : 'rpc_error';
  const message =
    error instanceof Error ? error.message : String(error);

  const toneClass =
    kind === 'unauthorized'
      ? 'vc-alert--warn'
      : kind === 'not_found'
        ? 'vc-alert--info'
        : 'vc-alert--danger';

  const heading =
    title ??
    (kind === 'unauthorized'
      ? '未通过认证 (401)'
      : kind === 'forbidden'
        ? '请求被拒绝 (403)'
        : kind === 'disconnected'
          ? '连接不可用'
          : kind === 'not_found'
            ? '未找到匹配记录'
            : '请求失败');

  return (
    <div className={`vc-alert ${toneClass}`} role="alert">
      <div className="vc-alert__title">{heading}</div>
      <div className="vc-alert__body">{message}</div>
      {kind === 'unauthorized' && (
        <div className="vc-alert__hint">
          请在页面顶部输入有效的运行期 <code>X-Memory-Api-Key</code> 并点击“应用 Key”。
        </div>
      )}
      {kind === 'forbidden' && (
        <div className="vc-alert__hint">
          请确认浏览器通过 <code>http://127.0.0.1:5173</code> 或 <code>http://localhost:5173</code> 访问，并核对后端 <code>PAVO_ALLOWED_ORIGINS</code>。
        </div>
      )}
    </div>
  );
};
