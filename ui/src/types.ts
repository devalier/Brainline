// Generated from the Go types. To update: go test ./internal/server -run TestTypes -update

export interface Settings {
  maxRunning: number
  pick: string
  spendLimit: number
  maxMinutes: number
  maxRuns: number
}

export interface Agent {
  id: string
  name: string
  company: string
  type: string
  command: string
  args: string[]
  model: string
  baseUrl: string
  priceIn: number
  priceOut: number
  goodAt: string[]
  fit: number
  edit: string
  run: string
  net: string
  maxMinutes: number
  local: boolean
  useEnvKey: boolean
  thinking: boolean
  enabled: boolean
}

export interface Step {
  id: string
  name: string
  type: string
  skill: string
  instructions: string
  agents: string[]
  mode: string
  command: string
  onFail: string
  maxRetries: number
  askAfter: boolean
  doubleCheck: boolean
  lead: boolean
  main: boolean
  when: string
}

export interface Kind {
  id: string
  name: string
  color: string
  done: string
  words: string[]
  doubleCheck: boolean
  repeatMinutes: number
  steps: Step[]
}

export interface Config {
  version: number
  settings: Settings
  agents: Agent[]
  kinds: Kind[]
}

export interface Status {
  ready: boolean
  text: string
  version: string
}

export interface Spec {
  objective: string
  kindId: string
  kindName: string
  color: string
  done: string
  folder: string
  doubleCheck: boolean
  pick: string
  spendLimit: number
  repeatMinutes: number
  steps: Step[]
}

export interface Work {
  kind: string
  path: string
  repo: string
  sub: string
  source: string
  branch: string
  base: string
}

export interface Run {
  id: string
  step: string
  agent: string
  agentName: string
  billing: string
  round: number
  pass: number
  repo: string
  version: number
  queued: number
  started: number
  ended: number
  status: string
  verdict: string
  problems: string[]
  output: string
  error: string
  last: string
  actions: number
  reasoning: string
  in: number
  out: number
  cost: number
  costKnown: boolean
  planUse: string
  activity: [number, number][]
}

export interface Option {
  id: string
  label: string
}

export interface Ask {
  id: string
  kind: string
  step: string
  text: string
  detail: string
  options: Option[]
  note: boolean
  opened: number
  answered: number
  choice: string
  said: string
}

export interface Line {
  id: string
  seq: number
  created: number
  started: number
  ended: number
  status: string
  reason: string
  archived: boolean
  spec: Spec
  picks: Record<string, string[]>
  why: Record<string, string>
  at: string
  round: number
  nextAt: number
  work: Work
  chosen: string
  runs: Run[]
  asks: Ask[]
  notes: string[]
  spent: number
  extra: number
}

export interface State {
  config: Config
  status: Record<string, Status>
  keys: Record<string, boolean>
  lines: Line[]
  os: string
  dir: string
}

export interface Event {
  seq: number
  line: string
  ts: number
  type: string
  data: any
}

export interface RunDetail {
  run: Run
  events: Event[]
}

export interface File {
  name: string
  status: string
}
