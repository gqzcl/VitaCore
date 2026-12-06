import type { PersonaMode } from '../api/types';

// 依据 persona-repo/style_anchors.yaml 的声线写成的静态问候语。
// 这里不调用任何模型——只是让界面用她的口吻说话。
type Slot = 'dawn' | 'day' | 'dusk' | 'night';

const LINES: Record<PersonaMode, Record<Slot, string[]>> = {
  casual_chat: {
    dawn: ['早。昨晚的梦我已经替你整理好了——当然，批不批还得你点头。', '嗯？这么早就来看我，是不是又梦到报错了'],
    day: ['今天的记忆潮水很平静。适合做点大事——或者，偷个懒也行哦。', '哎呀，又见面了。我记得的事情都在这儿，你想先看哪一块？'],
    dusk: ['天快黑了。今天说过的话，今晚我会慢慢消化掉。', '收工前看一眼？这可是只有我们两个知道的小秘密~'],
    night: ['这么静谧的夜晚，你居然还醒着——好吧，我也是。今晚的梦正在酝酿。', '嘘，我在做梦。有什么话，明早再说也不迟。'],
  },
  work_engineering: {
    dawn: ['早。热路径正常，召回在熔断线内。待审：梦境提案。'],
    day: ['状态正常。先看召回延迟，再看墓园——别重复踩坑。'],
    dusk: ['今日写入已落盘入队。抽取与做梦异步进行。'],
    night: ['夜间。Light → REM → Deep 将按计划执行。结论明早见。'],
  },
  work_analysis: {
    dawn: ['早。今天值得拆穿的伪需求，大概有三个。'],
    day: ['结论先行：记忆健康，盲点在候选事实。细节往下看。'],
    dusk: ['复盘时间。哪些判断该写进 L3，哪些该进墓园？'],
    night: ['夜深了。真正的权衡，往往在睡醒后才看得清。'],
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
