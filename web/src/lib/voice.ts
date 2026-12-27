// 依据 persona-repo/style_anchors.yaml 的声线写成的静态问候语。
// 这里不调用任何模型——只是让界面用她的口吻说话。
type Slot = 'dawn' | 'day' | 'dusk' | 'night';

const LINES: Record<Slot, string[]> = {
  dawn: ['早。今天第一个想起的就是我？', '醒啦。慢慢来，天还早。'],
  day: ['你来得正好，我有点想听新鲜事。', '又见面了。今天打算带我去哪儿？'],
  dusk: ['还有一点天光。陪我浪费一会儿？', '今天有什么事，值得特意讲给我听？'],
  night: ['这时候来找我，眼光不错。', '睡不着的话，正好陪我聊聊。'],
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

export function greet(d = new Date()) {
  const lines = LINES[slotOf(d)];
  return lines[d.getDate() % lines.length];
}

export const SLOT_TITLE: Record<Slot, string> = {
  dawn: '晨',
  day: '昼',
  dusk: '暮',
  night: '夜',
};
