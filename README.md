# Burrow Olympus

Separate Chrome profiles for you and your AI agents, on every computer you own. Native Mac and Windows apps, no account, no telemetry.

[עברית](README.he.md)

![Burrow Olympus](docs/mac.png)

- **Separate.** Each profile is its own Chrome, with its own folder and sign-ins. Your everyday Chrome is never touched.
- **Tidy.** A window you leave closes by itself after 5 minutes (or 10, 30, 60, never), with a countdown for the last 30 seconds. It is asked to close, never killed.
- **For agents.** Claude Code, Codex, Gemini CLI and any other MCP client can open a profile, work in it and close it.
- **On all your computers.** With [Tailscale](https://tailscale.com), open a profile on the desktop from the laptop, or let an agent here drive a browser there.

## Install

Download from [Releases](../../releases):

| | |
|---|---|
| Mac (14 or newer, Apple silicon and Intel) | `Burrow-Olympus-mac.zip` → move the app to Applications |
| Windows 10 / 11 | `Burrow-Olympus-windows.zip` → unpack both files to one folder, run `BurrowOlympus.exe` |

![On Windows](docs/windows.png)

You need Google Chrome. The builds are not signed with a paid certificate, so the first start needs one approval: on a Mac, *System Settings → Privacy & Security → Open Anyway*; on Windows, *More info → Run anyway*. If you prefer, [build it yourself](#build).

## AI agents

1. Turn on **Automation** in the profiles agents may use. All others stay invisible to them.
2. Press **AI agents** in the app and copy the line for your agent, or add this to any MCP client:

```json
{ "mcpServers": { "burrow": { "command": "/Applications/Burrow Olympus.app/Contents/Resources/burrow", "args": ["mcp"] } } }
```

The agent gets three tools: `list_profiles`, `open_profile`, `close_profile`. Opening returns a DevTools endpoint that Playwright, Puppeteer, browser-use and similar tools can use:

```js
const browser = await chromium.connectOverCDP(wsEndpoint)
const page = await browser.contexts()[0].newPage()
```

When the agent's session ends, everything it opened is closed.

Without MCP, the same tool works from any script. It opens the profile, runs your command and closes the profile when the command ends:

```bash
burrow run shop -- python agent.py          # gets BURROW_CDP_URL and BURROW_WS_ENDPOINT
burrow run shop --on office-pc -- node task.js
```

`burrow` is in `Burrow Olympus.app/Contents/Resources` on a Mac and beside the app on Windows. On Linux, build it from `agent/` and use it without the app.

## Your other computers

Install Tailscale and Burrow Olympus on each one, signed in to Tailscale as the same person, and turn on **Share this computer** where the profiles are. The computers find each other. Sharing keeps working when the app is closed, and starts again when you sign in.

**No answer** beside a computer means that sharing is off there, or that a firewall on either side holds Burrow back. Programs such as LuLu and Little Snitch ask once about every new program: allow `burrow`.

An automation profile that no agent has been connected to for the idle time closes by itself. One you opened from another computer yourself stays open until you close it.

## Security

A DevTools connection is full control of a signed-in browser. So:

- Automation and sharing are both **off** until you turn them on.
- On its own computer, a profile's automation port listens on `127.0.0.1` only. While it is open, any program running on that computer can use it.
- Sharing listens on the computer's Tailscale address only (port 9277), never on your local network or the internet.
- Every caller is checked with `tailscale whois`. Only devices signed in as the same person get in; devices shared with you, other members of your tailnet and tagged servers do not.
- Requests from web pages are refused, and every opened browser gets a new random address.
- Tailscale encrypts the traffic between the computers.

Found a hole? Please report it privately through *Security → Report a vulnerability*.

## Files

Everything is in `~/.burrow-olympus`: `profiles.json` (the list) and `profiles/` (the Chrome folders). Removing a profile from the list never deletes its folder. To use an existing profile folder, set `"folder"` for that profile in `profiles.json`.

## Build

Needs [Go](https://go.dev/dl/), and on a Mac also `xcode-select --install`.

```bash
./mac/build.sh                                          # dist/Burrow Olympus.app
powershell -ExecutionPolicy Bypass -File windows\build.ps1    # dist\windows
```

Tests: `Burrow --self-test`, `BurrowOlympus.exe --self-test report.txt`, `go test ./...` in `agent/`. With `--live-test` and `BURROW_LIVE=1` they also open and close a real Chrome on a temporary profile.

## Credits

The name and the idea come from Burrow, a profile app made by a friend. This is a separate program with its own code.

[MIT](LICENSE)
