const storageKey = 'vitacore.admin.apiKey'
export const accessOwner =
  typeof document !== 'undefined' && !!document.querySelector('meta[name="pavo-access"][content="owner"]')
export const local =
  !accessOwner &&
  typeof location !== 'undefined' &&
  ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname)
export function savedKey(): string {
  try {
    return (local && localStorage.getItem(storageKey)) || ''
  } catch {
    return ''
  }
}
let key = savedKey()
let generation = 0
export function credentials(value: string, remember?: boolean) {
  key = accessOwner ? '' : value.trim()
  generation++
  if (local && remember !== undefined) {
    try {
      if (key && remember) localStorage.setItem(storageKey, key)
      else localStorage.removeItem(storageKey)
    } catch {
      /* Storage may be disabled. Continue with the in-memory session. */
    }
  }
}
export class RequestError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
  }
}
export function explain(message: string, status = 0) {
  if (status === 401) return '请使用管理员密钥登录。'
  if (status === 403) return '没有管理权限，请检查登录凭据和访问地址。'
  if (/tombstone|blocked by/i.test(message)) return '内容与已遗忘的记录重复，未能写入。'
  if (/staged quotes|unavailable or tainted|unavailable or forgotten/.test(message))
    return '原始依据已更改或不再可用，请重新核对。'
  if (status === 409 || /changed since|revision|stale|version conflict/i.test(message))
    return '内容已更新，请刷新后重试。'
  if (status === 404) return '没有找到这项内容，可能已移除。'
  if (status === 413) return '提交内容过大，请分批操作。'
  if (/unavailable|timeout|deadline/i.test(message) || status >= 500) return '服务暂时不可用，请稍后重试。'
  if (
    /[\u4e00-\u9fff]/.test(message) &&
    !/[{}]|\b(?:sql|postgres|https?):/i.test(message) &&
    message.length < 240
  )
    return message
  return '请求未完成，请检查输入或刷新后重试。'
}
async function request(url: string, method: string, body?: unknown, headers?: Record<string, string>) {
  const session = generation
  let response: Response, raw: string
  try {
    response = await fetch(url, {
      method,
      cache: 'no-store',
      mode: 'same-origin',
      redirect: 'error',
      headers: {
        ...(key && { 'X-Admin-Api-Key': key }),
        ...(body !== undefined && { 'Content-Type': 'application/json' }),
        ...headers,
      },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(45000),
    })
    raw = await response.text()
  } catch {
    throw new RequestError(0, '连接中断，请检查网络或重新登录。提交过的操作请先刷新确认结果。')
  }
  if (session !== generation) throw new RequestError(401, '登录已切换。')
  let data
  try {
    data = raw ? JSON.parse(raw) : null
  } catch {
    if (response.ok) throw new RequestError(0, '未能读取服务响应，请检查访问地址。')
  }
  if (response.status === 502 && url === '/admin/api/dreams/review')
    throw new RequestError(502, '模型未完成审核，原有选择保持不变。')
  if (!response.ok)
    throw new RequestError(
      response.status,
      explain(String(data?.error || data?.message || raw), response.status),
    )
  if (method === 'PUT' || method === 'DELETE') window.dispatchEvent(new Event('vitachange'))
  return data
}
export function api<T = any>(path: string, method = 'GET', body?: unknown): Promise<T> {
  return request('/admin/api' + path, method, body)
}
const version = '2026-07-28'
let serial = 0
async function rpc(method: string, name: string, params: object) {
  const id = ++serial
  const data = await request(
    '/mcp',
    'POST',
    {
      jsonrpc: '2.0',
      id,
      method,
      params: {
        ...params,
        _meta: {
          'io.modelcontextprotocol/protocolVersion': version,
          'io.modelcontextprotocol/clientCapabilities': {},
          'io.modelcontextprotocol/clientInfo': { name: 'VitaCore', version: '1.0' },
        },
      },
    },
    {
      Accept: 'application/json, text/event-stream',
      'Mcp-Protocol-Version': version,
      'Mcp-Method': method,
      'Mcp-Name': name,
    },
  )
  const result = data?.result
  if (data?.id !== id || !result || result.isError) {
    throw new RequestError(400, explain(data?.error?.message || result?.content?.[0]?.text || ''))
  }
  return result
}
export async function mcp<T = any>(name: string, params: object = {}): Promise<T> {
  const res = await rpc('tools/call', name, { name, arguments: params })
  if (
    [
      'dream_decide',
      'kb_review_proposal',
      'mask_review_lesson',
      'reflect_synthesis',
      'propose_memory_edit',
      'record_insight',
      'memory_forget',
    ].includes(name)
  )
    window.dispatchEvent(new Event('vitachange'))
  return res.structuredContent ?? res.content?.map((v: { text?: string }) => v.text).join('\n')
}
export async function resource(uri: string): Promise<string> {
  const res = await rpc('resources/read', uri, { uri })
  return res.contents.map((v: { text?: string }) => v.text).join('\n')
}
