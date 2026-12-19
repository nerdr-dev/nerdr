# Security policy

## Reporting a vulnerability

Please report security problems privately with
[Report a vulnerability](https://github.com/nerdr-dev/nerdr/security/advisories/new)
on the repository's Security tab, or by email to
[contact@nerdr.app](mailto:contact@nerdr.app). Do not open an issue, a pull
request or a discussion for them, since those are public.

A good report has:

- the nerdr version (`nerdr --version`) and your OS
- the steps to reproduce the problem
- what an attacker can do with it

## Supported versions

Only the latest [release](https://github.com/nerdr-dev/nerdr/releases) gets
security fixes. Releases are built from `v*` tags; update to the newest one
before you report.

## What is in scope

nerdr runs coding agents, `git` and `gh` in your repositories. Problems such
as these are in scope:

- a repository, a branch, a pull request or an agent that can make nerdr run
  commands you did not ask for
- nerdr leaking tokens, credentials or other secrets, to the screen, logs,
  agents or other repositories
- nerdr reading or writing outside the worktrees and settings it manages

What an agent does with the permissions you give it is up to the agent and
its settings, and is not a nerdr vulnerability.

## Host Git and sandboxed work

nerdr retains sandbox history for repositories after a worktree or tab is
removed, and records that history before importing sandboxed work. A failed
agent start does not clear it. Older sessions kept only the folders an agent
ran in a sandbox in. Migration marks the repository of each folder it can
tie to one: a saved tab's worktree, or a worktree or main checkout of a
known repository, as that repository's own `.git/worktrees` names it. A
folder that is gone and belongs to no saved tab marks no repository, and
older versions could erase a folder when its worktree disappeared;
migration cannot detect or recover that earlier sandbox use.

Only you take sandbox history away: with Forget sandbox history in the
tab's menu, or `nerdr sandbox clear` while nerdr is not running, which
changes the saved session. Both are out of reach of an agent in a sandbox,
which can reach neither nerdr's client socket nor its state folder. The
tab's menu is refused while an agent runs in a sandbox in the repository.

In repositories with sandbox history, nerdr refuses host Git operations
when executable filter, textconv, external diff or merge drivers are
configured. Even protected Git configuration can name a script that an
agent can edit. LFS filter commands are instead disabled with conversion
required: globally installed LFS does not block non-LFS repositories, but
operations requiring LFS conversion fail, and automatic LFS uploads are
refused. Run LFS inside the sandbox, or inspect the work and use your own
terminal. nerdr does not silently commit unfiltered content.
Host Git transports are disabled in repositories with sandbox history,
including SSH, HTTPS, local remotes and custom helpers, but for the fetch
a new tab needs: of the base branch, and of a branch of the tab's name,
from `origin`, run in the main checkout over SSH or HTTPS only. It reads
the remote, the SSH command and the credential helpers from Git
configuration the sandbox must protect, and is not run when `origin`'s
URL is not in that configuration, is not SSH or HTTPS after rewrites, or
when `core.sshCommand`, a credential helper, or the `GIT_SSH_COMMAND` or
`GIT_SSH` nerdr was started with names a file in the repository or its
worktrees, compared with symbolic links resolved. A relative path, the
operand of a shell or an interpreter, and shell syntax beyond plain words
(other than `$HOME` and the arguments Git passes) count as naming one.
Submodules are not fetched. Executable
authentication/signing delegates and environment overrides are blocked
or suppressed. Required signing fails rather than silently producing an
unsigned commit. Push, and any other fetch, must run inside the sandbox
or in the user's terminal. Where that fetch cannot run, a new tab is still
made: its branch starts from the base as it was last fetched, with a
warning, and without the setup and hooks that a base origin named would
get. Global GPG/SSH signing program settings and credential
helpers do not themselves block ordinary local Git. Other executable
delegates, including `core.gitProxy`, `core.alternateRefsCommand`,
`remote.*.uploadpack`/`receivepack`/`vcs`, `uploadpack.packObjectsHook` and
`gc.recentObjectsHook`, still cause whole-repository host Git refusal.
The private verified-object copy uses an isolated,
local-only transfer with executable upload hooks disabled.
It, and the other temporary Git folders nerdr's host side makes (indexes,
the packs of a move between machines), are in `tmp` in nerdr's state folder
(`~/.local/state/nerdr/tmp`), which the sandbox must deny writes to, not in
the system temporary folder, which sandboxes often let agents write
(on macOS, `$TMPDIR`).
Agent-side `why`, `order`, `walkthrough` and `spinoff` commands discover
the caller's repository in their own process, within the caller's sandbox.
This does not enable unregistered worktree discovery in the host core,
client or holder.
The sandbox must still protect Git configuration and its included files.
Branch-dependent `includeIf.onbranch` configuration is also refused: an
agent can change HEAD between the filter check and Git's own config read.

Source analysis reads only regular files within the worktree, with limits
of 512 KiB per source file, 10,000 files, 100,000 visited directory entries,
32 MiB of indexed source, 2,000,000 indexed references and 250,000
distinct identifiers. When a limit or unreadable source makes navigation
incomplete, the review panel says so. Worktree content shown
by the Git reader is limited to 16 MiB per regular file.
Index snapshots accept only regular files of at most 128 MiB; nonblocking
opens reject named pipes, and reads remain bounded if the file grows.
Optional JSONL metadata (notes, review sessions and walkthroughs) accepts
only regular files of at most 64 MiB within its configured data anchor,
without following a symbolic link at the file itself. Each read is bounded
by the file's initial size, and records longer than 4 MiB are skipped.
Rewriting such a file refuses one over 64 MiB, and its lock is waited for
at most 5 seconds. nerdr writes in the data folder only when no folder on
the way is a symbolic link, also one inside the git directory (such as
`.git/nerdr` to `.git/hooks`). The small Git files an agent may write —
a worktree's `gitdir` and `HEAD`, a branch's reflog, `config.worktree` —
and `.nerdr.toml` are read only as regular files, not through a symbolic
link, with nonblocking opens and limits of 64 KiB (1 MiB for
`.nerdr.toml`); `config.worktree` is handed to `git config` on its standard
input, which has 5 seconds to answer. A plugin's `plugin.toml` and the
files its key hashes are read the same way.

An agent can ask for repositories in its tab (`nerdr repo add`) by the
names nerdr found them under, never by a path or by a name two of them
have, and cannot remove one. The
user is asked first; only an agent outside a sandbox, in a tab where none
has run in one, can be spared the question, by saying the user asked not
to be. In a tab with sandbox history a worktree added, by the agent or by
the user, is made as for a sandboxed agent, gets that history, and has
neither a Git hook nor setup run in it, also from a base origin named: the
agent can write it as soon as it is there. Whether the tab has that
history is looked at again once Git and the user have answered.

The agent socket (`nerdr.sock`) serves at most 64 connections at once,
closing more as they come; a request line is at most 8 MiB, and only 4 of
those over 64 KiB are read at a time.

## Files nerdr installs for the agents

With `install = "home"`, nerdr writes its skills, opencode's plugin and the
agy and grok hooks into the agents' own folders in the home folder, which
every agent loads, outside a sandbox too; a sandbox that lets its agent
write them lets it change what the others load. nerdr's sandbox check warns
when it can, without refusing the agent. Copilot's plugin is never taken
from the home folder: nerdr passes `--plugin-dir` with a copy in the
worktree to a copilot in a sandbox, and its own copy in the state folder to
one outside a sandbox.

## What happens next

nerdr is maintained by a few people in their spare time, so there is no
fixed response time. We will answer as soon as we can, work out a fix with
you, and publish it with a
[GitHub security advisory](https://github.com/nerdr-dev/nerdr/security/advisories).
