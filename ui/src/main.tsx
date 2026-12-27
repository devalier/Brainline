import '@fontsource-variable/instrument-sans'
import '@fontsource-variable/sora'
import { useCallback, useEffect, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { AgentPage, Connect } from './Agents'
import { call, Ctx, openAsks, useLive } from './api'
import './app.css'
import { Home } from './Home'
import { LinePage } from './LinePage'
import { KindPage, Log, Settings } from './Settings'
import type { Config } from './types'

const looks: [string, string][] = [['', 'Auto'], ['black', 'Black'], ['light', 'Light']]
const root = document.documentElement
const look = () => localStorage.getItem('look') ?? ''
if (look()) root.dataset.look = look()

function App() {
  const { state, online, set } = useLive()
  const [route, setRoute] = useState(location.hash.slice(2))
  const [picked, pick] = useState('')
  const [text, setText] = useState('')
  const [theme, setTheme] = useState(look())
  const t = useRef<ReturnType<typeof setTimeout>>(undefined)
  const now = useRef(state)
  now.current = state
  useEffect(() => { const f = () => { setRoute(location.hash.slice(2)); scrollTo(0, 0) }; addEventListener('hashchange', f); return () => removeEventListener('hashchange', f) }, [])
  const go = useCallback((to: string) => { location.hash = '/' + to }, [])
  const say = useCallback((s: string) => { setText(s); clearTimeout(t.current); t.current = setTimeout(() => setText(''), Math.max(4000, s.length * 70)) }, [])
  const save = useCallback(async (change: (c: Config) => void) => {
    const c = structuredClone(now.current!.config)
    change(c)
    try { await call('PUT', '/config', c); set(p => p && { ...p, config: c }); return true } catch (e) { say((e as Error).message); return false }
  }, [say, set])
  const needs = state?.lines.filter(l => !l.archived && openAsks(l).length).length ?? 0
  useEffect(() => { document.title = needs ? `(${needs}) Brainline` : 'Brainline' }, [needs])
  if (!state) return <p className="empty">{online ? 'Opening Brainline' : 'Brainline isn’t running. Start it in a terminal.'}</p>
  const [page, id] = route.split('/')
  const line = page === 'line' ? state.lines.find(l => l.id === id) : undefined
  const latest = state.lines.filter(l => !l.archived)
  const first = picked || (latest.find(l => openAsks(l).length) ?? latest.at(-1))?.id || ''
  return (
    <Ctx value={{ state, go, say, save }}>
      <nav><button className="brand" onClick={() => go('')}>Brainline</button><button aria-current={!page ? 'page' : undefined} onClick={() => go('')}>Objectives</button><button aria-current={page === 'log' ? 'page' : undefined} onClick={() => go('log')}>Log</button><button aria-current={page === 'settings' ? 'page' : undefined} onClick={() => go('settings')}>Settings</button>
        <button className="look" aria-label={'Colours: ' + looks.find(l => l[0] === theme)?.[1]} onClick={() => { const n = looks[(looks.findIndex(l => l[0] === theme) + 1) % 3][0]; setTheme(n); if (n) { root.dataset.look = n; localStorage.setItem('look', n) } else { delete root.dataset.look; localStorage.removeItem('look') } }}>{looks.find(l => l[0] === theme)?.[1]}</button></nav>
      {!online && <p className="offline" role="alert">Brainline has stopped. Start it again in a terminal. This page will reconnect by itself.</p>}
      {line ? <LinePage key={line.id} line={line} /> : page === 'agent' ? <AgentPage id={id} /> : page === 'connect' ? <Connect /> : page === 'settings' ? <Settings /> : page === 'kind' ? <KindPage key={id} id={id} /> : page === 'log' ? <Log /> : <Home picked={first} pick={pick} />}
      <div className="toast" role="status">{text && <p>{text}</p>}</div>
    </Ctx>
  )
}
createRoot(document.getElementById('root')!).render(<App />)
