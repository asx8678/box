# box

`box` runs any installed Linux program inside a [bubblewrap](https://github.com/containers/bubblewrap) sandbox, limited to the folder you run it in. It's built for Ubuntu on WSL2, and works on other Linux distributions too.

```
cd ~/code/my-project
box kiro-cli
```

The first time, the editor asks what the program may use. Choose **Save & run** to start it now, or **Save only** to keep the profile without launching. With one saved profile, `box kiro-cli` starts straight away. Review the network switch before saving. Kiro CLI and Kiro Crew start with it **on**.

With networking off or on, `bwrap` replaces the box process and takes over the terminal. For a restricted network, box stays alive to run the proxy until the program exits.

On a terminal, box first prints one line saying what it starts and how, which stays in the scrollback:

```
 ✻ box  kiro-cli · profile default · network on · project read-write
```

After the editor or picker, box displays the launch line for about two seconds. Press Ctrl+C during that pause to cancel the launch. `--no-tui` or redirected stderr suppresses the launch line. Errors and warnings still go to stderr.

CI runs the Linux tests on Ubuntu 24.04 amd64 and arm64. Windows interop, VM sockets and a real Kiro session need [separate WSL2 checks](docs/m6-runbook.md). See [the decision log](docs/decisions.md) for the results so far.

## Install

On Ubuntu or Ubuntu on WSL2, install bubblewrap. Run box as your regular user.

```sh
sudo apt update
sudo apt install bubblewrap
```

### Build from source

Install [Go 1.27 or newer](https://go.dev/doc/install) and check that `go version` reports the expected version. Run these commands in the Linux filesystem.

```sh
sudo apt install git make
git clone https://github.com/asx8678/box.git
cd box
go version
make install
export PATH="$HOME/.local/bin:$PATH"
box --doctor
```

To keep the command on your PATH, put the `export` line in your shell's startup file if needed. `make install PREFIX="$HOME/Box App"` installs to a different prefix. Add its `bin` directory to PATH instead. On native Ubuntu, `box --doctor` explains the AppArmor step if user namespaces are blocked.

### Install a prebuilt binary

For [releases](https://github.com/asx8678/box/releases) that include binaries, download `SHA256SUMS` and the matching Linux file into the same empty directory. Use `box-linux-amd64` for `x86_64` or `box-linux-arm64` for `aarch64`. From that directory, on Ubuntu, run the following in Bash.

```bash
(
  set -eo pipefail
  case "$(uname -m)" in
    x86_64) binary=box-linux-amd64 ;;
    aarch64) binary=box-linux-arm64 ;;
    *) echo "Unsupported architecture" >&2; exit 1 ;;
  esac
  grep "  ${binary}$" SHA256SUMS | sha256sum --check -
  install -Dm755 "$binary" "$HOME/.local/bin/box"
  "$HOME/.local/bin/box" --doctor
)
export PATH="$HOME/.local/bin:$PATH"
```

To uninstall the default installation, remove `~/.local/bin/box`. Profiles and private homes remain available for a later installation.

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

Put box's flags **before** the program name. Empty option values and conflicting operations fail with exit code 125. Everything after the program name, including empty arguments, goes to the program untouched.

| Command | What it does |
| --- | --- |
| `box kiro-cli` | Run with this folder's profile, or the only one. The editor opens if there's none yet, and a picker if there are several |
| `box -p online kiro-cli` | Run with the profile `online` and remember it in this folder |
| `box -n online kiro-cli` | Create `online` in the editor, starting from `default` if it exists |
| `box -n online --no-tui kiro-cli` | Save the preset as `online` and run the program without the editor |
| `box -e kiro-cli` | Edit the selected profile, then choose whether to launch |
| `box --dry-run kiro-cli` | Preview the sandbox and command without launching the program |
| `box -l` | List programs and their profiles |
| `box --blocked` | Browse the hosts restricted networks blocked lately, and allow them from the list (`--here`: only those blocked in this folder) |
| `box --allow HOST kiro-cli` | Allow a host in the program's profile. A box that is running picks it up at its next try |
| `box --allow HOST --here` | Allow it in this folder, for every program run here |
| `box --allow-group npm --here` | The same for a whole group: one of box's, or one of your own |
| `box --disallow HOST kiro-cli` | Take a host back from the profile; `--here` from this folder, `--disallow-group` for a group |
| `box --unmute HOST` | Report a muted host again when it is blocked |
| `box --net-log` | Show recent allowed, blocked and failed connections |
| `box --delete-profile online kiro-cli` | Delete just `online` and its remembered folder selections |
| `box -r kiro-cli` | Delete all profiles and folder selections for Kiro CLI |
| `box --doctor` | Check bubblewrap, the kernel and WSL |

Both deletion commands ask separately about private homes. Add `-y` to skip prompts and **keep** those homes. With `--no-tui`, deletion requires `-y`.

`--dry-run` shows a preview for inspection. The running sandbox may need file descriptors or a proxy socket that box supplies at launch. An explicit **Save & preview** in the editor writes the profile. A scripted `--dry-run -n NAME --no-tui` leaves the preset unsaved.

Exit codes:
- the program's own code, or 128+N if a signal killed it;
- 125 for box's own errors (nothing ran);
- 126 when the program can't run, or is a Windows program;
- 127 when it isn't found.

## Profiles

Profiles are TOML files in `~/.config/box/profiles/<program>/<name>.toml`. That folder is never visible inside a sandbox, so a program can't change its own permissions. Each profile gets a private home folder in `~/.local/share/box/homes/<program>/<name>/`.

Box saves changes from concurrent terminals under a short lock. If someone changed the same profile while you were editing it, the editor keeps your changes on screen. Save them under a new name or reopen the original to see the latest settings. **Save only** leaves this folder's selection unchanged.

The generic preset and shells start with a read-write project and networking off. The `kiro-cli` and `kirocrew` presets enable networking and preselect program-specific folders and tools.

A profile can also list `tools`, other commands the program runs (such as `kiro-cli`, `node` or `uvx` for MCP servers). Box mounts their install folders read-only, like the program's own. Program folders are always read-only outside the project, so a boxed program can't rewrite itself or its tools. AppImages are extracted to `/tmp` instead of mounted with FUSE, and snaps are refused, because they can't start inside a sandbox. The editor suggests existing folders named after the program, such as `~/.<name>` and `~/.config/<name>`.

## Allowing what a restricted network blocked

After a restricted run, box reports blocked requests and suggests ways to allow them. In `box --net-log`, `allowed` means the proxy connected, `blocked` means a network rule refused the request, and `failed` means DNS or the connection failed. Only blocked requests appear in the summary and browser.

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

A setting on `~/code` reaches every project below it. Removing the same entry in a child folder leaves the parent rule in effect. `--disallow` reports the remaining folder source, including matching groups and wildcards. These settings are kept here and not in the project, because a boxed program can write the project and would otherwise allow itself more. A folder is known by its path, so a project that moves needs its entry moved too.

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
make test-wsl      # WSL2 with Windows interop, writes bin/wsl2-check.log
make checksums     # cross-compile both Linux binaries and create bin/SHA256SUMS
./scripts/m6-check.sh   # 10 quick checks against real bwrap (Linux/WSL)
```

The Linux suite uses local HTTP and HTTPS servers. Set `BOX_E2E_INTERNET=1` for the optional public internet checks. Set `BOX_E2E_REQUIRED=1` to fail if bubblewrap, curl, Python 3 or pseudo-terminals are unavailable. To exercise an existing executable, set `BOX_E2E_BINARY` to its absolute path.

CI tests the release build on each native architecture, then packages both binaries and `SHA256SUMS` together in a `box-<commit>` artifact. Before publishing a release, follow the [WSL2 runbook](docs/m6-runbook.md) on that commit. Publishing a GitHub release triggers the same tests and attaches the verified binaries and checksums to that release. Pushes and pull requests only produce CI artifacts.

Real-program checks (Kiro CLI, Kiro Crew, Node, Burrito) are in [docs/m6-runbook.md](docs/m6-runbook.md); the restricted network's design is in [docs/v2-network-design.md](docs/v2-network-design.md).

The design is in [docs/architecture.md](docs/architecture.md), and the corrections and milestones are in [docs/implementation-plan.md](docs/implementation-plan.md).
