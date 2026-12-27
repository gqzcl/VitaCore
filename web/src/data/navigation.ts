import { Archive, Brain, CalendarDays, Fingerprint, History, LayoutDashboard, Moon, Signpost } from 'lucide-react';

export const ROOMS = [
  { id: 'core', n: '00', zh: '总览', icon: LayoutDashboard, desc: '记忆核心、星图和快速记录' },
  { id: 'recall', n: '01', zh: '记忆管理', icon: History, desc: '回忆检索、记忆流水、待审与反思' },
  { id: 'time', n: '02', zh: '时间线', icon: CalendarDays, desc: '按时间查看经历和事实变化' },
  { id: 'archive', n: '06', zh: '知识档案', icon: Archive, desc: '搜索、整理与维护共享档案' },
  { id: 'models', n: '07', zh: '心智模型', icon: Brain, desc: '查看模型与相关证据' },
  { id: 'dream', n: '03', zh: '梦境', icon: Moon, desc: '做梦日记与变更审阅' },
  { id: 'graveyard', n: '04', zh: '失败记录', icon: Signpost, desc: '墓园与死胡同预检' },
  { id: 'canon', n: '05', zh: '人格与工具', icon: Fingerprint, desc: '假面、人格编辑、MCP 工具和授权' },
] as const;

export type RoomId = typeof ROOMS[number]['id'];
