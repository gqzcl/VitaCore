import React, { useEffect, useId, useRef } from 'react';

export interface ConfirmDialogProps {
  open: boolean;
  title: string;
  actionLabel: string;
  impactItems: string[];
  danger?: boolean;
  busy?: boolean;
  warningText?: string;
  onConfirm: () => void;
  onCancel: () => void;
}

export const ConfirmDialog: React.FC<ConfirmDialogProps> = ({
  open,
  title,
  actionLabel,
  impactItems,
  danger = false,
  busy = false,
  warningText,
  onConfirm,
  onCancel,
}) => {
  const titleId = useId();
  const descId = useId();
  const cancelBtnRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    cancelBtnRef.current?.focus();

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) {
        e.preventDefault();
        onCancel();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, busy, onCancel]);

  if (!open) return null;

  return (
    <div
      className="vc-modal-backdrop"
      role="presentation"
      onClick={(e) => {
        if (e.target === e.currentTarget && !busy) {
          onCancel();
        }
      }}
    >
      <div
        className="vc-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={descId}
      >
        <div className="vc-modal__header">
          <h3 id={titleId} className="vc-modal__title">
            {title}
          </h3>
        </div>
        <div id={descId} className="vc-modal__body">
          {warningText && (
            <div className={danger ? 'vc-alert vc-alert--danger' : 'vc-alert vc-alert--warn'}>
              {warningText}
            </div>
          )}
          <p className="vc-muted">请核对本次敏感操作的具体影响范围后再确认执行：</p>
          <ul className="vc-impact-list">
            {impactItems.map((item, idx) => (
              <li key={idx}>{item}</li>
            ))}
          </ul>
        </div>
        <div className="vc-modal__footer">
          <button
            ref={cancelBtnRef}
            type="button"
            className="vc-btn vc-btn--secondary"
            onClick={onCancel}
            disabled={busy}
          >
            取消 (Esc)
          </button>
          <button
            type="button"
            className={`vc-btn ${danger ? 'vc-btn--danger' : 'vc-btn--primary'}`}
            onClick={onConfirm}
            disabled={busy}
          >
            {busy ? '执行中…' : actionLabel}
          </button>
        </div>
      </div>
    </div>
  );
};
