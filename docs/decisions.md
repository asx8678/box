# box — Decisions and verification records

## Current defaults

| Item | Behavior | Evidence still needed |
| --- | --- | --- |
| B3 · Ctrl+C | `[sandbox] init` defaults to false. A restricted network always starts box's init for its proxy bridge. | Compare the shell test and a streaming Kiro session on WSL2 before changing the preset. |
| S3 · Landlock | `[sandbox] landlock` defaults to false. When selected, it applies with network on and requires ABI 6 or newer. | Record the ABI and test result on the target WSL2 kernel. |
| B9 · Windows interop | On WSL, box blocks VM sockets and omits Windows interop from the program's environment. | Require both WSL tests on the candidate binary. |
| B2 · Terminal behavior | The kernel setting and available filter determine the strategy. `box --doctor` reports the host's setting. | Record the actual host and terminal test results. |
| D3 · Kiro configuration | Kiro CLI's preset mounts `~/.kiro` read-only. Kiro Crew's preset permits writes. Both share writable Kiro CLI login state. | Exercise login, chat and configured tools. Record any operation requiring additional writes. |

## Native Linux evidence

[GitHub Actions run 52186582701](https://github.com/asx8678/box/actions/runs/52186582701)
tested [commit 857ae3c](https://github.com/asx8678/box/commit/857ae3c437602049e07a4d0edc84c5357648edeb)
on 2026-12-27 UTC. Both Ubuntu 24.04 jobs reported kernel `7.0.0-1020-azure`,
`/usr/bin/bwrap` 0.9.0 and Landlock ABI 8.

| Host | Ctrl+C without init | Ctrl+C with init | Landlock | WSL tests |
| --- | --- | --- | --- | --- |
| [amd64](https://github.com/asx8678/box/actions/runs/52186582701/job/161376257482) | Whole box exited 130 | Shell survived | Passed | Both skipped |
| [arm64](https://github.com/asx8678/box/actions/runs/52186582701/job/161376257287) | Whole box exited 130 | Shell survived | Passed | Both skipped |

The Ctrl+C fixture uses a shell with a signal handler. Interactive Kiro
behavior and WSL2 results remain unverified for this commit.

## WSL2 records

A previous implementation on the deleted `feat/box-implementation` branch
reported 10 of 10 checks passing on `6.6.87.2-microsoft-standard-WSL2` with
bubblewrap 0.9.0. That observation applies only to that historical build.
A WSL2 run of the current implementation is pending.

After following [the verification runbook](m6-runbook.md), add one entry
per candidate. Keep the original log with the release evidence.

| Field | Record |
| --- | --- |
| Identity | UTC date, checkout commit, working tree changes, binary source commit and SHA-256 |
| Host | Distribution, architecture, WSL version, kernel, bubblewrap path and version, Landlock ABI |
| Automated checks | Make exit code, log location, `TestWSLInteropIsUnreachable`, `TestVsock`, Landlock, terminal and Ctrl+C results, any skips |
| Manual checks | Application versions, selected profiles, network mode, login persistence, resize, Ctrl+C with and without init, Kiro write requirements, other programs tried |
| Decision | Keep or change each default, observed reason, follow-up and retest result |
