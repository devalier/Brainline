import { useEffect, useState } from 'react'
import { call, runCost, span, time, useNow } from './api'
import type { File, Line, Run, RunDetail } from './types'

export function RunView({ line, run }: { line: Line; run: Run }) {
  const [d, set] = useState<RunDetail | null>(null)
  const live = run.status === 'working'
  const now = useNow(live)
  useEffect(() => {
    let on = true
    call<RunDetail>('GET', `/lines/${line.id}/runs/${run.id}`).then(v => on && set(v), () => {})
    return () => { on = false }
  }, [line.id, run.id, run.actions, run.reasoning, run.status, run.ended])
  const items = d?.events.filter(e => e.type !== 'run.prompt') ?? []
  const actions = items.filter(e => e.type === 'run.action' || e.type === 'run.notice')
  const thoughts = items.filter(e => e.type === 'run.reasoning')
  const label = { full: 'Full reasoning', summary: 'Summary of its reasoning', '': 'This agent did not share its reasoning' }[run.reasoning] ?? ''
  return (
    <div className="run">
      <ul className="rows">
        <li><span>{run.agentName}</span><b>{status(run)}</b></li>
        <li><span>Time</span><span>{run.started ? span((run.ended || now) - run.started) : 'Not started'}</span></li>
        <li><span>Cost</span><span>{runCost(run)}</span></li>
        {run.in + run.out > 0 && <li><span>Read and wrote</span><span>{run.in.toLocaleString()} and {run.out.toLocaleString()} tokens</span></li>}
        {run.planUse && <li><span>Your plan</span><span>{run.planUse}</span></li>}
      </ul>
      {run.error && <p className="warn">{d?.run.error ?? run.error}</p>}
      {run.problems.length > 0 && <><h3>Problems found</h3><ul className="points">{run.problems.map((p, i) => <li key={i}>{p}</li>)}</ul></>}
      {d?.run.output && <><h3>Result</h3><pre>{d.run.output.replace(/```(?:json)?\s*\{\s*"verdict"[\s\S]*?```\s*$/, '').trim() || status(run)}</pre></>}
      {run.repo && run.ended > 0 && <Files line={line} run={run.id} />}
      {actions.length > 0 && <><h3>What it did</h3><ul className="acts">{actions.map(e => <li key={e.seq} className={e.type === 'run.notice' ? 'warn' : ''}><time>{time(e.ts)}</time><span>{e.data.text}</span></li>)}</ul></>}
      {run.status !== 'queued' && run.agent && <><h3>Reasoning</h3><p>{label}</p>{thoughts.map(e => <pre key={e.seq}>{e.data.text}</pre>)}</>}
      {d?.events.filter(e => e.type === 'run.prompt').map(e => <details key={e.seq}><summary>What it was told</summary><pre>{e.data.text}</pre></details>)}
    </div>
  )
}

export const status = (r: Run) => (r.verdict === 'pass' ? 'Passed' : r.verdict === 'fail' ? 'Found problems' : { queued: 'Waiting for a free place', working: 'Working', done: 'Finished', failed: 'Failed', stopped: 'Stopped' }[r.status] ?? r.status)

const picture = /\.(png|jpe?g|gif|webp|svg|avif)$/i
export function Files({ line, run = '' }: { line: Line; run?: string }) {
  const [files, set] = useState<File[]>([])
  const [open, setOpen] = useState('')
  const [diff, setDiff] = useState('')
  const done = line.runs.filter(r => r.ended).length
  useEffect(() => { if (line.work.path) call<File[]>('GET', `/lines/${line.id}/files?run=${run}`).then(set, () => {}) }, [line.id, line.work.path, done, line.chosen, line.status, run])
  useEffect(() => {
    setDiff('')
    if (open) call<{ text: string }>('GET', `/lines/${line.id}/diff?run=${run}&file=${encodeURIComponent(open)}`).then(v => setDiff(v.text), e => setDiff(e.message))
  }, [open, line.id, done])
  if (!files.length) return null
  const link = (f: string) => `/api/lines/${line.id}/file?run=${run}&file=${encodeURIComponent(f)}&v=${done}`
  const pics = files.filter(f => picture.test(f.name) && f.status !== 'deleted')
  return (
    <>
      <h3>{files.length === 1 ? 'One file changed' : `${files.length} files changed`}</h3>
      {pics.length > 0 && <div className="pics">{pics.slice(0, 12).map(f => <a key={f.name} href={link(f.name)} target="_blank" rel="noreferrer"><img src={link(f.name)} alt={f.name} /><span>{f.name}</span></a>)}</div>}
      <ul className="files">{files.map(f => (
        <li key={f.name}>
          <button aria-expanded={open === f.name} onClick={() => setOpen(open === f.name ? '' : f.name)}><span>{f.name}</span><small>{f.status}</small></button>
          {open === f.name && <>{f.status !== 'deleted' && <a href={link(f.name)} target="_blank" rel="noreferrer">Open the file</a>}<pre className="code diff">{diff.split('\n').filter(x => !/^(diff --git|index |--- |\+\+\+ |new file|deleted file)/.test(x)).map((x, i) => <span key={i} className={x[0] === '+' ? 'plus' : x[0] === '-' ? 'minus' : ''}>{x + '\n'}</span>)}</pre></>}
        </li>))}
      </ul>
      <p className="small">Work folder: <span className="path">{line.runs.find(r => r.id === run)?.repo || line.work.path}</span>{!run && line.work.kind === 'project' && <>, on branch <span className="path">{line.work.branch}</span></>}</p>
    </>
  )
}
