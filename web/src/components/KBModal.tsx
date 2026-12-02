import React, { useEffect, useId, useRef } from 'react';

interface KBModalProps {
  title: string;
  className?: string;
  busy?: boolean;
  onClose: () => void;
  children: React.ReactNode;
}

export function KBModal({ title, className = '', busy, onClose, children }: KBModalProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    const trigger = document.activeElement;
    dialog.showModal();
    dialog.querySelector<HTMLElement>('[data-kb-initial-focus]')?.focus();
    return () => {
      dialog.close();
      if (trigger instanceof HTMLElement && trigger.isConnected) trigger.focus();
    };
  }, []);

  return (
    <dialog
      ref={ref}
      className={`vc-modal vc-kb-modal ${className}`}
      aria-labelledby={titleId}
      onCancel={(event) => {
        event.preventDefault();
        if (!busy) onClose();
      }}
    >
      <div className="vc-modal__header vc-card__head">
        <h3 className="vc-modal__title" id={titleId}>{title}</h3>
        <button type="button" className="vc-btn vc-btn--ghost vc-btn--sm" onClick={onClose} disabled={busy}>
          关闭 <kbd>Esc</kbd>
        </button>
      </div>
      {children}
    </dialog>
  );
}
