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

function query() {
  const snapshot = JSON.parse(one('SELECT data FROM pavo_snapshot WHERE id=1'))
  if (req.commit && req.commit !== snapshot.commit) return {snapshot, state:'mismatch'}
  const result = { snapshot, state: req.commit ? 'matched' : 'unchecked' }
  if (req.op === 'status') return result
  const limit = req.limit || 12
  const fields = 'n.name, n.qualified_name AS qualified, n.kind, n.file_path AS file, n.start_line AS line'
  const select = 'SELECT n.id, ' + fields + ' FROM nodes n WHERE '
  const where = req.op === 'search'
    ? 'instr(lower(n.qualified_name),lower(?)) > 0 OR instr(lower(n.name),lower(?)) > 0'
    : 'n.qualified_name=? OR n.name=?'
  const args = [req.symbol,req.symbol]
  // Keep exact non-Go candidates so a collision still reports ambiguity.
  const method = /^(?:\(\*?([^().:*]+)\)|([^().:*]+))\.([^().:*]+)$/.exec(req.symbol)
  let sql = select + '(' + where
  if (method) {
    const alias = (method[1] || method[2]) + '::' + method[3]
    sql += " OR (n.language='go' AND " + (req.op === 'search'
      ? 'instr(lower(n.qualified_name),lower(?))>0' : 'n.qualified_name=?') + ')'
    args.push(alias)
  }
  sql += ')'
  if (req.file) { sql += ' AND n.file_path=?'; args.push(req.file) }
  sql += ' ORDER BY (n.qualified_name=? OR n.name=?) DESC,n.file_path,n.start_line,n.id LIMIT ?'
  let rows = db.prepare(sql).all(...args,req.symbol,req.symbol,limit+1)
  // A single, exact target only. Never attach bodies for fuzzy hits or
  // ambiguous candidates, even when a small limit hides other matches.
  const target = rows.length === 1 ? rows[0] : null
  if (req.op !== 'search') {
    if (rows.length !== 1) {
      // Never combine multiple methods that happen to have the same name.
      result.state = rows.length ? 'ambiguous' : 'not_found'
    } else {
      const outgoing = req.op === 'callees'
      const from = outgoing ? 'source' : 'target'
      const to = outgoing ? 'target' : 'source'
      const edge = req.op === 'impact' ? "('calls','imports','references','instantiates','extends','implements')" : "('calls')"
      const depth = req.op === 'impact' ? 2 : 1
      rows = db.prepare(`WITH RECURSIVE walk(id,depth) AS (
        SELECT ?,0 UNION
        SELECT e.${to},w.depth+1 FROM walk w JOIN edges e ON e.${from}=w.id
        WHERE w.depth < ? AND e.kind IN ${edge}
      ) SELECT ${fields},min(w.depth) AS depth FROM walk w JOIN nodes n ON n.id=w.id
        WHERE n.id<>? GROUP BY n.id ORDER BY depth,n.file_path,n.start_line,n.id LIMIT ?`)
        .all(rows[0].id,depth,rows[0].id,limit+1)
    }
  }
  if (snapshot.with_context && !req.no_context && target && req.op !== 'search') {
    const lookup = db.prepare('SELECT data FROM pavo_definitions WHERE file=? AND line=? AND name=?')
    const definition = node => {
      const hit = lookup.get(node.file,node.line,node.name)
      return hit && JSON.parse(hit.data)
    }
    const primary = definition(target)
    if (primary) {
      result.definitions = [primary]
      // A thin wrapper often delegates the entire implementation. Do not
      // fan out over caller lists or recursively pull in more definitions.
      if (req.op === 'callees' && rows.length === 1 && !primary.truncated &&
          Buffer.byteLength(primary.body || '') <= 256) {
        const next = definition(rows[0])
        if (next) result.definitions.push(next)
      }
    }
  }
  result.truncated = rows.length > limit
  result.matches = rows.slice(0,limit).map(({id,...row}) => row)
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
