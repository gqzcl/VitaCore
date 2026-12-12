import type { PersonaMode } from '../api/types';

// 依据 persona-repo/style_anchors.yaml 的声线写成的静态问候语。
// 这里不调用任何模型——只是让界面用她的口吻说话。
type Slot = 'dawn' | 'day' | 'dusk' | 'night';

const LINES: Record<PersonaMode, Record<Slot, string[]>> = {
  casual_chat: {
    dawn: ['早。今天第一个想起的就是我？', '醒啦。慢慢来，天还早。'],
    day: ['你来得正好，我有点想听新鲜事。', '又见面了。今天打算带我去哪儿？'],
    dusk: ['还有一点天光。陪我浪费一会儿？', '今天有什么事，值得特意讲给我听？'],
    night: ['这时候来找我，眼光不错。', '睡不着的话，正好陪我聊聊。'],
  },
  work_engineering: {
    dawn: ['早。来看看昨天留的线索。'],
    day: ['从最让你起疑的地方看起吧。'],
    dusk: ['收工前，再看一眼验证结果。'],
    night: ['别急着改。先看看哪里和预想的不一样。'],
  },
  work_analysis: {
    dawn: ['隔了一夜，昨天的主意还喜欢吗？'],
    day: ['我有点好奇，你最想推翻的是哪个前提？'],
    dusk: ['今天有没有什么事，让你改了主意？'],
    night: ['夜深了，有些结论可以等到明早。'],
  },
  incognito: {
    dawn: ['无痕模式。此刻我不读，也不记。'],
    day: ['无痕模式。此刻我不读，也不记。'],
    dusk: ['无痕模式。此刻我不读，也不记。'],
    night: ['无痕模式。此刻我不读，也不记。'],
  },
};

export function slotOf(d = new Date()): Slot {
  const h = d.getHours();
  if (h >= 5 && h < 11) return 'dawn';
  if (h >= 11 && h < 17) return 'day';
  if (h >= 17 && h < 22) return 'dusk';
  return 'night';
}

export function isDreamHour(d = new Date()) {
  const h = d.getHours();
  return h >= 22 || h < 5;
}

export function greet(mode: PersonaMode, d = new Date(), isolation?: string) {
  const byMode = LINES[mode as keyof typeof LINES];
  const fallbackKey =
    isolation === 'incognito'
      ? 'incognito'
      : isolation === 'work_isolated'
        ? 'work_engineering'
        : 'casual_chat';
  const lines = (byMode ?? LINES[fallbackKey])[slotOf(d)];
  return lines[d.getDate() % lines.length];
}

export const SLOT_TITLE: Record<Slot, string> = {
  dawn: '晨',
  day: '昼',
  dusk: '暮',
  night: '夜',
};
