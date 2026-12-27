import { useEffect, useState } from 'react'
import { call, slug, uid, useApp, when } from './api'
import { Num } from './LinePage'
import { blank, StepForm, swap, Switch, tidy } from './StepForm'
import type { Config, Event, Kind } from './types'

const colors = ['blue', 'rose', 'gold', 'teal', 'orange', 'violet', 'green', 'grey']

export function Settings() {
  const { state, save, say, go } = useApp()
  const [s, set] = useState(state.config.settings)
  const file = async (f?: File) => {
    if (!f) return
    try {
      const c = JSON.parse(await f.text()) as Config
      const apps = c.agents.filter(a => a.command).map(a => `${a.name}: ${[a.command, ...a.args].join(' ')}`)
      const tests = c.kinds.flatMap(k => k.steps.filter(x => x.command).map(x => `${k.name}, ${x.name}: ${x.command}`))
      if (confirm(`Replace your whole setup with ${c.agents.length} agents and ${c.kinds.length} kinds of work?\n\nThis file can start these programs on your computer:\n${[...apps, ...tests].join('\n') || 'none'}`)) { await call('PUT', '/config', c); say('Imported.'); set(c.settings) }
    } catch (e) { say('That file can’t be used: ' + (e as Error).message) }
  }
  return (
    <div className="sheet"><h1>Settings</h1>
      <div className="cols"><section><h2>For every line</h2>
        <Num label="Agents working at the same time" min={1} value={s.maxRunning} set={v => set({ ...s, maxRunning: Math.round(v) })} />
        <label>Auto chooses agents by<select value={s.pick} onChange={e => set({ ...s, pick: e.target.value })}><option value="fit">Best fit</option><option value="cost">Lowest cost</option><option value="local">Only agents on my computer</option></select></label>
        <Num label="New lines stop at, in dollars (0 for no limit)" value={s.spendLimit} set={v => set({ ...s, spendLimit: v })} />
        <Num label="Longest run of one agent, in minutes" min={1} value={s.maxMinutes} set={v => set({ ...s, maxMinutes: Math.round(v) })} />
        <Num label="Runs on one line before it asks you" min={1} value={s.maxRuns} set={v => set({ ...s, maxRuns: Math.round(v) })} />
        <button className="solid" onClick={async () => { if (await save(c => { c.settings = s })) say('Saved.') }}>Save</button>
      </section><section><h2>Kinds of work</h2>
        <div className="opts">{state.config.kinds.map(k => <button key={k.id} className={'k c-' + k.color} onClick={() => go('kind/' + k.id)}>{k.name}</button>)}
          <button onClick={async () => { const id = 'kind-' + uid(); if (await save(c => { c.kinds.push({ id, name: 'New kind', color: 'green', done: '', words: [], doubleCheck: false, repeatMinutes: 0, steps: [{ ...blank('main'), name: 'Work', main: true }, { ...blank('you'), name: 'You', type: 'you' }] }) })) go('kind/' + id) }}>Add a kind</button></div>
        <h2>Agents</h2><div className="opts">{state.config.agents.map(a => <button key={a.id} onClick={() => go('agent/' + a.id)}>{a.name}</button>)}<button onClick={() => go('connect')}>Connect an agent</button></div>
        <h2>Your setup as a file</h2><p>Share it or keep a copy. API keys are never included. Everything is stored in <span className="path">{state.dir}</span>.</p>
        <div className="row"><button className="ghost" onClick={() => { const u = URL.createObjectURL(new Blob([JSON.stringify(state.config, null, 2)], { type: 'application/json' })); const a = document.createElement('a'); a.href = u; a.download = 'brainline-setup.json'; a.click(); setTimeout(() => URL.revokeObjectURL(u), 1000) }}>Export</button>
          <label className="ghost file">Import<input type="file" accept="application/json,.json" onChange={e => { void file(e.target.files?.[0]); e.target.value = '' }} /></label></div>
      </section></div>
    </div>
  )
}

export function KindPage({ id }: { id: string }) {
  const { state, save, say, go } = useApp()
  const kind = state.config.kinds.find(k => k.id === id)
  const [k, set] = useState<Kind | undefined>(kind)
  const [words, setWords] = useState(kind?.words.join(', ') ?? '')
  const [sel, setSel] = useState(0)
  useEffect(() => { if (!kind) go('') }, [kind])
  if (!k) return null
  const put = (p: Partial<Kind>) => set({ ...k, ...p })
  const i = Math.min(sel, k.steps.length - 1)
  return (
    <div className={'sheet c-' + k.color}><h1>{k.name}</h1><p>Changes apply to new lines. Lines you already made keep their own steps.</p>
      <div className="cols"><section>
        <label>Name<input value={k.name} onChange={e => put({ name: e.target.value })} /></label>
        <div className="f">Colour<div className="swatches">{colors.map(c => <button key={c} aria-label={c} aria-pressed={k.color === c} className={'c-' + c} onClick={() => put({ color: c })} />)}</div></div>
        <label>Done when<input value={k.done} onChange={e => put({ done: e.target.value })} /></label>
        <label>Words that suggest this kind, separated by commas<input value={words} onChange={e => setWords(e.target.value)} /></label>
        <Switch on={k.doubleCheck} set={v => put({ doubleCheck: v })} title="Double-check" text="On for new lines of this kind." />
        <Num label="Repeat every, in minutes (0 for once)" value={k.repeatMinutes} set={v => put({ repeatMinutes: Math.round(v) })} />
      </section><section><h2>Steps</h2>
        <div className="opts steps">{k.steps.map((s, n) => <button key={s.id} aria-pressed={n === i} onClick={() => setSel(n)}>{s.name}</button>)}<button onClick={() => { const a = [...k.steps]; a.splice(i + 1, 0, blank('step-' + uid())); put({ steps: a }); setSel(i + 1) }}>Add a step</button></div>
        <StepForm key={k.steps[i].id} steps={k.steps} i={i} locked={false} set={s => put({ steps: tidy(k.steps.map((x, n) => (n === i ? s : x))) })} move={by => { put({ steps: swap(k.steps, i, by) }); setSel(i + by) }} remove={() => { put({ steps: tidy(k.steps.filter((_, n) => n !== i)) }); setSel(Math.max(0, i - 1)) }} />
      </section></div>
      <div className="row"><button className="solid" onClick={async () => { if (await save(c => { c.kinds = c.kinds.map(x => (x.id === id ? { ...k, words: words.split(',').map(w => w.trim()).filter(Boolean) } : x)) })) say('Saved.') }}>Save</button><button className="ghost" onClick={() => history.back()}>Back</button>
        <button className="ghost" onClick={async () => { const n = slug(k.name) + '-' + uid(); if (await save(c => { c.kinds.push({ ...k, id: n, name: k.name + ' copy' }) })) go('kind/' + n) }}>Copy</button>
        <button className="ghost" disabled={state.config.kinds.length < 2} onClick={async () => { if (confirm(`Remove ${k.name}?`) && await save(c => { c.kinds = c.kinds.filter(x => x.id !== id) })) go('settings') }}>Remove</button></div>
    </div>
  )
}

const names: Record<string, string> = { 'line.created': 'Objective', 'line.edited': 'Set up changed', 'line.note': 'Your note', 'line.stopped': 'Stopped', 'run.action': 'Action', 'run.reasoning': 'Reasoning', 'run.text': 'Wrote', 'run.notice': 'Notice', 'run.finished': 'Result', 'run.prompt': 'Told', 'ask.opened': 'Asked you', 'ask.answered': 'You decided', 'run.queued': 'Agent chosen' }
export function Log() {
  const { state, go, say } = useApp()
  const [q, setQ] = useState('')
  const [list, set] = useState<Event[] | null>(null)
  useEffect(() => {
    if (q.trim().length < 2) { set(null); return }
    let on = true
    const t = setTimeout(() => call<Event[]>('GET', '/search?q=' + encodeURIComponent(q.trim())).then(v => on && set(v), e => say(e.message)), 250)
    return () => { on = false; clearTimeout(t) }
  }, [q])
  const text = (e: Event) => { const d = e.data, all = [d.text, d.output, d.objective, d.said, d.detail, d.error, d.agentName, ...(d.problems ?? [])].filter(Boolean).join(' '), at = all.toLowerCase().indexOf(q.trim().toLowerCase()); return (at > 80 ? '…' : '') + all.slice(Math.max(0, at - 80), at + 220) }
  return (
    <div className="sheet"><h1>Log</h1><input autoFocus type="search" aria-label="Search the log" placeholder="Search everything the agents did, said and reasoned" value={q} onChange={e => setQ(e.target.value)} />
      {list?.length === 0 && <p>Nothing found.</p>}
      <ul className="log">{list?.map(e => <li key={e.seq}><button onClick={() => go('line/' + e.line)}><small>{when(e.ts)}, {names[e.type] ?? e.type}, {state.lines.find(l => l.id === e.line)?.spec.objective}</small><span>{text(e)}</span></button></li>)}</ul>
    </div>
  )
}
