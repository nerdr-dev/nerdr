# nerdr

[website](https://nerdr.app/) ·
[install](https://nerdr.app/start/install/) ·
[quick start](https://nerdr.app/start/quick-start/) ·
[docs](https://nerdr.app/start/about/)

[![CI](https://github.com/nerdr-dev/nerdr/actions/workflows/ci.yml/badge.svg)](https://github.com/nerdr-dev/nerdr/actions/workflows/ci.yml)
[![License: Apache 2.0](https://img.shields.io/badge/license-Apache_2.0-blue.svg)](LICENSE)

**Run a team of coding agents in their own Git worktrees across one or
more repositories, and review their work in one terminal.**

![A checkout audit finds three bugs. Spinoff creates a tab for each fix across local and remote worktrees. Codex requests changes to Claude’s VAT fix, and a terminal test shows the refund rounding error.](docs/public/overview.gif)

*A new tab with Codex, the repositories and their status lights, Claude's
changes in the review panel, the tests in a terminal, Codex reviewing
Claude's work, and the waiting list taking you to the agent with a
question.*

- **One task, one tab.** Each tab runs the agent you pick on a branch
  from the latest `main` across one or more repositories, with a worktree
  in each. Start from an issue, a pull request or another tab's branch. [Tabs and worktrees →](https://nerdr.app/use/tabs/)
- **See who needs you.** Status lights show which agents work, wait for
  input or are done; the waiting list takes you to them. [Progress →](https://nerdr.app/use/progress/)
- **A workbench per tab.** Terminals, more agents, code reviews and a
  tester that writes and runs the tests, beside the agent, in the same
  worktree. Agents message each other and share
  out the work. [The workbench →](https://nerdr.app/use/workbench/)
- **Review before you merge.** Word-level diffs, the agent's notes on why,
  guided walkthroughs, and a second agent that reviews the work and sends
  findings back. [Code review →](https://nerdr.app/use/code-review/)
- **From task to merge.** Commit, push, open pull requests on GitHub or
  merge requests on GitLab, hand review comments and failing CI to the
  agent, and close the tab when it is merged. [GitHub and GitLab →](https://nerdr.app/panel/github/)
- **Your agents, as they are.** Claude Code, Codex, Copilot, opencode,
  Gemini, Antigravity and Grok Build (formerly Cursor, whose CLI nerdr
  still runs), with their own settings, in a sandbox if you like. [Agents →](https://nerdr.app/configure/agents/)
- **Tasks on a schedule.** Have an agent update the dependencies every
  Wednesday at 10:00, each time in a tab of its own (`ctrl+q z`).
  [Scheduled tasks →](https://nerdr.app/use/schedules/)
- **Your own scripts as plugins.** Custom scripts (like rebuilding Docker or
  seeding a database) that agents can run with parameters, or that you can
  run directly in a pane (`ctrl+q t p`). [Plugins →](https://nerdr.app/configure/plugins/)
- **Build on it.** An API lets your own programs follow the agents and
  talk to them: notifications, a chat bot, a dashboard.
  [Build on nerdr →](https://nerdr.app/api/overview/)
- **Close it, and the agents work on.** Closing nerdr, or losing the SSH
  connection, leaves the agents running; start nerdr again to see them.
  Quit stops them, or with servers connected, Quit here stops only this
  machine's. [Remote →](https://nerdr.app/use/remote/)
- **Agents on your servers, beside your own.** nerdr connects over SSH to
  nerdr on other machines and shows their tabs with yours. A tab can move
  between machines with its branch, its uncommitted changes and its
  conversation. [Other machines →](https://nerdr.app/use/remote/#several-machines-in-one-nerdr)
- **On your phone too.** With [nerdr-mobile](https://github.com/nerdr-dev/nerdr-mobile), see which
  agents wait for you, read what they ask, answer them and start new
  work, away from your desk. [Install →](https://nerdr.app/start/install/#on-your-phone)
- **Keyboard and mouse.** Every command has a key after `ctrl+q`, and
  most can be clicked.
  [Keys →](https://nerdr.app/configure/keyboard/)

## Install

On Linux or macOS:

```sh
curl -fsSL https://nerdr.app/install.sh | sh
```

or with Homebrew, `brew install nerdr-dev/tap/nerdr`, or with Go 1.27 or
newer, `go install github.com/nerdr-dev/nerdr/cmd/nerdr@latest`. The
binaries are also on the [releases page](https://github.com/nerdr-dev/nerdr/releases).
You need Git 2.31 or newer and at least one coding agent on your PATH. Sign in to `gh`
(or `glab`, for GitLab) for pull requests, CI and issues. See [install](https://nerdr.app/start/install/)
for the details and for building from source.

Start it in the folder that holds your repositories:

```sh
cd ~/develop
nerdr
```

Pick one or more repositories, name a branch, choose an agent, and it starts
working. Press `ctrl+q ?` to find any command. See the
[quick start](https://nerdr.app/start/quick-start/).

## Docs

Everything lives at [nerdr.app](https://nerdr.app/):

[about](https://nerdr.app/start/about/) ·
[concepts](https://nerdr.app/start/concepts/) ·
[tabs and worktrees](https://nerdr.app/use/tabs/) ·
[the workbench](https://nerdr.app/use/workbench/) ·
[agents together](https://nerdr.app/use/agents-together/) ·
[code review](https://nerdr.app/use/code-review/) ·
[review panel](https://nerdr.app/panel/overview/) ·
[configuration](https://nerdr.app/configure/configuration/) ·
[keyboard](https://nerdr.app/configure/keyboard/) ·
[plugins](https://nerdr.app/configure/plugins/) ·
[API](https://nerdr.app/api/overview/) ·
[other machines](https://nerdr.app/use/remote/) ·
[security](https://nerdr.app/reference/security/)

## Inspired by herdr

nerdr builds on [herdr](https://herdr.dev)'s status lights, mouse controls
and rules for detecting an agent's state; see [NOTICE](NOTICE). Thank you
to herdr's authors.

## Development

```sh
make build    # ./nerdr
make test     # unit tests
make e2e      # the real binary in a pseudo-terminal with a fake agent
```

The docs site is in [`docs/`](docs); see
[Development](https://nerdr.app/reference/development/).

## Contact

Email [contact@nerdr.app](mailto:contact@nerdr.app), or
[open an issue](https://github.com/nerdr-dev/nerdr/issues) for bugs and
feature requests. For security problems, see [SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE)
