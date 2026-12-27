import { useEffect, useMemo, useRef, useState } from 'react';
import type { RoomId } from '../App';
import { parseKBQuery } from '../lib/kbQueryParser';

import { ROOMS as ROOM_ENTRIES } from '../data/navigation';

interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  onGoRoom: (r: RoomId) => void;
  onJumpArchive: (intent: { code?: string; query?: string }) => void;
}

export function CommandPalette({ open, onClose, onGoRoom, onJumpArchive }: CommandPaletteProps) {
  const [input, setInput] = useState('');
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    setInput('');
    const t = setTimeout(() => inputRef.current?.focus(), 20);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => {
      clearTimeout(t);
      window.removeEventListener('keydown', onKey);
    };
  }, [open, onClose]);

  const parsed = useMemo(() => parseKBQuery(input), [input]);
  const matchingRooms = useMemo(() => {
    const q = input.trim().toLowerCase();
    if (!q) return ROOM_ENTRIES;
    return ROOM_ENTRIES.filter((r) => `${r.n} ${r.zh} ${r.id} ${r.desc}`.toLowerCase().includes(q));
  }, [input]);

  if (!open) return null;

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!input.trim()) return;
    if (parsed.code) {
      onJumpArchive({ code: parsed.code });
    } else {
      onJumpArchive({ query: input.trim() });
    }
    onClose();
  };

  return (
    <div className="modal-backdrop palette-backdrop" role="presentation" onClick={onClose}>
      <div
        className="palette-card"
        role="dialog"
        aria-modal="true"
        aria-label="全局指令与档案速达"
        onClick={(e) => e.stopPropagation()}
      >
        <form onSubmit={submit} className="palette-form">
          <span className="mono palette-ico">⌘K</span>
          <input
            ref={inputRef}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder="输入档案编号 (TECH-0001)、检索式 (cat:tech tag:pg18 索引) 或切换页面…"
          />
          <button type="submit" className="btn-ink" disabled={!input.trim()}>
            {parsed.code ? `直达 ${parsed.code}` : '在档案库检索'}
          </button>
        </form>

        {parsed.errors.length > 0 && (
          <div className="palette-warn">{parsed.errors.join(' ')}</div>
        )}

        <div className="palette-section">
          <div className="eyebrow">前往房间</div>
          <div className="palette-list">
            {matchingRooms.map((r) => (
              <button
                type="button"
                key={r.id}
                className="palette-item"
                onClick={() => {
                  onGoRoom(r.id);
                  onClose();
                }}
              >
                <span className="mono">{r.n}</span>
                <b>{r.zh}</b>
                <small>{r.desc}</small>
              </button>
            ))}
          </div>
        </div>

        <div className="palette-foot">
          <span>支持语法：<code>cat:tech</code> · <code>status:active</code> · <code>tag:pg18</code> · <code>attr:env=prod</code> · <code>mode:semantic</code></span>
          <span>ESC 关闭</span>
        </div>
      </div>
    </div>
  );
}
