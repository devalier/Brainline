# Brainline

Set an objective. A team of AI agents works on it, step by step, along a line you can watch from left to right.

- **Unlimited lines.** Each objective has its own line. Lines run at the same time.
- **Your agents.** Use the subscriptions you already have (Claude Code, Codex, Antigravity), any API, models on your own computer, or your own program.
- **Everything is yours to change.** Agents, steps, kinds of work, limits. All on screen, saved in one plain file you can share.
- **Double-check.** One switch. Another agent challenges the work and a third one judges it. Failed work goes back.
- **You decide.** Agents work in a private copy. Your folder changes only when you accept.
- **Everything is logged.** Every action, all the reasoning an agent shares, and every cost. Search it or replay it.

Ordinary code moves the work from step to step, not an AI.

## Start

You need [Go](https://go.dev/dl/) and [git](https://git-scm.com).

```sh
git clone https://github.com/devalier/Brainline.git
cd Brainline
go run . -practice   # try it with free stand-in agents
go run .             # use your own agents
```

Brainline opens in your browser at http://localhost:4747. `go build .` makes a single program you can keep.

## Connect your agents

| Agent | What to do first |
| --- | --- |
| Claude Code | Install it and sign in once by running `claude` |
| Codex | Install it and run `codex login` |
| Antigravity | Install it and sign in once by running `agy` |
| Ollama, LM Studio | Start it and download a model |
| Any API | Have your key ready |

Claude Code runs commands inside a safe area. On Linux and WSL that needs `bubblewrap` and `socat` (Arch and Omarchy: `sudo pacman -S --needed bubblewrap socat`. Ubuntu and Debian: `sudo apt install bubblewrap socat`). Windows without WSL has none, so there you choose in the agent's settings whether it may run commands.

Then open **Connect an agent**. Brainline starts the official app you are signed in to. It never sees your login. API keys stay in one file on your computer that only you can read, and are never shown, logged or exported.

Check that your plan's terms allow this kind of use. An API key always works instead.

## What agents may do

You set for each agent whether it may change files, run commands and use the web. API and local models can ask you each time. The installed apps use their own safe area for commands. A command you connect yourself runs with your full access.

An API or local model that is allowed to run commands runs them as you, with no safe area. Choose "Ask me each time" unless you trust it.

## Files

Everything is in `~/.brainline`: `config.json` (your setup), `keys.json` (your keys), `brainline.db` (the log) and `work` (the private copies). Brainline doesn't delete old work, so clear that folder when you no longer need it.

## Change Brainline

`internal/engine` decides, `internal/agent` talks to agents, `internal/server` and `ui` show it.

```sh
go test ./...
cd ui && npm install && npm run build   # after changing the screens
```

## Licence

[AGPL-3.0](LICENSE)
