import React from 'react';

export type BadgeTone =
  | 'ok'
  | 'warn'
  | 'danger'
  | 'info'
  | 'neutral'
  | 'purple';

interface StatusMeta {
  label: string;
  tone: BadgeTone;
}

const STATUS_MAP: Record<string, StatusMeta> = {
  // 连接与运行状态
  connected: { label: '已连接', tone: 'ok' },
  ok: { label: '正常', tone: 'ok' },
  unauthorized: { label: '未认证 (401)', tone: 'warn' },
  forbidden: { label: '禁止访问 (403)', tone: 'danger' },
  disconnected: { label: '未连接', tone: 'danger' },
  loading: { label: '检测中', tone: 'info' },
  degraded: { label: '200ms 熔断降级', tone: 'warn' },
  readonly: { label: 'L0 物理只读', tone: 'info' },

  // 记忆 / 事实信任状态
  verified: { label: '已验证', tone: 'ok' },
  corroborated: { label: '已佐证', tone: 'ok' },
  candidate: { label: '候选待审', tone: 'warn' },
  quarantined: { label: '已隔离', tone: 'purple' },
  rejected: { label: '已拒绝', tone: 'danger' },
  forgotten: { label: '已遗忘', tone: 'danger' },

  // 冲突标记
  conflict: { label: '存在冲突', tone: 'danger' },

  // 做梦运行与提案状态
  staged: { label: '待审暂存', tone: 'warn' },
  pending: { label: '待审', tone: 'warn' },
  accepted: { label: '已接受', tone: 'ok' },
  applied: { label: '已应用', tone: 'ok' },
  partial_applied: { label: '部分应用', tone: 'info' },
  discarded: { label: '已丢弃', tone: 'danger' },
  rolled_back: { label: '已回滚', tone: 'purple' },

  // 工具权限标注
  tool_readonly: { label: '只读工具', tone: 'info' },
  tool_write: { label: '受控写入', tone: 'warn' },
  tool_destructive: { label: '高危破坏性', tone: 'danger' },
  risk_low_auto: { label: '低风险 (low_auto)', tone: 'info' },
  risk_high_review: { label: '高风险人工审阅 (high_review)', tone: 'warn' },

  // 知识档案库状态与检索命中来源
  active: { label: '生效中', tone: 'ok' },
  draft: { label: '草稿', tone: 'warn' },
  deprecated: { label: '已过时', tone: 'purple' },
  archived: { label: '已归档', tone: 'neutral' },
  code_exact: { label: '编号直达', tone: 'ok' },
  hybrid: { label: '混合命中', tone: 'info' },
  semantic: { label: '语义命中', tone: 'purple' },
  lexical: { label: '词法命中', tone: 'neutral' },
  browse: { label: '目录浏览', tone: 'neutral' },
  pending_review: { label: '人工审核', tone: 'warn' },
  direct: { label: '直接写入', tone: 'info' },
  approved: { label: '已批准', tone: 'ok' },
  deleted: { label: '已移入回收站', tone: 'danger' },
  log: { label: '日志', tone: 'info' },
  note: { label: '备注', tone: 'neutral' },
  milestone: { label: '里程碑', tone: 'ok' },
  incident: { label: '事件', tone: 'warn' },
};

export interface StatusBadgeProps {
  status: string;
  customLabel?: string;
  title?: string;
}

export const StatusBadge: React.FC<StatusBadgeProps> = ({
  status,
  customLabel,
  title,
}) => {
  const key = status.toLowerCase();
  const meta = STATUS_MAP[key] ?? {
    label: customLabel || status,
    tone: 'neutral' as BadgeTone,
  };
  return (
    <span
      className={`vc-badge vc-badge--${meta.tone}`}
      title={title ?? status}
    >
      {customLabel ?? meta.label}
    </span>
  );
};
