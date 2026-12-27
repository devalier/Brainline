import { useEffect, useState } from 'react'
import { allSkills, billing, call, join, slug, split, useApp } from './api'
import { Switch } from './StepForm'
import { Num } from './LinePage'
import type { Agent } from './types'

const base: Agent = { id: '', name: '', company: '', type: 'openai', command: '', args: [], model: '', baseUrl: '', priceIn: 0, priceOut: 0, goodAt: ['plan', 'build', 'check', 'research', 'create', 'analyse', 'write'], fit: 3, edit: 'allow', run: 'ask', net: 'ask', maxMinutes: 0, local: false, useEnvKey: false, thinking: true, enabled: true }
const everything = [...base.goodAt, 'operate', 'watch']
const groups: { title: string; text: string; list: [string, Partial<Agent>][] }[] = [
  { title: 'Your subscription', text: 'Uses an app on this computer that you are already signed in to. Brainline never sees your login.', list: [
    ['Claude Code', { type: 'claude', command: 'claude', company: 'Anthropic', goodAt: everything, fit: 5, run: 'sandbox', net: 'allow' }],
    ['Codex', { type: 'codex', command: 'codex', company: 'OpenAI', goodAt: everything, fit: 4, run: 'sandbox', net: 'allow' }],
    ['Antigravity', { type: 'antigravity', command: 'agy', company: 'Google', goodAt: everything, fit: 4, run: 'sandbox', net: 'allow' }]] },
  { title: 'A model on this computer', text: 'Free to run. Start its program first.', list: [
    ['Ollama', { baseUrl: 'http://localhost:11434/v1', local: true, company: 'Local', fit: 2 }],
    ['LM Studio', { baseUrl: 'http://localhost:1234/v1', local: true, company: 'Local', fit: 2 }],
    ['Another local program', { baseUrl: 'http://localhost:8080/v1', local: true, company: 'Local', fit: 2 }]] },
  { title: 'An API key', text: 'Paid per use. The key stays in a file on this computer.', list: [
    ['Anthropic', { type: 'anthropic', company: 'Anthropic', fit: 5 }],
    ['Google Gemini', { baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai', company: 'Google', fit: 4 }],
    ['OpenAI', { baseUrl: 'https://api.openai.com/v1', company: 'OpenAI', fit: 4 }],
    ['Fireworks', { baseUrl: 'https://api.fireworks.ai/inference/v1', company: 'Fireworks' }],
    ['Another service', { baseUrl: 'https://', company: '' }]] },
  { title: 'Anything else', text: 'Your own agent, started by a command.', list: [['My agent', { type: 'command', command: '', args: ['{prompt}'], company: 'Mine', run: 'allow', net: 'allow' }]] },
]

export function Connect() {
  const { go } = useApp()
  const [draft, set] = useState<Agent | null>(null)
  if (draft) return <AgentForm agent={draft} fresh />
  return (
    <div className="sheet"><h1>Connect an agent</h1>
      {groups.map(g => <section key={g.title}><h2>{g.title}</h2><p>{g.text}</p><div className="opts">{g.list.map(([n, p]) => <button key={n} onClick={() => set({ ...base, ...p, name: n })}>{n}</button>)}</div></section>)}
      <button className="ghost" onClick={() => go('')}>Cancel</button>
    </div>
  )
}

export function AgentForm({ agent, fresh }: { agent: Agent; fresh?: boolean }) {
  const { state, save, say, go } = useApp()
  const [a, set] = useState(agent)
  const [line, setLine] = useState(agent.type === 'command' ? join([agent.command, ...agent.args].filter(Boolean)) : join(agent.args))
  const [key, setKey] = useState('')
  const [skill, setSkill] = useState('')
  const [models, setModels] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const put = (p: Partial<Agent>) => set({ ...a, ...p })
  const api = a.type === 'openai' || a.type === 'anthropic', app = ['claude', 'codex', 'antigravity'].includes(a.type)
  const st = state.status[a.id]
  const store = async (then?: (id: string) => void) => {
    setBusy(true)
    const next = { ...a }
    if (a.type === 'command') { const p = split(line); next.command = p[0] ?? ''; next.args = p.slice(1) } else if (app) next.args = split(line)
    if (!next.id) { next.id = slug(next.name); while (state.config.agents.some(x => x.id === next.id)) next.id += '-2' }
    const ok = await save(c => { const i = c.agents.findIndex(x => x.id === next.id); if (i < 0) c.agents.push(next); else c.agents[i] = next })
    if (ok) try {
      set(next)
      if (key.trim()) { await call('PUT', `/agents/${next.id}/key`, { key }); setKey('') }
      then ? then(next.id) : (say('Saved.'), fresh && go('agent/' + next.id))
    } catch (e) { say((e as Error).message) }
    setBusy(false)
  }
  const load = () => store(async id => { try { const m = await call<string[]>('GET', `/agents/${id}/models`); setModels(m); say(m.length ? `Found ${m.length} models. Choose one.` : 'It answered, but lists no models.') } catch (e) { say((e as Error).message) } })
  const perm = (k: 'edit' | 'run' | 'net', title: string) => {
    if (a.type === 'practice' || a.type === 'command' || (a.type === 'codex' && k === 'run')) return null
    const box = app && k === 'run'
    const o = box ? [...(a.type === 'claude' && state.os === 'windows' ? [] : [['sandbox', 'Yes, inside its safe area']]), ...(a.type === 'antigravity' ? [] : [['allow', 'Yes, anything']]), ['deny', 'No']] : app ? [['allow', 'Yes'], ['deny', 'No']] : [['allow', 'Yes'], ['ask', 'Ask me each time'], ['deny', 'No']]
    return <label>{title}<select value={o.some(x => x[0] === a[k]) ? a[k] : 'deny'} onChange={e => put({ [k]: e.target.value })}>{o.map(([v, t]) => <option key={v} value={v}>{t}</option>)}</select></label>
  }
  return (
    <div className="sheet"><h1>{fresh && !a.id ? 'Connect ' + agent.name : a.name}</h1>
      {st && a.id && <p>{st.text}{st.version ? `, ${st.version}` : ''}. {billing(a)}.</p>}
      <div className="cols"><div>
        <label>Name<input value={a.name} onChange={e => put({ name: e.target.value })} /></label>
        {a.type === 'openai' && <label>Address<input className="mono" value={a.baseUrl} onChange={e => put({ baseUrl: e.target.value.trim() })} /></label>}
        {api && <label>API key<input type="password" autoComplete="off" placeholder={state.keys[a.id] ? 'Saved. Type a new one to replace it' : a.local ? 'Not needed' : 'Paste your key'} value={key} onChange={e => setKey(e.target.value)} /></label>}
        {a.type !== 'command' && a.type !== 'practice' && <label>Model<input className="mono" list="models" placeholder={api ? 'Load the list, or type a name' : 'Empty for the app’s own choice'} value={a.model} onChange={e => put({ model: e.target.value.trim() })} /><datalist id="models">{models.map(m => <option key={m} value={m} />)}</datalist></label>}
        {api && <button className="ghost" disabled={busy} onClick={load}>Save and load models</button>}
        {models.length > 0 && <label>Models<select size={Math.min(8, models.length)} value={a.model} onChange={e => put({ model: e.target.value })}>{models.map(m => <option key={m}>{m}</option>)}</select></label>}
        {a.type === 'command' && <label>Command<input className="mono" placeholder="my-agent --task {prompt}" value={line} onChange={e => setLine(e.target.value)} /><span className="small">{'{prompt}'} is replaced by the instructions. Without it they go to standard input. {'{dir}'} is the work folder. Your command runs with your full access, so use one you trust.</span></label>}
        {api && !a.local && <><Num label="Price for reading, dollars per million tokens" value={a.priceIn} set={v => put({ priceIn: v })} /><Num label="Price for writing, dollars per million tokens" value={a.priceOut} set={v => put({ priceOut: v })} />
          {!a.priceOut && <p className="warn">Without prices Brainline can’t count what this agent spends, so your spending limit won’t stop it.</p>}</>}
        <label>Company<input value={a.company} onChange={e => put({ company: e.target.value })} /><span className="small">Auto prefers a checker from a different company than the maker.</span></label>
      </div><div>
        <div className="f">Good at<div className="ck">{[...allSkills(state.config), ...a.goodAt.filter(g => !allSkills(state.config).some(s => s[0] === g)).map(g => [g, g] as [string, string])].map(([k, n]) => <label key={k}><input type="checkbox" checked={a.goodAt.includes(k)} onChange={e => put({ goodAt: e.target.checked ? [...a.goodAt, k] : a.goodAt.filter(x => x !== k) })} />{n}</label>)}</div>
          <div className="row"><input aria-label="Another skill" placeholder="Another skill" value={skill} onChange={e => setSkill(e.target.value)} /><button className="ghost" disabled={!skill.trim()} onClick={() => { put({ goodAt: [...new Set([...a.goodAt, slug(skill)])] }); setSkill('') }}>Add</button></div></div>
        <label>How good is it, from 1 to 5<input type="range" min={1} max={5} value={a.fit} onChange={e => put({ fit: +e.target.value })} /><span className="small">{a.fit} of 5. Auto picks the highest.</span></label>
        {perm('edit', 'May change files')}{perm('run', 'May run commands')}{perm('net', 'May use the web')}
        {a.type === 'codex' && <p className="small">Codex always runs commands inside its own safe area.</p>}
        {app && a.run === 'allow' && a.type === 'claude' && <p className="warn">It can then run any command on this computer without asking.</p>}
        <Num label="Longest run, in minutes (0 for the general setting)" value={a.maxMinutes} set={v => put({ maxMinutes: Math.round(v) })} />
        {a.type === 'anthropic' && <Switch on={a.thinking} set={v => put({ thinking: v })} title="Show its reasoning" text="Turn this off for older models that refuse it." />}
        {app && <details><summary>More</summary><label>Extra options for the app<input className="mono" value={line} onChange={e => setLine(e.target.value)} /></label><label>Program<input className="mono" value={a.command} onChange={e => put({ command: e.target.value.trim() })} /></label>
          <Switch on={a.useEnvKey} set={v => put({ useEnvKey: v })} title="Use an API key instead of my plan" text="Lets the app use a key from your computer’s environment. That costs money." /></details>}
        <Switch on={a.enabled} set={v => put({ enabled: v })} title="Auto may choose it" text="You can still put it on a step yourself." />
      </div></div>
      <div className="row"><button className="solid" disabled={busy || !a.name.trim()} onClick={() => store()}>Save</button><button className="ghost" onClick={() => history.back()}>Back</button>
        {a.id && <><button className="ghost" disabled={busy} onClick={() => call('POST', '/check').then(() => say('Checked.'), e => say(e.message))}>Check again</button>
          <button className="ghost" onClick={async () => { let id = a.id + '-copy'; while (state.config.agents.some(x => x.id === id)) id += '-2'; if (await save(c => { c.agents.push({ ...a, id, name: a.name + ' copy' }) })) go('agent/' + id) }}>Copy</button>
          <button className="ghost" onClick={async () => { if (confirm(`Remove ${a.name}? Its key is deleted too.`) && await save(c => { c.agents = c.agents.filter(x => x.id !== a.id) })) go('') }}>Remove</button></>}
      </div>
    </div>
  )
}

export function AgentPage({ id }: { id: string }) {
  const { state, go } = useApp()
  const a = state.config.agents.find(x => x.id === id)
  useEffect(() => { if (!a) go('') }, [a])
  return a ? <AgentForm key={id} agent={a} /> : null
}
