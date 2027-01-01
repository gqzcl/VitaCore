import { useState } from 'react'
import { GitFork, ArrowUpRight, ArrowDownRight } from 'lucide-react'
import { mcp } from './api'
import { Page, Panel, Toolbar, Button, Empty, State, Search, Tag, useLoad, when } from './ui'
import './Library.css'
type Query = { project: string; op: string; symbol?: string; file?: string; commit?: string; offset?: number }
type Result = {
  state: string
  snapshot: {
    commit: string
    ref: string
    engine: string
    built_at: string
    files: number
    nodes: number
    edges: number
  }
  next_offset?: number
  matches?: { name: string; qualified: string; file: string; line: number; kind: string }[]
}
const labels: Record<string, string> = {
  status: '索引状态',
  search: '符号搜索',
  callers: '谁调用它',
  callees: '它调用谁',
  impact: '影响范围',
}
export default function CodeGraph() {
  const [project, setProject] = useState('VitaCore'),
    [symbol, setSymbol] = useState(''),
    [query, run] = useState<Query>({ project: 'VitaCore', op: 'status' })
  const result = useLoad(() => mcp<Result>('code_graph', query), [query])
  const snap = result.data?.snapshot
  function search() {
    run({ project: project.trim(), op: symbol.trim() ? 'search' : 'status', symbol: symbol.trim() })
  }
  return (
    <Page title="代码图谱" description="查看已发布的静态索引，按符号追踪调用关系。查询沿用服务端项目权限。">
      <Toolbar>
        <input
          style={{ width: 160 }}
          aria-label="项目"
          value={project}
          onChange={(e) => setProject(e.target.value)}
        />
        <Search value={symbol} onChange={setSymbol} placeholder="输入函数或方法名" onSubmit={search} />
        <Button variant="primary" disabled={!project.trim()} onClick={search}>
          查询
        </Button>
        <Button
          disabled={!project.trim()}
          onClick={() => {
            setSymbol('')
            run({ project: project.trim(), op: 'status' })
          }}
        >
          刷新索引状态
        </Button>
      </Toolbar>
      {result.error ? (
        <Empty title="无法读取代码图谱">
          {result.error} 请检查项目名、索引发布状态和当前连接的图谱访问权限。
        </Empty>
      ) : (
        <State loading={result.loading}>
          {snap && (
            <Panel
              title={query.project}
              actions={
                <Tag>{result.data?.state === 'unchecked' ? '未核对当前提交' : result.data?.state}</Tag>
              }
            >
              <div className="inline">
                <GitFork />
                {snap.engine} · {snap.ref} · {when(snap.built_at)}
              </div>
              <code>{snap.commit}</code>
              <div className="shelf-grid">
                {[snap.files, snap.nodes, snap.edges].map((n, i) => (
                  <div className="panel" key={i}>
                    <span className="muted">{['文件', '符号节点', '关系边'][i]}</span>
                    <h2>{n?.toLocaleString()}</h2>
                  </div>
                ))}
              </div>
            </Panel>
          )}
          {query.op !== 'status' && (
            <Panel
              title={labels[query.op] + ' · ' + query.symbol}
              actions={
                query.op !== 'search' && (
                  <Button onClick={() => run({ project: query.project, op: 'search', symbol: query.symbol })}>
                    重新查找符号
                  </Button>
                )
              }
            >
              {!result.data?.matches?.length && <Empty title="此索引中没有匹配项" />}
              {result.data?.matches?.map((m, i) => {
                const trace = (op: string) =>
                  run({
                    op,
                    project: query.project,
                    commit: snap?.commit,
                    file: m.file,
                    symbol: m.qualified || m.name,
                  })
                return (
                  <div className="heading" key={i}>
                    <div>
                      <strong>{m.qualified || m.name}</strong>
                      <div className="muted small">
                        {m.kind} · {m.file}:{m.line}
                      </div>
                    </div>
                    <div className="inline">
                      <Button onClick={() => trace('callers')}>
                        <ArrowUpRight />
                        谁调用它
                      </Button>
                      <Button onClick={() => trace('callees')}>
                        <ArrowDownRight />
                        它调用谁
                      </Button>
                      <Button onClick={() => trace('impact')}>影响范围</Button>
                    </div>
                  </div>
                )
              })}
              {!!result.data?.next_offset && (
                <Button
                  onClick={() => run({ ...query, offset: result.data?.next_offset, commit: snap?.commit })}
                >
                  下一页
                </Button>
              )}
            </Panel>
          )}
        </State>
      )}
    </Page>
  )
}
