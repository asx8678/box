# box

`box` runs any installed Linux program inside a [bubblewrap](https://github.com/containers/bubblewrap) sandbox, limited to the folder you run it in. It's built for Ubuntu on WSL2, and works on other Linux distributions too.

```
cd ~/code/my-project
box kiro-cli
```

The first time, a one-screen editor (mouse or keyboard) asks what the program may use and saves the answers as a profile. After that, `box kiro-cli` starts straight away. box then replaces itself with `bwrap`, so nothing of box keeps running and the program gets the terminal directly.

On a terminal, box first prints one line saying what it starts and how, which stays in the scrollback:

```
 ✻ box  kiro-cli · profile default · network on · project read-write
```

After the editor or the picker it holds that line for about two seconds under "launching kiro-cli in the sandbox", so the hand-over is seen; Ctrl+C during the hold stops box before anything runs. `--no-tui`, or a redirected stderr, keeps box quiet.

> **Status:** milestones 1–6 of [the implementation plan](docs/implementation-plan.md) are written, and the unit tests pass. The end-to-end tests with real bubblewrap (`make test-linux`) run in CI on Ubuntu 24.04 amd64 and arm64 and pass there; the WSL-only vsock test is skipped outside WSL. Open choices are in [docs/decisions.md](docs/decisions.md).

## Install

```
sudo apt install bubblewrap
make install                             # builds bin/box and installs it to ~/.local/bin/box
box --doctor                             # checks bubblewrap and this machine
```

`make install PREFIX=/usr/local` installs elsewhere; `make build-linux` cross-compiles amd64 and arm64 binaries from any machine. On WSL no other setup is needed. On native Ubuntu 24.04 or later, `box --doctor` explains the AppArmor step if user namespaces are blocked.

## What the program can see

| | |
| --- | --- |
| Read-write | the project folder, the profile's private home, the folders you tick as read-write |
| Read-only | `/usr` and the system files programs need (certificates, DNS, time zone), the program's own install folder, the folders you tick as read-only |
| Hidden | your real home, `~/.ssh`, other projects, box's own settings, `/run/user`, Windows drives and Windows interop |
| Environment | rebuilt from scratch: `HOME`, `PATH`, the terminal and locale, and only the variables you tick |
| Network | off, on, or restricted to named hosts, per profile; `--net` / `--no-net` for one run |

Also:
- Git's folder stays read-only inside a read-write project, so a boxed program can't plant a hook or setting that runs the next time you use git. `protect_git` under `[workdir]` chooses how much:
  - `"full"` (the default): all of `.git`. The program can read history but can't commit. A project with no repository gets an empty read-only `.git`, so the program can't `git init` one; box leaves that empty folder in the project.
  - `"hooks"`: only `.git/config` and `.git/hooks`, so the program can commit. Profiles from before this setting load as `"hooks"`.
  - `"off"`: nothing.

  Repositories nested in the project (to 4 folders deep) and submodules are protected the same way. One the program creates itself in a subfolder can't be: run git in such a folder only after checking it. In `"hooks"` mode `config.worktree`, `commondir` and the config and hooks of submodules not yet checked out (under `.git/modules`) are protected too. Where a git folder has no `commondir` file, box creates one containing `.` (git's own default) and leaves it there, so the program can't write one that points git at another config.
- box checks the folders it mounts before bwrap starts. A second box running at the same time in the same read-write project could swap a symlink in that gap, so don't run a box on a project another box is already writing.
- box refuses read-write access to folders on your `PATH`, shell startup files, `~/.ssh` and box's own settings, and it never mounts Docker or other daemon sockets.
- box refuses to run a Windows program (`.exe` or anything under `/mnt/c`), because it would run outside Linux.

## Usage

```
box [flags] <program> [program args...]
```

box's flags go **before** the program name; everything after it goes to the program untouched.

| Command | What it does |
| --- | --- |
| `box kiro-cli` | Run with this folder's profile, or the only one. The editor opens if there's none yet, and a picker if there are several |
| `box -p online kiro-cli` | Run with the profile `online` |
| `box -n online kiro-cli` | Create the profile `online` in the editor, then run |
| `box -n online --no-tui kiro-cli` | Save the preset as `online` without the editor (for scripts) |
| `box -e kiro-cli` | Edit the profile that would be used, then run |
| `box --dry-run kiro-cli` | Print the exact `bwrap` command instead of running it |
| `box -l` | List programs and their profiles |
| `box --blocked` | Browse the hosts restricted networks blocked lately, and allow them from the list (`--here`: only those blocked in this folder) |
| `box --allow HOST kiro-cli` | Allow a host in the program's profile. A box that is running picks it up at its next try |
| `box --allow HOST --here` | Allow it in this folder, for every program run here |
| `box --allow-group npm --here` | The same for a whole group: one of box's, or one of your own |
| `box --disallow HOST kiro-cli` | Take a host back from the profile; `--here` from this folder, `--disallow-group` for a group |
| `box --unmute HOST` | Report a muted host again when it is blocked |
| `box --net-log` | Show what restricted networks allowed and blocked lately |
| `box -r kiro-cli` | Delete the program's profiles and folder memory; asks separately about its private home |
| `box --doctor` | Check bubblewrap, the kernel and WSL |

Exit codes:
- the program's own code, or 128+N if a signal killed it;
- 125 for box's own errors (nothing ran);
- 126 when the program can't run, or is a Windows program;
- 127 when it isn't found.

## Profiles

Profiles are TOML files in `~/.config/box/profiles/<program>/<name>.toml`. That folder is never visible inside a sandbox, so a program can't change its own permissions. Each profile gets a private home folder in `~/.local/share/box/homes/<program>/<name>/`.

Any program starts from the same default: project read-write, network off, nothing else. A profile can also list `tools`, other commands the program runs (such as `kiro-cli`, `node` or `uvx` for MCP servers); box mounts their install folders read-only, like the program's own. Program folders are always read-only outside the project, so a boxed program can't rewrite itself or its tools. AppImages are extracted to `/tmp` instead of mounted with FUSE, and snaps are refused, because they can't start inside a sandbox. The editor suggests existing folders named after the program, such as `~/.<name>` and `~/.config/<name>`. Presets pre-fill `kiro-cli`, `kirocrew` and the shells.

## Allowing what a restricted network blocked

After a restricted run, box says what it blocked and names the two commands below.

- `box --blocked` lists the blocked hosts, newest first: how often, by which profile, in which folder and why. On a terminal it is a screen where one key allows the host (`a`), every name under its domain such as `*.example.com` (`w`), or the whole group it belongs to such as npm (`g`; the screen says first what the whole group reaches). Tab chooses where: in the folder it was blocked in, or in the profile that asked. `m` mutes a host: it stays blocked and is no longer reported. `u` undoes the last change made on the screen. Piped, or with `--no-tui`, the same list is a table, followed by the muted hosts.
- `w` never offers a domain where anyone can get a name: not `*.co.uk`, and not hosts of other people's sites such as `*.github.io` or `*.s3.amazonaws.com` (box uses the Public Suffix List). Such a wildcard can still be typed under Custom, except a registry's own such as `*.co.uk`, and box says what it reaches.
- `box --allow HOST <program>` allows one host in the program's profile, and `box --allow HOST --here` in this folder. `--allow-group NAME` does the same for a group. A pasted URL is fine: box keeps only the host. `--here` is refused in your home folder and in `/`, where it would cover every project. `box --disallow` and `--disallow-group` take a host or group back, and `box --unmute HOST` reports a muted host again.
- `box -e <program>` offers the same hosts under **Blocked lately**.

A box that is running follows these changes, so the program's next try gets through without a restart. Only the allowed list is followed: switching the network off or on needs a new run.

A host allowed from the list of blocked ones, by a key, a click or `--allow`, is kept apart from the hosts you type under Custom (as `public` under `[allow]` in the profile). Its name came from the program, so it may not resolve to a private address. A host that was blocked for resolving into a private network is shown but not allowed that way: to reach a server on your own network, type its name under Custom in `box -e <program>`, or put it in a group of your own.

### Groups of your own, and what a folder allows

Two more files in `~/.config/box/`, which no sandbox can see, add to what restricted profiles allow.

`network.toml` holds named groups of your own. box only reads this file.

```toml
[[group]]
id = "company"
label = "Company"        # optional
hosts = ["wiki.corp.example", "*.internal.example.com", "registry.example.com:8443"]
```

A group is off until a folder turns it on. You typed its hosts, so like Custom hosts they may be on your own network.

`network-folders.toml` holds what each folder allows on top of the profile, for every restricted program run in it or below it: groups (box's or your own) and hosts. `box --allow … --here` and `box --blocked` write it. You can edit it too, but box rewrites it whole, so comments in it aren't kept.

```toml
mute = ["telemetry.example.com"]    # still blocked, no longer reported

[folder."~/code/shop"]
groups = ["company", "npm"]
hosts  = ["api.stripe.com"]         # allowed from the blocked list: public addresses only
```

A setting on `~/code` reaches every project below it. These settings are kept here and not in the project, because a boxed program can write the project and would otherwise allow itself more. A folder is known by its path, so a project that moves needs its entry moved too.

`box --dry-run` shows the whole list a run would get and where each part comes from. A mistake in either file stops restricted runs, with a message naming the file; other runs don't read them.

## Colours

box's screens follow the terminal's background: each asks the terminal for it and picks a dark or a light palette. `BOX_THEME=dark` or `BOX_THEME=light` fixes the palette, for a terminal that doesn't answer; `BOX_THEME=auto` (or none) follows the terminal. With `NO_COLOR` set there are no colours, and the chosen half of a switch shows in brackets, `[read-write]`. When box starts a program without showing a screen first, the grey of its one-line summary is the terminal's own dimmed colour. There are no other themes, and colours can't be set one by one.

## Known limits

- **Network on** means the whole network: the internet, your LAN, the Windows host on WSL and local services.
- **Network restricted** limits a program to its own servers, plus the documentation sites, package registries (npm, PyPI, crates.io, Go modules, Maven Central) and services (GitHub, AWS, Azure DevOps) you tick, plus the custom domains or IP addresses you add. The box gets no network of its own. Its only way out is a proxy that box runs on the host while the program runs. Programs reach it through the standard proxy variables, which box sets (`HTTPS_PROXY`, `ALL_PROXY`, and `NODE_USE_ENV_PROXY` for Node.js); a program that ignores them gets no network at all.
  - The proxy checks the host *name*, then resolves it on the host. A name from box's lists, or one you allowed from the list of blocked hosts, that resolves to a private address (your LAN, the WSL host) is refused, so it can't lead into your network; a custom host you typed, or one in a group of your own, may, for a company server.
  - TCP only: HTTP/3 falls back to TCP, and git over SSH, UDP and address ranges aren't supported yet.
  - After the program exits, box says what was blocked; [Allowing what a restricted network blocked](#allowing-what-a-restricted-network-blocked) says how to let it through. `box --net-log` shows the recent log (in `~/.local/state/box/net.log`).
- **Ctrl+C** can end the whole box, not just the program, when the program isn't a full-screen app: bwrap passes the signal on and then stops the sandbox. Full-screen programs and shells aren't affected. `init = true` under `[sandbox]` in a profile runs the program under box's own small init, which gives it the terminal so Ctrl+C reaches only the program (Ctrl+Z is then ignored).
- **No GPU** inside the box on WSL.
- **Terminal injection** is blocked by current kernels, including WSL's. On kernels that still allow it (before Linux 6.2, such as Debian 12) box blocks it with a seccomp filter. On WSL the same filter blocks the VM's sockets to the Windows host (`AF_VSOCK`).
- **Abstract Unix sockets** (an X11 server's, for example) are reachable with network on. On Linux 6.12 or later, `landlock = true` under `[sandbox]` blocks them.

## Development

```
make test          # quick unit tests, run anywhere (macOS included)
make test-linux    # every test, uncached; on Linux/WSL that includes the end-to-end tests with real bwrap
make vet
./scripts/m6-check.sh   # 10 quick checks against real bwrap (Linux/WSL)
```

Real-program checks (Kiro CLI, Kiro Crew, Node, Burrito) are in [docs/m6-runbook.md](docs/m6-runbook.md); the restricted network's design is in [docs/v2-network-design.md](docs/v2-network-design.md).

The design is in [docs/architecture.md](docs/architecture.md), and the corrections and milestones are in [docs/implementation-plan.md](docs/implementation-plan.md).
