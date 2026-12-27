import { useState } from 'react'
import { act, openAsks, useApp } from './api'
import { Files } from './Result'
import type { Ask, Line } from './types'

export function Decisions({ line }: { line: Line }) {
  return <>{openAsks(line).map(a => <Decide key={a.id} line={line} ask={a} />)}</>
}

function Decide({ line, ask }: { line: Line; ask: Ask }) {
  const { say } = useApp()
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const pick = async (choice: string) => {
    setBusy(true)
    try { await act(line.id, 'answer', { ask: ask.id, choice, note }) } catch (e) { say((e as Error).message) }
    setBusy(false)
  }
  return (
    <section className="decide" aria-label="Your decision">
      <p>{ask.text}</p>
      {ask.detail && <pre className={ask.kind === 'permission' ? 'code' : ''}>{ask.detail}</pre>}
      {ask.kind === 'version' && line.runs.filter(r => r.repo && r.step === ask.step && !line.runs.some(x => x.queued > r.queued && x.agent === r.agent && x.step === r.step)).map(r => <details key={r.id}><summary>Look at {r.agentName}’s version</summary><Files line={line} run={r.id} /></details>)}
      {ask.note && <textarea rows={2} aria-label="Your note" placeholder="Add a note (optional)" value={note} onChange={e => setNote(e.target.value)} />}
      <div className="row">{ask.options.map((o, i) => <button key={o.id} disabled={busy} className={i ? 'ghost' : 'solid'} onClick={() => pick(o.id)}>{o.label}</button>)}</div>
    </section>
  )
}
