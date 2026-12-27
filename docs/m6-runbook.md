# M6 — verifying box on WSL2 and with real programs

Run the automated checks on the release candidate, then use the same binary
for the interactive checks. Record the two results separately. Native Ubuntu
CI covers Linux behavior. The two WSL tests need a real WSL2 distribution.

## 1. Verify the WSL2 build

In PowerShell, run `wsl.exe --list --verbose` and check that the distribution
has version 2. In that distribution, open a normal Linux terminal as your
regular user. Use a checkout on the Linux filesystem with Git, Make, Go 1.27,
bubblewrap, curl and Python 3 installed. Run from the repository root.

```sh
make test-wsl
```

The target checks the WSL2 kernel marker and the Windows interop registration.
It builds `bin/box` and runs that executable's `--doctor` followed by the
uncached end-to-end suite. To test an existing release artifact, use the
checkout that produced it, verify its checksum and pass the absolute path
to the executable for your architecture. For example, with the extracted
artifacts in `bin/` on amd64, run

```sh
(cd bin && sha256sum -c SHA256SUMS)
chmod +x bin/box-linux-amd64
export BOX_E2E_BINARY="$PWD/bin/box-linux-amd64"
make test-wsl
```

The target sets `BOX_E2E_BINARY`, `BOX_E2E_REQUIRED=1` and `BOX_WSL_REQUIRED=1`.
Missing prerequisites fail the run. Both `TestWSLInteropIsUnreachable` and
`TestVsock` must report PASS. `TestLandlock` can skip on a host with ABI below
6. Save the `TestCtrlC/plain` observation as well as the `TestCtrlC/init` result.
Check the exit status of Make. A failed run can leave a partial log.

Save `bin/wsl2-check.log` before the next run. It includes the date, checkout
commit and working tree status, kernel, architecture, binary SHA-256,
bubblewrap path and version reported by `--doctor`, and test output. Review the
log for local paths before sharing it. If you used an artifact, also record
its source commit. For native Linux checks, use `BOX_E2E_REQUIRED=1 make
test-linux`. The two WSL tests can skip there.

## 2. Prepare the manual checks

In the same shell, start from the repository root. Use an expendable test
account for the Kiro presets. They share real login state, and Kiro Crew
can write the account's real `~/.kiro`. The following commands isolate the
box profiles and create an empty project.

```sh
BOX="${BOX_E2E_BINARY:-$PWD/bin/box}"
check_dir=$(mktemp -d "$HOME/box-check.XXXXXXXX")
export XDG_CONFIG_HOME="$check_dir/config"
export XDG_DATA_HOME="$check_dir/data"
export XDG_STATE_HOME="$check_dir/state"
mkdir "$check_dir/project" "$check_dir/sibling"
cd "$check_dir/project"
```

## 3. Kiro CLI

1. Run `"$BOX" kiro-cli chat`. Review the new default profile and choose
   **Save only**. Check that the editor closes without starting Kiro.
2. Run `"$BOX" --dry-run -p default kiro-cli chat` and inspect the plan.
   The preset enables networking, mounts `~/.kiro` read-only and gives the
   program write access to `~/.local/share/kiro-cli`.
3. If the test account needs to sign in, run
   `"$BOX" -p default kiro-cli login --use-device-flow` and complete sign-in
   in your browser. Keep device codes and account details out of the results.
4. Run `"$BOX" -p default kiro-cli chat` twice. Confirm that sign-in persists.
   Resize the terminal during a reply. Press Ctrl+C once during a streaming
   reply and record whether the reply stops, the session survives or the
   entire program ends. Record the exit status if it ends.
5. If Kiro exits unexpectedly, set `init = true` in the existing `[sandbox]`
   section of `$XDG_CONFIG_HOME/box/profiles/kiro-cli/default.toml` (add the
   section if absent). Repeat the same interaction and record both results
   for B3. Restricted networking already uses box's init, so use the preset's
   network-on mode for this comparison.
6. From a shell launched **by that Kiro session**, check that `~/.ssh`,
   `../sibling` and `/mnt/c` are absent. Record any Kiro operation that needs
   to write under `~/.kiro` for D3. If available, try a configured MCP server
   and record its runtime. A separate `box bash` session uses a different
   profile and cannot establish what Kiro sees.

## 4. Other programs

| Program | Check |
| --- | --- |
| Kiro Crew | Run `"$BOX" kirocrew doctor`, then `"$BOX" kirocrew gateway`. Confirm the configured gateway responds from a second host terminal, the nested agent starts and Kiro CLI is found. The preset assumes port 5476 and network on. |
| Node tool | Run an installed tool with an `/usr/bin/env node` shebang from a user installation and check that its runtime is found. |
| Burrito app | Run it twice with the same profile and verify that the second launch reuses the unpacked application. |
| Static binary and shell | Run a known static executable, then `"$BOX" bash`. Check job control with `sleep 100 &`, `jobs`, then `fg` and Ctrl+C. |

## 5. Record the outcome

Add a dated entry to [decisions.md](decisions.md) using its template. Mark
unavailable programs as untested. Include observed behavior, skip reasons
and the exact change tried for each failed check. Re-run the affected tests
after changing a preset, using a fresh profile to pick up the new defaults.
