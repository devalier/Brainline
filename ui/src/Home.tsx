import { useMemo, useState } from 'react'
import { active, act, call, money, openAsks, phase, useApp } from './api'
import { Decisions } from './Decide'
import { Files, RunView } from './Result'
import { lanes, Track, useWidth } from './Track'
import type { Kind, Line } from './types'

function guess(text: string, kinds: Kind[]) {
  let best = '', score = 0
  for (const k of kinds) for (const w of k.words) {
    const hit = w && new RegExp(`(^|[^a-z])${w.toLowerCase().replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}s?($|[^a-z])`).test(text.toLowerCase())
    if (hit && w.length > score) [best, score] = [k.id, w.length]
  }
  return best
}

export function Home({ picked, pick }: { picked: string; pick: (id: string) => void }) {
  const { state, go, say } = useApp()
  const [goal, setGoal] = useState('')
  const [kind, setKind] = useState('')
  const [filter, setFilter] = useState('')
  const [old, setOld] = useState(false)
  const kinds = state.config.kinds
  const auto = useMemo(() => guess(goal, kinds), [goal, kinds])
  const chosen = kind || auto || kinds[0].id
  const lines = state.lines.filter(l => l.archived === old && (!filter || (filter === 'needs' ? openAsks(l).length > 0 : l.spec.kindId === filter)))
  const needs = state.lines.filter(l => !l.archived && openAsks(l).length)
  const used = [...new Set(state.lines.filter(l => !l.archived).map(l => l.spec.kindId))]
  const line = state.lines.find(l => l.id === picked)
  const create = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!goal.trim()) return
    try { go('line/' + (await call<{ id: string }>('POST', '/lines', { objective: goal, kind: chosen, folder: "" })).id) } catch (x) { say((x as Error).message) }
  }
  return (
    <div className="page">
      <div className="left">
        <form className="new" onSubmit={create}>
          <input autoFocus aria-label="New objective" placeholder="What do you want to achieve?" value={goal} onChange={e => setGoal(e.target.value)} />
          <select aria-label="Kind of work" value={chosen} onChange={e => setKind(e.target.value)}>{kinds.map(k => <option key={k.id} value={k.id}>{k.name}</option>)}</select>
          <button className="solid" disabled={!goal.trim()}>Set up</button>
        </form>
        {state.lines.length > 0 && (
          <div className="bar">
            <button aria-pressed={!filter} onClick={() => setFilter('')}>All</button>
            {kinds.filter(k => used.includes(k.id)).map(k => <button key={k.id} aria-pressed={filter === k.id} className={'k c-' + k.color} onClick={() => setFilter(k.id)}>{k.name}</button>)}
            <button aria-pressed={old} onClick={() => setOld(!old)}>Archive</button>
            <button className="needs" onClick={() => { if (needs.length) { const i = needs.findIndex(l => l.id === picked); setOld(false); setFilter(''); pick(needs[(i + 1) % needs.length].id) } }}>{needs.length ? `${needs.length} need${needs.length > 1 ? '' : 's'} you` : 'Nothing needs you'}</button>
          </div>)}
        <main className="lines">
          {lines.map(l => <Row key={l.id} line={l} on={l.id === picked} pick={() => pick(l.id)} />)}
          {!lines.length && <p className="empty">{old ? 'Nothing in the archive.' : state.lines.length ? 'No lines here.' : 'Type an objective above. Brainline plans the steps, and you can change everything before it starts.'}</p>}
        </main>
        <Crew />
      </div>
      <aside className={line ? 'c-' + line.spec.color : ''} aria-label="Selected line">{line ? <Side line={line} /> : <p>Choose a line to see its result and what it needs.</p>}</aside>
    </div>
  )
}

function Crew() {
  const { state, go } = useApp()
  return (
    <div className="crew" role="group" aria-label="Agents">
      {state.config.agents.filter(a => a.enabled).map(a => {
        const runs = state.lines.flatMap(l => l.runs.filter(r => r.agent === a.id && !r.ended).map(r => ({ r, l })))
        const asking = runs.some(x => openAsks(x.l).some(q => q.kind === 'permission' && q.step === x.r.step)), n = runs.filter(x => x.r.status === 'working').length
        const st = state.status[a.id]
        return <button key={a.id} onClick={() => go('agent/' + a.id)}><b>{a.name}</b>{asking ? 'Asking you' : n ? (n > 1 ? `Working on ${n}` : 'Working') : runs.length ? 'Waiting' : st?.ready ? 'Ready' : (st?.text ?? 'Checking')}</button>
      })}
      <button onClick={() => go('connect')}><b>Connect an agent</b>App, API or local</button>
    </div>
  )
}

function Row({ line, on, pick }: { line: Line; on: boolean; pick: () => void }) {
  const { go } = useApp()
  const [ref, w] = useWidth<HTMLDivElement>()
  const steps = active(line.spec), n = steps.length
  const all = steps.map(s => (s.type === 'you' ? 1 : lanes(line, s).length)), most = Math.max(1, ...all)
  const pitch = 40, top = 58, height = top + (most - 1) * pitch + 24
  const unit = w / (n - (steps.at(-1)?.type === 'you' ? 0.15 : 0))
  const edges = [...steps.map((_, i) => 4 + i * unit), w - 6]
  const { state } = useApp()
  const name = (id: string) => state.config.agents.find(a => a.id === id)?.name ?? line.runs.find(r => r.agent === id)?.agentName ?? ''
  const ask = openAsks(line)[0]
  return (
    <section className={`obj c-${line.spec.color} ${on ? 'on' : ''}`} onClick={pick} onDoubleClick={() => go('line/' + line.id)}>
      <button className="title" onClick={pick}><span>{line.spec.objective}</span><small>{line.spec.kindName}, {phase(line)}</small></button>
      <div className="strip" ref={ref} style={{ height }}>
        {w > 0 && <Track line={line} steps={steps} edges={edges} top={top} pitch={pitch} height={height} tall={13} />}
        {w > 0 && steps.map((s, i) => <span key={s.id} className="lab" style={{ left: edges[i] + 6, width: edges[i + 1] - edges[i] - 8, top: 2 }}>{s.name}</span>)}
        {w > 420 && steps.flatMap((s, i) => s.type === 'you' ? [] : lanes(line, s).map((x, k) => <span key={s.id + x.key} className="who" style={{ left: edges[i] + 16, width: edges[i + 1] - edges[i] - 20, top: top + ((most - all[i]) / 2 + k) * pitch - 32 }}>{x.key ? name(x.key) : x.runs[0]?.agentName}</span>))}
        {ask && <button className="ask" style={{ top: top + ((most - 1) * pitch) / 2 - 17 }}>{ask.kind === 'error' || ask.kind === 'failing' ? 'Unblock' : 'Answer'}</button>}
      </div>
    </section>
  )
}

function Side({ line }: { line: Line }) {
  const { go, say } = useApp()
  const last = line.runs.filter(r => r.started).at(-1)
  const run = (what: string) => act(line.id, what).catch(e => say(e.message))
  return (
    <>
      <p className="kind">{line.spec.kindName}</p>
      <h2>{line.spec.objective}</h2>
      <p>{phase(line)[0].toUpperCase() + phase(line).slice(1)}{line.reason && line.status === 'stopped' ? `. ${line.reason}` : ''}{line.spent > 0 ? `. ${money(line.spent)} spent` : ''}</p>
      <Decisions line={line} />
      <div className="row">
        <button className="ghost" onClick={() => go('line/' + line.id)}>Open the line</button>
        {(line.status === 'running' || line.status === 'resting') && <button className="ghost" onClick={() => run('stop')}>Stop</button>}
        {line.status !== 'running' && line.status !== 'resting' && <button className="ghost" onClick={() => run(line.archived ? 'restore' : 'archive')}>{line.archived ? 'Bring back' : 'Archive'}</button>}
      </div>
      <Files line={line} />
      {last && <><h3>Latest step: {line.spec.steps.find(s => s.id === last.step)?.name}</h3><RunView line={line} run={last} /></>}
    </>
  )
}

