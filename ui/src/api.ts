import { createContext, useContext, useEffect, useState } from 'react'
import type { Agent, Config, Line, Run, Spec, State, Step } from './types'

export async function call<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const r = await fetch('/api' + path, {
    method,
    headers: { 'X-Brainline': '1', 'Content-Type': 'application/json' },
    body: method === 'GET' ? undefined : JSON.stringify(body ?? {}),
  })
  const v = await r.json().catch(() => ({ error: `Brainline answered ${r.status}` }))
  if (!r.ok) throw new Error(v.error || 'Something went wrong')
  return v as T
}
export const act = (id: string, what: string, body?: unknown) => call<{ id?: string }>('POST', `/lines/${id}/${what}`, body)

/** Everything comes from the engine. The screen only shows it and sends your choices. */
export function useLive() {
  const [state, set] = useState<State | null>(null)
  const [online, setOnline] = useState(true)
  useEffect(() => {
    const s = new EventSource('/api/stream')
    s.onopen = () => setOnline(true)
    s.onerror = () => setOnline(false)
    s.onmessage = e => {
      const m = JSON.parse(e.data) as { state?: State; line?: Line }
      if (m.state) set(m.state)
      else if (m.line) {
        const l = m.line
        set(p => p && { ...p, lines: p.lines.some(x => x.id === l.id) ? p.lines.map(x => (x.id === l.id && x.seq <= l.seq ? l : x)) : [...p.lines, l] })
      }
    }
    return () => s.close()
  }, [])
  return { state, online, set }
}

export interface App {
  state: State
  go: (to: string) => void
  say: (text: string) => void
  save: (change: (c: Config) => void) => Promise<boolean>
}
export const Ctx = createContext<App>(null!)
export const useApp = () => useContext(Ctx)

export function useNow(on: boolean) {
  const [n, set] = useState(Date.now())
  useEffect(() => {
    if (!on) return
    const t = setInterval(() => set(Date.now()), 500)
    return () => clearInterval(t)
  }, [on])
  return on ? Math.max(n, Date.now() - 500) : Date.now()
}

export const active = (s: Spec): Step[] => s.steps.filter(x => !(x.doubleCheck && !s.doubleCheck) && !(x.type === 'command' && !x.command))
export const openAsks = (l: Line) => l.asks.filter(a => !a.answered)
export const editable = (l: Line) => l.status === 'draft' || l.status === 'stopped'
export const uid = () => Math.random().toString(36).slice(2, 8)
export const slug = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40) || 'item'

export function phase(l: Line): string {
  const a = openAsks(l)[0]
  if (l.status === 'draft') return 'not started'
  if (l.status === 'done') return 'done'
  if (l.status === 'stopped') return 'stopped'
  if (l.status === 'resting') return 'next look at ' + time(l.nextAt)
  if (a) return a.kind === 'error' || a.kind === 'failing' ? 'stuck, needs you' : 'needs you'
  if (l.runs.some(r => r.status === 'working')) return 'working'
  return l.runs.some(r => r.status === 'queued') ? 'waiting for a free place' : 'getting ready'
}
export const time = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
export const when = (ms: number) => new Date(ms).toLocaleString([], { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' })
export function span(ms: number) {
  const s = Math.max(0, Math.round(ms / 1000))
  return s < 60 ? `${s} s` : s < 3600 ? `${Math.floor(s / 60)} min ${s % 60} s` : `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`
}
export const money = (v: number) => (v > 0 && v < 0.01 ? 'under $0.01' : '$' + v.toFixed(2))
export function runCost(r: Run) {
  if (r.billing === 'plan') return 'On your plan'
  if (r.billing === 'free') return 'Free'
  if (r.billing === 'unknown' || (!r.costKnown && r.in + r.out > 0)) return 'Cost unknown'
  return money(r.cost)
}
export function billing(a: Agent) {
  if (['claude', 'codex', 'antigravity'].includes(a.type)) return a.useEnvKey ? 'API key' : 'Your plan'
  if (a.type === 'practice' || a.local) return 'Free'
  if (a.type === 'command') return 'Cost unknown'
  return a.priceIn + a.priceOut ? `$${a.priceIn} in, $${a.priceOut} out per million` : 'Price not set'
}
export const skills: [string, string][] = [['plan', 'Plan'], ['build', 'Build'], ['check', 'Check'], ['research', 'Research'], ['create', 'Create'], ['analyse', 'Analyse'], ['write', 'Write'], ['operate', 'Operate'], ['watch', 'Watch']]
export const allSkills = (c: Config) => {
  const known = new Set(skills.map(s => s[0]))
  const more = [...c.agents.flatMap(a => a.goodAt), ...c.kinds.flatMap(k => k.steps.map(s => s.skill))].filter(s => s && !known.has(s))
  return [...skills, ...[...new Set(more)].map(s => [s, s[0].toUpperCase() + s.slice(1)] as [string, string])]
}
/** Splits options the way a terminal does, with quotes. */
export const split = (s: string) => [...s.matchAll(/"((?:\\.|[^"\\])*)"|'([^']*)'|(\S+)/g)].map(m => (m[1] !== undefined ? m[1].replace(/\\(["\\])/g, '$1') : (m[2] ?? m[3])))
export const join = (a: string[]) => a.map(x => (/^[^\s"']+$/.test(x) ? x : '"' + x.replace(/(["\\])/g, '\\$1') + '"')).join(' ')
