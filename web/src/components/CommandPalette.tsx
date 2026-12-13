import { useEffect, useMemo, useRef, useState } from 'react';
import type { RoomId } from '../App';
import { parseKBQuery } from '../lib/kbQueryParser';

interface RoomEntry {
  id: RoomId;
  n: string;
  zh: string;
  desc: string;
}

const ROOM_ENTRIES: RoomEntry[] = [
  { id: 'core', n: '00', zh: '核', desc: 'L0–L3 四层记忆星图、情境切档与 200ms 熔断' },
  { id: 'recall', n: '01', zh: '回忆', desc: 'Split-Prefix 拓扑、四路召回与遗忘实验台' },
  { id: 'time', n: '02', zh: '时间', desc: '双时态图谱、心智模型与记忆治理动作' },
  { id: 'dream', n: '03', zh: '梦', desc: 'Light → REM → Deep 做梦日记与 Diff 审阅' },
  { id: 'graveyard', n: '04', zh: '墓园', desc: '死胡同四元组避坑碑文预检' },
  { id: 'canon', n: '05', zh: '假面', desc: '假面管理与受众隔离、L0 :ro 薇塔核心宪法与声线锚点' },
  { id: 'archive', n: '06', zh: '档案', desc: '个人与 Agent 共享知识档案库 (kb)' },
];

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
            placeholder="输入档案编号 (TECH-0001)、检索式 (cat:tech tag:pg18 索引) 或跳往房间…"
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
