import { useEffect, useRef, useState } from 'react'
import { act, active, billing, call, editable, money, openAsks, phase, slug, uid, useApp, when } from './api'
import { Decisions } from './Decide'
import { Files, RunView, status } from './Result'
import { blank, StepForm, swap, Switch, tidy } from './StepForm'
import { lanes, Track, useWidth } from './Track'
import type { Event, Line, Spec, Step } from './types'

const setup: Step = { ...blank('setup'), name: 'Set up', type: 'you' }

export function LinePage({ line: live }: { line: Line }) {
  const { state, go, say, save } = useApp()
  const [local, setLocal] = useState<Spec | null>(null)
  const [sel, setSel] = useState('setup')
  const [held, setHeld] = useState('')
  const [over, setOver] = useState('')
  const [past, setPast] = useState<{ line: Line; at: number } | null>(null)
  const [busy, setBusy] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const pending = useRef<Spec | null>(null)
  const drag = useRef({ id: '', from: '' })
  const [ref, w, h] = useWidth<HTMLDivElement>()

  const flush = async () => {
    clearTimeout(timer.current)
    const s = pending.current
    if (!s) return true
    pending.current = null
    try { await call('PUT', '/lines/' + live.id, s); if (!pending.current) setLocal(null); return true } catch (e) { say((e as Error).message); return false }
  }
  useEffect(() => () => { void flush() }, [])
  // When a line starts asking for you, show the step that asks.
  const ask = openAsks(live)[0]
  useEffect(() => { if (ask) setSel(ask.step) }, [ask?.id])

  const line: Line = past ? past.line : local ? { ...live, spec: local } : live
  const spec = line.spec, open = editable(live) && !past
  const change = (p: Partial<Spec>) => {
    if (!open) return
    const s = { ...(pending.current ?? local ?? live.spec), ...p }
    pending.current = s
    setLocal(s)
    clearTimeout(timer.current)
    timer.current = setTimeout(flush, 350)
  }
  const setStep = (s: Step) => change({ steps: tidy(spec.steps.map(x => (x.id === s.id ? s : x))) })
  const steps = active(spec).concat(open ? spec.steps.filter(s => s.type === 'command' && !s.command && (!s.doubleCheck || spec.doubleCheck)) : []).sort((a, b) => spec.steps.findIndex(x => x.id === a.id) - spec.steps.findIndex(x => x.id === b.id))
  const cols = [setup, ...steps]
  const place = (id: string, to: string, from?: string) => {
    const t = spec.steps.find(s => s.id === to)
    if (!open || !t || (t.type !== 'work' && t.type !== 'review')) return
    change({ steps: spec.steps.map(s => (s.id === to ? { ...s, agents: s.lead ? [id] : [...s.agents.filter(a => a !== id), id] } : s.id === from ? { ...s, agents: s.agents.filter(a => a !== id) } : s)) })
    setHeld('')
    setSel(to)
  }
  const start = async (from = '', note = '') => {
    setBusy(true)
    if (await flush()) try { await act(live.id, 'start', { from, note }); setSel(from || active(spec)[0].id) } catch (e) { say((e as Error).message) }
    setBusy(false)
  }
  const stop = async () => { setBusy(true); try { await act(live.id, 'stop') } catch (e) { say((e as Error).message) } setBusy(false) }

  const counts = cols.map(s => (s.type === 'you' ? 1 : lanes(line, s).length)), most = Math.max(1, ...counts)
  const small = 118, wide = Math.max(150, (w - small * 2) / Math.max(1, cols.length - 2))
  const widths = cols.map((s, i) => (i === 0 || (s.type === 'you' && i === cols.length - 1) ? small : wide))
  const total = widths.reduce((a, b) => a + b, 0)
  const edges = widths.reduce((a, x) => [...a, a.at(-1)! + (x * Math.max(w, total)) / total], [0])
  const tall = Math.max(30, Math.min(84, (h - 330 - (most - 1) * 66) / (most * 3)))
  const pitch = tall + 66, need = tall + 130, height = need + (most - 1) * pitch + 110
  const top = need + Math.max(0, h - height) * 0.42
  const agent = (id: string) => state.config.agents.find(a => a.id === id)
  const step = spec.steps.find(s => s.id === sel)
  const lead = spec.steps.find(s => s.lead), main = spec.steps.find(s => s.main && s.type === 'work')
  const spent = live.spent > 0 ? `${money(live.spent)} spent` : ''
  const limit = spec.spendLimit ? `stops at ${money(spec.spendLimit + line.extra)}` : 'no spending limit'

  return (
    <div className={'page c-' + spec.color}>
      <div className="left">
        <div className="top">
          <div className="row"><span className="grow">{phase(live)[0].toUpperCase() + phase(live).slice(1)}{spent && ', ' + spent}, {limit}</span>
            {live.started > 0 && <Replay line={live} show={setPast} on={!!past} />}
            <button className="ghost" onClick={async () => { try { const r = await act(live.id, 'copy'); go('line/' + r.id) } catch (e) { say((e as Error).message) } }}>Copy</button>
            {live.status === 'draft' && <button className="solid" disabled={busy} onClick={() => start()}>Start</button>}
            {live.status === 'stopped' && <button className="solid" disabled={busy} onClick={() => start(live.at)}>Continue</button>}
            {(live.status === 'running' || live.status === 'resting') && <button className="ghost" disabled={busy} onClick={stop}>Stop</button>}
          </div>
          <textarea className="goal" rows={1} aria-label="Objective" value={spec.objective} readOnly={!open} onChange={e => change({ objective: e.target.value })} />
        </div>
        <div className="scroller" ref={ref}>
          <div className="stage" style={{ width: Math.max(w, total), height }}>
            {w > 0 && <Track line={line} steps={cols} edges={edges} top={top} pitch={pitch} height={Math.max(h, height)} tall={tall} loops at={past?.at} />}
            {cols.map((s, i) => {
              const runs = line.runs.filter(r => r.step === s.id && r.round === line.round), last = runs.at(-1), can = open && (s.type === 'work' || s.type === 'review')
              const asking = line.asks.some(a => !a.answered && a.step === s.id)
              const found = runs.filter(r => r.verdict === 'fail').reduce((n, r) => n + r.problems.length, 0)
              return (
                <div key={s.id} className={`step ${sel === s.id ? 'on' : ''} ${over === s.id ? 'over' : ''}`} style={{ left: edges[i], width: edges[i + 1] - edges[i] }}
                  onClick={() => setSel(s.id)}
                  onDragOver={e => { if (can && drag.current.id) { e.preventDefault(); setOver(s.id) } }} onDragLeave={() => setOver('')}
                  onDrop={e => { e.preventDefault(); setOver(''); if (drag.current.id) place(drag.current.id, s.id, drag.current.from); drag.current = { id: '', from: '' } }}>
                  <button className="sh"><b>{s.name}</b><small>{s.id === 'setup' ? (spec.doubleCheck ? 'Double-check on' : 'Double-check off') : asking ? 'Needs you' : last ? status(last) : s.type === 'command' && !s.command ? 'Skipped' : s.lead ? 'In charge' : s.type === 'you' ? 'Final say' : '\u00a0'}</small></button>
                  {s.type === 'command' ? <div className="chip you" style={{ top: top + ((most - 1) * pitch) / 2 - tall - 46 }}><span>{s.command || 'No command'}</span></div>
                    : s.type !== 'you' && lanes(line, s).map((x, k) => {
                      const mine = s.agents.includes(x.key)
                      return <div key={x.key} className={'chip ' + (mine || last ? '' : 'auto')} style={{ top: top + ((most - counts[i]) / 2 + k) * pitch - tall - 46 }} draggable={mine && open}
                        onDragStart={() => { drag.current = { id: x.key, from: s.id } }} onDragEnd={() => { drag.current = { id: '', from: '' }; setOver('') }}>
                        <span>{agent(x.key)?.name ?? last?.agentName ?? 'No agent ready'}</span>
                        {mine && open ? <button aria-label={`Remove ${agent(x.key)?.name} from ${s.name}`} onClick={() => setStep({ ...s, agents: s.agents.filter(a => a !== x.key) })}>×</button> : !mine && !last && x.key && <em>auto</em>}
                      </div>
                    })}
                  {held && can && <button className="put" onClick={e => { e.stopPropagation(); place(held, s.id) }}>Put {agent(held)?.name} here</button>}
                  {found > 0 && !held && <span className="err"><b>{found}</b>{found === 1 ? 'problem found' : 'problems found'}</span>}
                </div>)
            })}
          </div>
        </div>
        <div className="dock">
          <header><span><b>Your agents.</b> {open ? 'Drag one onto a step, or click it and then choose a step.' : live.status === 'done' ? 'Copy this line to change who does what.' : 'Stop the line to change who does what.'}</span>
            {open && <button onClick={() => { const n = blank('step-' + uid()); const at = spec.steps.findIndex(s => s.type === 'you'); const a = [...spec.steps]; a.splice(at < 0 ? a.length : at, 0, n); change({ steps: a }); setSel(n.id) }}>Add a step</button>}
            <button onClick={() => go('connect')}>Connect an agent</button></header>
          <ul>{state.config.agents.map(a => <li key={a.id}><button draggable={open} aria-pressed={held === a.id} className={state.status[a.id]?.ready ? '' : 'off'} onClick={() => (open ? setHeld(held === a.id ? '' : a.id) : go('agent/' + a.id))}
            onDragStart={e => { drag.current = { id: a.id, from: '' }; e.dataTransfer.setData('text/plain', a.name) }} onDragEnd={() => { drag.current = { id: '', from: '' }; setOver('') }}><b>{a.name}</b>{state.status[a.id]?.ready ? billing(a) : (state.status[a.id]?.text ?? 'Checking')}</button></li>)}</ul>
        </div>
      </div>
      <aside aria-label="Details">
        {!past && <Decisions line={live} />}
        {live.status === 'stopped' && live.reason && <p className="warn">{live.reason}</p>}
        {line.notes.length > 0 && sel === 'setup' && <><h3>Notes</h3><ul className="points">{line.notes.map((n, i) => <li key={i}>{n}</li>)}</ul></>}
        {held && open ? <><p className="kind">Agent</p><h2>{agent(held)?.name}</h2><p>Choose a step for it on the left.</p><button className="ghost" onClick={() => go('agent/' + held)}>Edit this agent</button></>
          : sel === 'setup' || !step ? (
            <>
              <p className="kind">{spec.kindName}</p><h2>Set up</h2>
              {open && <p>Leave it as it is, or change what matters.</p>}
              <fieldset disabled={!open}>
                <Folder value={spec.folder} set={v => change({ folder: v })} off={!!live.work.path} />
                <Switch on={spec.doubleCheck} set={v => change({ doubleCheck: v })} title="Double-check" text="More agents test the work: one challenges it, one judges." off={!spec.steps.some(s => s.doubleCheck)} />
                {main && <Switch on={main.mode === 'versions'} set={v => setStep({ ...main, mode: v ? 'versions' : 'together' })} title="Two versions" text="Two agents each do the work their own way, and you choose." />}
                {lead && <label>In charge<select value={lead.agents[0] ?? ''} onChange={e => setStep({ ...lead, agents: e.target.value ? [e.target.value] : [] })}><option value="">Auto{live.picks?.[lead.id]?.[0] && !lead.agents.length ? ': ' + agent(live.picks[lead.id][0])?.name : ''}</option>{state.config.agents.map(a => <option key={a.id} value={a.id}>{a.name}</option>)}</select></label>}
                <label>Choose the other agents by<select value={spec.pick} onChange={e => change({ pick: e.target.value })}><option value="fit">Best fit</option><option value="cost">Lowest cost</option><option value="local">Only agents on my computer</option></select></label>
                <Num label="Stop at, in dollars (0 for no limit)" value={spec.spendLimit} set={v => change({ spendLimit: v })} />
                <p className="small">This holds API agents to their set prices. Agents on your plan cost nothing extra here.</p>
                <label>Done when<input value={spec.done} onChange={e => change({ done: e.target.value })} /></label>
                <Num label="Repeat every, in minutes (0 for once)" value={spec.repeatMinutes} set={v => change({ repeatMinutes: Math.round(v) })} />
              </fieldset>
              {open && <button className="ghost" onClick={async () => {
                const name = prompt('Name for this kind of work', spec.kindName + ' 2')?.trim()
                if (name && await save(c => { let id = slug(name); while (c.kinds.some(k => k.id === id)) id += '-2'; c.kinds.push({ id, name, color: spec.color, done: spec.done, words: [], doubleCheck: spec.doubleCheck, repeatMinutes: spec.repeatMinutes, steps: spec.steps }) })) say(`Saved as “${name}”.`)
              }}>Save as a kind of work</button>}
              {live.started > 0 && <><Files line={live} /><p><a href={`/api/lines/${live.id}/events?download`}>Download the full log</a></p></>}
              {live.status === 'done' && main && <Again go={n => start(main.id, n)} />}
            </>
          ) : (
            <StepSide line={line} step={step} open={open} start={start} stop={stop} key={step.id}>
              <StepForm steps={spec.steps} i={spec.steps.findIndex(s => s.id === step.id)} set={setStep} why={local ? '' : live.why?.[step.id]} locked={!open}
                move={by => change({ steps: swap(spec.steps, spec.steps.findIndex(s => s.id === step.id), by) })} remove={() => { change({ steps: tidy(spec.steps.filter(s => s.id !== step.id)) }); setSel('setup') }} />
            </StepSide>
          )}
      </aside>
    </div>
  )
}

function StepSide({ line, step, open, start, stop, children }: { line: Line; step: Step; open: boolean; start: (from: string, note: string) => void; stop: () => void; children: React.ReactNode }) {
  const runs = line.runs.filter(r => r.step === step.id).toReversed()
  const [pick, setPick] = useState('')
  const [note, setNote] = useState('')
  const run = runs.find(r => r.id === pick) ?? runs[0]
  const working = runs.some(r => !r.ended)
  return (
    <>
      <p className="kind">{step.lead ? 'In charge' : step.type === 'review' ? 'Check' : 'Step'}</p><h2>{step.name}</h2>
      {runs.length > 1 && <label>Run<select value={run.id} onChange={e => setPick(e.target.value)}>{runs.map((r, i) => <option key={r.id} value={r.id}>{runs.length - i}. {r.agentName}, {status(r).toLowerCase()}{line.round > 1 ? `, round ${r.round}` : ''}</option>)}</select></label>}
      {run && <RunView line={line} run={run} />}
      {step.type === 'you' && line.asks.filter(a => a.step === step.id && a.choice && a.choice !== 'closed').map(a => <p key={a.id}><b>You decided:</b> {a.options.find(o => o.id === a.choice)?.label}{a.said ? `. “${a.said}”` : ''} ({when(a.answered)})</p>)}
      {run && working && !line.asks.some(a => !a.answered) && <p><button className="ghost" onClick={stop}>Stop to give it new directions</button></p>}
      {open && line.started > 0 && step.type !== 'you' && <><h3>Do this step again</h3><textarea rows={3} aria-label="Directions" placeholder="What should be different? (optional)" value={note} onChange={e => setNote(e.target.value)} /><button className="ghost" onClick={() => start(step.id, note)}>Continue from here</button></>}
      {run ? <details className="edit"><summary>Settings of this step</summary>{children}</details> : children}
    </>
  )
}

function Again({ go }: { go: (n: string) => void }) {
  const [n, set] = useState('')
  return <><h3>Ask for more</h3><textarea rows={3} aria-label="What next" placeholder="What should change or come next?" value={n} onChange={e => set(e.target.value)} /><button className="ghost" disabled={!n.trim()} onClick={() => go(n)}>Go on from this result</button></>
}

export function Num({ label, value, set, min = 0 }: { label: string; value: number; set: (v: number) => void; min?: number }) {
  const [t, setT] = useState(String(value))
  useEffect(() => { if (Number(t) !== value) setT(String(value)) }, [value])
  return <label>{label}<input inputMode="decimal" value={t} onChange={e => { setT(e.target.value); const v = Number(e.target.value); if (e.target.value.trim() && Number.isFinite(v) && v >= min) set(v) }} onBlur={() => setT(String(value))} /></label>
}

function Folder({ value, set, off }: { value: string; set: (v: string) => void; off: boolean }) {
  const [list, setList] = useState<string[]>([])
  useEffect(() => { if (!off) call<string[]>('GET', '/folders?path=' + encodeURIComponent(value)).then(setList, () => {}) }, [value, off])
  return <label>Folder to work on<input className="mono" list="folders" placeholder="Empty for a new folder" value={value} disabled={off} onChange={e => set(e.target.value)} /><datalist id="folders">{list.map(f => <option key={f} value={f} />)}</datalist><span className="small">Agents get a private copy. Your folder changes only if you accept the result.</span></label>
}

function Replay({ line, show, on }: { line: Line; show: (p: { line: Line; at: number } | null) => void; on: boolean }) {
  const [ev, setEv] = useState<Event[]>([])
  const [i, setI] = useState(0)
  const [play, setPlay] = useState(false)
  const busy = useRef(false)
  const { say } = useApp()
  const jump = async (n: number, list = ev) => {
    setI(n)
    if (busy.current) return
    busy.current = true
    try { show({ line: await call<Line>('GET', `/lines/${line.id}/at/${list[n].seq}`), at: list[n].ts }) } catch (e) { say((e as Error).message) }
    busy.current = false
  }
  useEffect(() => {
    if (!play) return
    if (i >= ev.length - 1) { setPlay(false); return }
    const t = setTimeout(() => jump(i + 1), Math.min(400, Math.max(40, (ev[i + 1].ts - ev[i].ts) / 8)))
    return () => clearTimeout(t)
  }, [play, i])
  if (!on) return <button className="ghost" onClick={async () => { try { const l = await call<Event[]>('GET', `/lines/${line.id}/events`); setEv(l); await jump(0, l); setPlay(true) } catch (e) { say((e as Error).message) } }}>Replay</button>
  return <div className="replay"><button onClick={() => setPlay(!play)}>{play ? 'Pause' : 'Play'}</button><input type="range" aria-label="Replay position" min={0} max={ev.length - 1} value={i} onChange={e => { setPlay(false); jump(+e.target.value) }} /><button onClick={() => { setPlay(false); show(null) }}>Back to now</button></div>
}
