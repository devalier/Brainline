import { allSkills, useApp } from './api'
import type { Step } from './types'

export const Switch = ({ on, set, title, text, off }: { on: boolean; set: (v: boolean) => void; title: string; text: string; off?: boolean }) => (
  <label className="set"><span><b>{title}</b>{text}</span><input type="checkbox" role="switch" checked={on} disabled={off} onChange={e => set(e.target.checked)} /></label>
)

/** Edits one step. The same form serves a single line and the saved kinds. */
export function StepForm({ steps, i, set, why, move, remove, locked }: { steps: Step[]; i: number; set: (s: Step) => void; why?: string; move: (by: number) => void; remove: () => void; locked: boolean }) {
  const { state } = useApp()
  const s = steps[i]
  const put = (p: Partial<Step>) => set({ ...s, ...p })
  const team = s.type === 'work' || s.type === 'review'
  const free = state.config.agents.filter(a => !s.agents.includes(a.id))
  const name = (id: string) => state.config.agents.find(a => a.id === id)?.name ?? id
  return (
    <fieldset disabled={locked}>
      <label>Name<input value={s.name} onChange={e => put({ name: e.target.value })} /></label>
      {team && <>
        <div className="f">Agents
          <div className="tags">{s.agents.map(a => <button key={a} onClick={() => put({ agents: s.agents.filter(x => x !== a) })} aria-label={`Remove ${name(a)}`}>{name(a)} ×</button>)}
            <select aria-label="Add an agent" value="" onChange={e => put({ agents: [...s.agents, e.target.value] })}><option value="">{s.agents.length ? 'Add another' : 'Auto. Choose one instead'}</option>{free.map(a => <option key={a.id} value={a.id}>{a.name}</option>)}</select></div>
          {why && <p className="small">{why}</p>}
        </div>
        <label>Instructions<textarea rows={5} value={s.instructions} onChange={e => put({ instructions: e.target.value })} /></label>
      </>}
      {s.type === 'command' && <label>Command<input className="mono" placeholder="for example: npm test" value={s.command} onChange={e => put({ command: e.target.value })} /><span className="small">It runs in the work folder. Leave it empty to skip this step. It passes when the command succeeds.</span></label>}
      {s.type === 'work' && <Switch on={s.mode === 'versions'} set={v => put({ mode: v ? 'versions' : 'together' })} title="Two versions" text="Each agent makes its own version, and you choose one." />}
      {s.type === 'you' ? <p className="small">You see the result and decide.</p> : <Switch on={s.askAfter} set={v => put({ askAfter: v })} title="Ask me before going on" text="The line waits for your OK after this step." />}
      {(s.type === 'review' || s.type === 'command') && <>
        <label>If it finds problems<select value={s.onFail} onChange={e => put({ onFail: e.target.value })}><option value="">Go on to the next step</option>{steps.slice(0, i).map(x => <option key={x.id} value={x.id}>Go back to {x.name}</option>)}</select></label>
        {s.onFail && <label>Times it may go back before asking you<input type="number" min={0} max={20} value={s.maxRetries} onChange={e => put({ maxRetries: +e.target.value })} /></label>}
      </>}
      <details><summary>More</summary>
        <label>What this step does<select value={s.type} onChange={e => put({ type: e.target.value })}><option value="work">An agent works</option><option value="review">An agent checks, and can fail it</option><option value="command">A command checks</option><option value="you">You decide</option></select></label>
        {team && <label>Skill that auto looks for<select value={s.skill} onChange={e => put({ skill: e.target.value })}><option value="">Any</option>{allSkills(state.config).map(([k, n]) => <option key={k} value={k}>{n}</option>)}</select></label>}
        <Switch on={s.doubleCheck} set={v => put({ doubleCheck: v })} title="Part of double-check" text="Runs only when double-check is on." />
        <Switch on={s.when === 'fail'} set={v => put({ when: v ? 'fail' : '' })} title="Only after problems" text="Skipped when the check before it passed." />
        {s.type === 'work' && <Switch on={s.main} set={v => put({ main: v })} title="Main step" text="Your notes at the end come back here." />}
      </details>
      <div className="row"><button className="ghost" disabled={i === 0} onClick={() => move(-1)}>Move left</button><button className="ghost" disabled={i === steps.length - 1} onClick={() => move(1)}>Move right</button><button className="ghost" disabled={steps.length < 2} onClick={remove}>Remove</button></div>
    </fieldset>
  )
}

/** Moving or removing a step may leave another pointing at the wrong place. */
export function tidy(steps: Step[]): Step[] {
  return steps.map((s, i) => (s.onFail && !steps.slice(0, i).some(x => x.id === s.onFail) ? { ...s, onFail: '' } : s))
}
export function swap(steps: Step[], i: number, by: number) {
  const a = [...steps], j = i + by
  if (j < 0 || j >= a.length) return steps
  ;[a[i], a[j]] = [a[j], a[i]]
  return tidy(a)
}
export const blank = (id: string): Step => ({ id, name: 'New step', type: 'work', skill: 'write', instructions: 'Describe what this step should do.', agents: [], mode: 'together', command: '', onFail: '', maxRetries: 2, askAfter: false, doubleCheck: false, lead: false, main: false, when: '' })

