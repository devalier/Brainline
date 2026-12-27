import { useLayoutEffect, useRef, useState } from 'react'
import { useNow } from './api'
import type { Line, Run, Step } from './types'

export function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null)
  const [w, set] = useState(0)
  const [h, setH] = useState(0)
  useLayoutEffect(() => {
    const e = ref.current
    if (!e) return
    const o = new ResizeObserver(() => { set(e.clientWidth); setH(e.clientHeight) })
    o.observe(e)
    set(e.clientWidth)
    setH(e.clientHeight)
    return () => o.disconnect()
  }, [])
  return [ref, w, h] as const
}

export interface Lane { key: string; runs: Run[] }
/** One lane per agent on a step, for the latest round. */
export function lanes(l: Line, s: Step): Lane[] {
  const runs = l.runs.filter(r => r.step === s.id && r.round === l.round).sort((a, b) => a.pass - b.pass || a.version - b.version)
  const keys = [...new Set(runs.map(r => r.agent))]
  const chosen = s.agents.length && (l.status === 'draft' || l.status === 'stopped') ? s.agents : (l.picks?.[s.id] ?? [])
  for (const p of chosen) if (!keys.includes(p) && !l.chosen) keys.push(p)
  if (!keys.length) keys.push('')
  return keys.map(key => ({ key, runs: runs.filter(r => r.agent === key) }))
}

interface Props { line: Line; steps: Step[]; edges: number[]; top: number; pitch: number; height: number; tall: number; loops?: boolean; at?: number }

/** The line itself: width is time, height is how much the agent is producing. */
export function Track({ line, steps, edges, top, pitch, height, tall, loops, at }: Props) {
  const live = line.runs.some(r => r.status === 'working')
  const clock = useNow(live && !at)
  const now = at ?? clock
  const all = steps.map(s => (s.type === 'you' || s.id === 'setup' ? [{ key: 'you', runs: [] }] : lanes(line, s)))
  const most = Math.max(1, ...all.map(a => a.length))
  const mid = top + ((most - 1) * pitch) / 2
  const laneY = (i: number, k: number) => mid + (k - (all[i].length - 1) / 2) * pitch
  const reached = Math.max(-1, ...steps.map((s, i) => (line.runs.some(r => r.step === s.id && r.round === line.round) || line.asks.some(a => a.step === s.id) || (s.id === line.at && line.status !== 'draft') || (s.id === 'setup' && line.started > 0) ? i : -1)))
  const pad = Math.min(24, ((edges[1] ?? 0) - (edges[0] ?? 0)) / 6)
  const seg = (i: number, pass: number) => {
    const n = Math.max(1, ...all[i].flatMap(l => l.runs.map(r => r.pass)))
    const x0 = edges[i] + pad, w = edges[i + 1] - edges[i] - pad * 2, gap = n > 1 ? 7 : 0
    const one = (w - gap * (n - 1)) / n
    return [x0 + (pass - 1) * (one + gap), one] as const
  }
  const curve = (a: number, b: number, c: number, d: number) => `M${a} ${b}C${(a + c) / 2} ${b} ${(a + c) / 2} ${d} ${c} ${d}`
  const out = []
  for (let i = 0; i < steps.length; i++) {
    const a = edges[i], b = edges[i + 1], s = steps[i], isYou = s.type === 'you'
    const on = i <= reached, past = i < reached || line.status === 'done'
    const asked = line.asks.some(q => !q.answered && q.step === s.id)
    all[i].forEach((lane, k) => {
      const y = laneY(i, k), id = `${i}-${k}`
      out.push(<path key={'f' + id} className="faint" d={`${curve(a, mid, a + pad, y)}L${b - pad} ${y}${curve(b - pad, y, b, mid).replace('M', 'L')}`} />)
      if (!on) return
      out.push(<path key={'i' + id} className="solid" d={curve(a, mid, a + pad, y)} />)
      if (isYou || s.id === 'setup') {
        const m = (a + b) / 2
        if (asked) out.push(<path key={'y' + id} className="solid" d={`M${a + pad} ${y}H${m - 9}`} />, <circle key={'r' + id} className="ring" cx={m} cy={y} r={8} />)
        else if (past) out.push(<path key={'y' + id} className="solid" d={`M${a + pad} ${y}H${b}`} />, isYou && <circle key={'d' + id} cx={m} cy={y} r={6} />)
        return
      }
      let end = a + pad
      lane.runs.forEach(r => {
        const [x, w] = seg(i, r.pass)
        if (x > end + 1) out.push(<path key={'g' + r.id} className="solid" d={`M${end} ${y}H${x}`} />)
        const { d, x1 } = wave(r, x, w, y, tall, now)
        out.push(<path key={'a' + r.id} className="area" d={`${d}L${x1} ${y}L${x} ${y}Z`} />, <path key={'w' + r.id} className="solid" d={d} />)
        const q = line.asks.some(z => !z.answered && z.step === r.step && r.status !== 'done')
        if (r.status === 'working') out.push(<circle key={'h' + r.id} className={q ? 'ring' : 'glow'} cx={x1} cy={y} r={q ? 6 : 4} />)
        else if (r.status === 'queued') out.push(<circle key={'h' + r.id} className="hollow" cx={x} cy={y} r={3.5} />)
        else if (r.status === 'failed' || r.status === 'stopped') out.push(<path key={'h' + r.id} className="bar" d={`M${x1} ${y - 8}V${y + 8}`} />)
        else if (r.verdict === 'fail') out.push(<circle key={'h' + r.id} className="hollow" cx={x1} cy={y} r={4.5} />)
        end = x1
      })
      const last = lane.runs.at(-1)
      if (last?.status === 'done' && (past || steps[i + 1]?.when === 'fail')) out.push(<path key={'o' + id} className="solid" d={`M${end} ${y}H${b - pad}${curve(b - pad, y, b, mid).replace('M', 'L')}`} />)
    })
    out.push(<circle key={'n' + i} cx={a} cy={mid} r={3} opacity={on ? 1 : 0.35} />)
    // A failed check sends the work back: show that road.
    const back = steps.findIndex(x => x.id === s.onFail)
    if (loops && back >= 0) {
      const fails = [...new Set(all[i].flatMap(l => l.runs.filter(r => r.verdict === 'fail').map(r => r.pass)))]
      const low = Math.max(laneY(i, all[i].length - 1), laneY(back, all[back].length - 1)) + 22 + steps.slice(0, i).filter(x => x.onFail).length * 13
      const road = (x: number, to: number) => `M${x} ${laneY(i, all[i].length - 1) + 6}V${low - 8}Q${x} ${low} ${x - 8} ${low}H${to + 8}Q${to} ${low} ${to} ${low - 8}V${laneY(back, all[back].length - 1) + 7}m-4 6l4-6l4 6`
      if (!fails.length) {
        const [x, w] = seg(i, 1), [t, tw] = seg(back, 1)
        out.push(<path key={'b' + i} className="road" d={road(x + w / 2, t + tw / 2)} />)
      }
      fails.forEach(p => {
        const f = all[i].flatMap(l => l.runs).filter(r => r.pass === p).at(-1)!
        const next = all[back].flatMap(l => l.runs).find(r => r.queued >= f.ended)
        if (!next) return
        const [x, w] = seg(i, p), [t] = seg(back, next.pass)
        out.push(<path key={'b' + i + p} className="solid thin" d={road(x + w, t)} />)
      })
    }
  }
  return <svg className="track" width={edges.at(-1)} height={height} aria-hidden="true">{out}</svg>
}

function wave(r: Run, x: number, w: number, y: number, tall: number, now: number) {
  if (!r.started) return { d: `M${x} ${y}`, x1: x }
  const took = Math.max(0.5, ((r.ended || now) - r.started) / 1000)
  const px = w / (r.ended ? took : Math.max(took * 1.25, 25))
  const x1 = Math.min(x + w, x + took * px)
  const pts = r.activity.filter(p => p[0] <= took).map(p => [Math.min(x1, x + p[0] * px), y - Math.min(1, Math.sqrt(p[1] / 1800)) * tall])
  // Come down to the line wherever nothing was produced for a while.
  const step = r.activity.length > 1 ? Math.max(1, Math.min(...r.activity.slice(1).map((p, i) => p[0] - r.activity[i][0]))) : 1
  const full: number[][] = [[x, y]]
  r.activity.forEach((p, i) => {
    if (!pts[i]) return
    if (i && p[0] - r.activity[i - 1][0] > step * 2.5) full.push([Math.min(x1, x + (r.activity[i - 1][0] + step) * px), y], [Math.min(x1, x + (p[0] - step) * px), y])
    full.push(pts[i])
  })
  full.push([x1, y])
  let d = `M${x} ${y}`
  for (let i = 1; i < full.length; i++) {
    const [a, b] = full[i - 1], [c, e] = full[i]
    d += `Q${a} ${b} ${(a + c) / 2} ${(b + e) / 2}`
  }
  return { d: d + `L${x1} ${y}`, x1 }
}
