// Executed via node -e. Only the offline builder can send a seal request.
// The published file is self-contained and never opened for writing.
const { DatabaseSync } = require('node:sqlite')
const fs = require('node:fs')
const req = JSON.parse(fs.readFileSync(0, 'utf8'))
const db = new DatabaseSync(process.argv[1], { readOnly: !req.seal })
db.exec('PRAGMA trusted_schema=OFF')
const one = sql => Object.values(db.prepare(sql).get())[0]

function seal() {
  const metadata = Object.fromEntries(db.prepare('SELECT key,value FROM project_metadata').all().map(r => [r.key,r.value]))
  if (metadata.index_state !== 'complete' || metadata.indexed_with_version !== req.seal.engine)
    throw Error('incomplete or unexpected SpannerCG version')
  const files = db.prepare('SELECT path,content_hash,errors FROM files').all()
  if (!files.length || files.length !== Object.keys(req.hashes).length)
    throw Error('index file count differs from commit (indexed ' + files.length + ', selected ' + Object.keys(req.hashes).length + ')')
  for (const f of files) {
    if (f.content_hash !== req.hashes[f.path] || (f.errors && f.errors !== '[]'))
      throw Error('unverified file: ' + f.path)
  }
  const snapshot = { ...req.seal, files: files.length, nodes: one('SELECT count(*) FROM nodes'), edges: one('SELECT count(*) FROM edges') }
  if (req.requireSCIP) {
    snapshot.scip_files = one("SELECT count(*) FROM files WHERE language='go' AND scip_doc_hash IS NOT NULL")
    if (!snapshot.scip_files) throw Error('no Go documents covered by SCIP')
    // SCIP can classify passing a callback as calling it. Retain only edge
    // IDs with a matching Go CallExpr, never the AST or the underlying text.
    db.exec('CREATE TABLE pavo_go_calls (id INTEGER PRIMARY KEY)')
    db.exec('CREATE TEMP TABLE sites (file TEXT,line INTEGER,name TEXT,PRIMARY KEY(file,line,name)) WITHOUT ROWID')
    const insert = db.prepare('INSERT OR IGNORE INTO sites VALUES (?,?,?)')
    db.exec('BEGIN')
    for (const s of req.sites || []) insert.run(s.file,s.line,s.name)
    db.exec(`INSERT INTO pavo_go_calls
      SELECT e.id FROM edges e JOIN nodes a ON a.id=e.source JOIN nodes b ON b.id=e.target
      JOIN sites s ON s.file=a.file_path AND s.line=e.line AND s.name=b.name
      WHERE e.kind='calls' AND e.provenance='scip' AND a.language='go' AND b.language='go'`)
    db.exec('COMMIT')
    snapshot.go_direct = true
  }
  if (snapshot.with_context) {
    db.exec('CREATE TABLE pavo_definitions (file TEXT, line INTEGER, name TEXT, data TEXT NOT NULL, PRIMARY KEY(file,line,name)) WITHOUT ROWID')
    const put = db.prepare('INSERT INTO pavo_definitions VALUES (?,?,?,?)')
    db.exec('BEGIN')
    for (const {name,...def} of req.definitions || []) {
      put.run(def.file,def.line,name,JSON.stringify(def))
    }
    db.exec('COMMIT')
  }
  if (!snapshot.nodes) throw Error('empty graph')
  // Drain WAL before moving only the main database file.
  if (one('PRAGMA journal_mode=DELETE') !== 'delete') throw Error('cannot seal WAL')
  db.exec('CREATE TABLE IF NOT EXISTS pavo_snapshot (id INTEGER PRIMARY KEY, data TEXT NOT NULL)')
  db.prepare('INSERT OR REPLACE INTO pavo_snapshot VALUES (1,?)').run(JSON.stringify(snapshot))
  if (one('PRAGMA quick_check') !== 'ok') throw Error('integrity check failed')
  return { snapshot, state: 'published' }
}

const fields = 'n.id, n.name, n.qualified_name AS qualified, n.kind, n.file_path AS file, n.start_line AS line'
const order = 'file, line, id'
const calls = req.op === 'callers' || req.op === 'callees'
const limit = req.limit || (calls ? 50 : 12)
const offset = req.offset || 0
const visible = req.exclude_tests || req.dirs?.length ? ' AND visible(n.file_path)' : ''

// All dynamic SQL fragments are chosen here. Repository and user strings are
// bound parameters. Resolve the root independently of pagination and budget.
function candidates() {
  const filter = req.file ? ' AND n.file_path=?' : ''
  const args = req.file ? [req.file] : []
  const base = ' FROM nodes n WHERE 1' + visible + filter
  if (req.op === 'resolve') {
    return {sql:`SELECT ${fields}, n.end_line-n.start_line AS span${base} AND n.kind!='file' AND n.start_line<=? AND n.end_line>=?`,
      args:[...args,req.line,req.line],sort:'span ASC, '+order}
  }
  if (req.op === 'explore') {
    // Rank code keywords locally, without embedding source or running an LLM.
    const stop = new Set(['the','for','does','how','what','where','which','from','and','are','with'])
    const words = req.symbol.toLowerCase().match(/[\p{L}\p{N}]+/gu) || []
    const terms = [...new Set(words.filter(w => w.length >= 2 && !stop.has(w)))].slice(0,12)
    db.function('relevance', { deterministic:true }, (name,qualified,path) => {
      const key = name.toLowerCase(), full = qualified.toLowerCase(), file = path.toLowerCase()
      let score = 0
      for (const word of terms) {
        if (key === word) score += 10
        else if (key.includes(word)) score += 6
        else if (full.includes(word)) score += 3
        else if (file.includes(word)) score++
      }
      return score
    })
    return {sql:`SELECT ${fields}, relevance(n.name,n.qualified_name,n.file_path) AS score${base} AND score>0`,
      args, sort:'score DESC, ' + order}
  }
  const search = req.op === 'search'
  const match = col => search ? 'instr(lower(' + col + '),lower(?))>0' : col + '=?'
  let where = match('n.qualified_name') + ' OR ' + match('n.name')
  args.push(req.symbol, req.symbol)
  const method = /^(?:\(\*?([^().:*]+)\)|([^().:*]+))\.([^().:*]+)$/.exec(req.symbol)
  if (method) {
    where += " OR (n.language='go' AND " + match('n.qualified_name') + ')'
    args.push((method[1] || method[2]) + '::' + method[3])
  }
  return {sql:`SELECT ${fields}${base} AND (${where})`, args,
    sort:search ? '(qualified=? OR name=?) DESC, ' + order : order,
    sortArgs:search ? [req.symbol, req.symbol] : []}
}

function related(root) {
  const [from,to] = req.op === 'callees' ? ['source','target'] : ['target','source']
  const impact = req.op === 'impact'
  const kinds = impact ? "('calls','imports','references','instantiates','extends','implements')" : "('calls')"
  // UNION bounds cycles to one visit per node per depth. Expand a parent
  // only at its shortest distance, preserving both edges of a diamond.
  const direct = req.go_direct ? ' AND e.id IN (SELECT id FROM pavo_go_calls)' : ''
  const walk = `WITH RECURSIVE walk(id,d) AS (
    SELECT ?,0 UNION
    SELECT n.id,w.d+1 FROM walk w JOIN edges e ON e.${from}=w.id
      JOIN nodes n ON n.id=e.${to}
    WHERE w.d < ? AND e.kind IN ${kinds}${visible}${direct}
  )`
  if (impact) return {
    sql:`${walk} SELECT ${fields},min(w.d) AS depth FROM walk w JOIN nodes n ON n.id=w.id
         WHERE n.id<>? GROUP BY n.id`, args:[root.id,2,root.id], sort:'depth, ' + order
  }
  return {
    sql:`${walk}, parents AS (SELECT id,min(d) AS d FROM walk GROUP BY id)
      SELECT ${fields},w.d+1 AS depth,p.id AS parent,
        p.qualified_name AS parentName,p.file_path AS parentFile,p.start_line AS parentLine
      FROM parents w JOIN nodes p ON p.id=w.id JOIN edges e ON e.${from}=w.id
        JOIN nodes n ON n.id=e.${to}
      WHERE e.kind='calls'${visible}${direct} GROUP BY p.id,n.id`,
    args:[root.id,(req.depth || 1)-1], sort:'depth, ' + order + ', parent'
  }
}

function page({sql,args,sort,sortArgs=[]}, result) {
  const rows = db.prepare(`SELECT *,count(*) OVER () AS total FROM (${sql})
    ORDER BY ${sort} LIMIT ? OFFSET ?`).all(...args,...sortArgs,limit,offset)
  result.total = rows[0]?.total ?? (offset ? db.prepare('SELECT count(*) AS c FROM ('+sql+')').get(...args).c : 0)
  return rows.map(({id,total,score,parent,parentName,parentFile,parentLine,...row}) => {
    if (parent && row.depth > 1)
      row.via = {symbol:parentName,file:parentFile,line:parentLine}
    return row
  })
}

function definitions(target, rows, total) {
  const lookup = db.prepare('SELECT data FROM pavo_definitions WHERE file=? AND line=? AND name=?')
  const definition = node => {
    const hit = lookup.get(node.file,node.line,node.name)
    return hit && JSON.parse(hit.data)
  }
  const primary = definition(target)
  if (!primary) return []
  const defs = [primary]
  if (req.op === 'callees' && total === 1 && rows.length && !primary.truncated &&
      Buffer.byteLength(primary.body || '') <= 256) {
    const next = definition(rows[0])
    if (next && (next.file !== primary.file || next.line !== primary.line)) defs.push(next)
  }
  return defs
}

function query() {
  const snapshot = JSON.parse(one('SELECT data FROM pavo_snapshot WHERE id=1'))
  if (req.commit && req.commit !== snapshot.commit) return {snapshot, state:'mismatch'}
  const result = {snapshot, state:req.commit ? 'matched' : 'unchecked'}
  if (req.op === 'status') return result
  if (req.go_direct && !snapshot.go_direct) return {snapshot,state:'requires_scip'}
  if (visible) db.function('visible', {deterministic:true}, path => {
    if (req.dirs?.length && !req.dirs.some(dir => path.startsWith(dir+'/'))) return 0
    const test = /(^|\/)(__tests__|tests?)\/|(^|\/)test_[^/]+\.py$|(_test|\.test|\.spec)\.[^/]+$|Test\.java$/.test(path)
    return req.exclude_tests && test ? 0 : 1
  })

  let plan = candidates(), target
  if (calls || req.op === 'impact') {
    const roots = db.prepare(plan.sql + ' LIMIT 2').all(...plan.args)
    if (roots.length === 1) {
      target = roots[0]
      plan = related(target)
    } else {
      result.state = roots.length ? 'ambiguous' : 'not_found'
    }
  }
  const rows = page(plan,result)
  // Keep complete evidence items, never partial names or broken code. Prioritize
  // relationships over snippets, and don't repeat snippets on following pages.
  let remaining = (req.budget_bytes || 16384) - 4 // two JSON arrays
  const size = item => Buffer.byteLength(JSON.stringify(item))
  result.matches = []
  for (const row of rows) {
    const bytes = size(row) + (result.matches.length ? 1 : 0)
    if (bytes > remaining) {
      if (!result.matches.length) result.required_bytes = bytes + 4
      break
    }
    remaining -= bytes
    result.matches.push(row)
  }
  const next = offset + result.matches.length
  if (next < result.total) {
    result.truncated = true
    if (next > offset) result.next_offset = next
  }
  if (snapshot.with_context && !req.no_context && !offset && target) {
    result.definitions = []
    for (const def of definitions(target,rows,result.total)) {
      const bytes = size(def) + (result.definitions.length ? 1 : 0)
      if (bytes > remaining) { result.context_omitted = true; break }
      remaining -= bytes
      result.definitions.push(def)
    }
  }
  if (target && !result.definitions?.length) {
    result.target = {symbol:target.qualified,file:target.file,line:target.line}
  }
  return result
}

try {
  const result = req.seal ? seal() : query()
  db.close()
  process.stdout.write(JSON.stringify(result))
} catch (error) {
  console.error(error.message)
  process.exitCode = 1
}
