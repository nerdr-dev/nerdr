---
name: nerdr-tools
description: Use nerdr from inside a nerdr tab (NERDR=1). Keep the status line above your pane current when your work changes phase — a cause found, a fix made, tests running, waiting on something (nerdr status). See how the other tabs and agents are doing — branches, pull requests, CI ("which tabs have failing CI?"). Find the ports the tab has to itself for its servers ("which port should the dev server use?", nerdr ports). Start, restart or close a dev server, watcher or long run in a terminal pane the user sees ("start the dev server", "restart the server", "close the terminal", "run the tests in a terminal"). Find what was said or decided in an earlier conversation ("what did we decide about the cache last week?"). Check the Claude and Codex plans' rate limits before starting more agents or long work ("how much quota is left?"). Get another repository into the tab when the work needs one that is not in it ("add the api repo to this tab", nerdr repo add). Schedule tasks nerdr starts by itself at set times ("update the dependencies in api every Wednesday at 10:00", nerdr schedule). Make new tabs only when the user says not to be asked about each ("make the tabs, don't ask me"); any other request for new tabs, branches or worktrees is for nerdr-spinoff.
---

<!-- nerdr: installed and kept up to date by nerdr. Remove this line to keep your own edits. -->

# The rest of nerdr, from inside a tab

You are in a tab of nerdr, which runs coding agents in tabs, each tab a git
worktree and branch. Run these commands as `"${NERDR_BIN:-nerdr}" …`; each
takes `--help`, which says what it prints and the flags it takes. If one
fails, show the user its message and stop there: do not look for, build or
run another nerdr.

With `NERDR_SANDBOXED=1` you run in a sandbox: `nerdr terminal` is refused
(run the command in your own shell, or ask the user), `nerdr tab new` takes
only sandboxed agents, `nerdr schedule` is refused, `nerdr tabs` shows only your own tab, and
`nerdr repo list` only its repositories.

## Where your work stands: `nerdr status`

```sh
"${NERDR_BIN:-nerdr}" status "reproduced the timeout in auth.go; trying a longer retry"
```

One sentence the user sees above your pane, and other agents in
`nerdr tabs`: what just happened and what comes next. Set it when the work
changes phase — a cause found or ruled out, a fix made, tests running, a
review done, waiting on the user or on something outside — not after every
step. When you take over a tab, read the line first (`nerdr status` alone)
and keep what still holds. It is no place for questions: ask those in the
conversation.

## Every tab: `nerdr tabs`

Every tab as JSON — branches, pull requests, CI, status lines, agents and
their state, terminals. Use it to answer how the work stands across tabs,
or to follow a tab you made.

## A terminal the user sees: `nerdr terminal COMMAND…`

```sh
"${NERDR_BIN:-nerdr}" terminal npm run dev
"${NERDR_BIN:-nerdr}" read terminal --wait-for "ready in" # until it is up
"${NERDR_BIN:-nerdr}" read --lines 40 terminal      # what the newest shows
"${NERDR_BIN:-nerdr}" terminal --restart terminal 2 # stop it, run it again
```

For what should keep running or be watched — a dev server, a file watcher,
a long test or build — instead of running it out of sight in your own
shell. Not for commands you only want the output of; run those yourself.

Start a server on one of the tab's own ports, not on its default port,
which a server in another tab may have: see `nerdr ports` below.

To go on once a server is up, wait with `read --wait-for TEXT` rather
than reading again and again yourself: it prints what the terminal shows
once TEXT is there, and exits 3 after `--timeout` (2m) when it never
comes; then read what it shows to see why. Text already on the screen
counts, from before a restart too.

## Closing a pane: `nerdr close`

`nerdr close terminal [K]` closes a terminal and stops what runs in it;
`nerdr close N` closes agent N's pane. Only when the user asks you to: when
you think one is no longer needed, ask them first.

## A new tab without asking: `nerdr tab new`

Only when the user says outright that they want new tabs made without
being asked about each ("make the tabs, don't ask me"), or for tabs you
start as part of work they gave you to run that way. Every other request
for new tabs, branches or worktrees — "split this into tabs", "do these in
separate branches" — goes to the nerdr-spinoff skill, where the user names
each branch and picks its agent. When in doubt, use nerdr-spinoff.

```sh
"${NERDR_BIN:-nerdr}" tab new --branch fix/login-timeout --kind codex - <<'TASK'
…
TASK
```

The new agent has none of your conversation and cannot message you: write
the task in full, and follow the tab with `nerdr tabs`.

## A task at a set time: `nerdr schedule`

```sh
"${NERDR_BIN:-nerdr}" schedule add --when "wed 10:00" --repo api --name "Update dependencies" - <<'TASK'
…
TASK
"${NERDR_BIN:-nerdr}" schedule list         # as JSON, each with its id
"${NERDR_BIN:-nerdr}" schedule remove ID    # or pause, resume, run
```

When the user wants something done every week, every morning or at a later
time, and only then. At each time nerdr makes a new tab from main, its
agent given the task. `--when` takes days and a time ("mon,thu 08:30",
"weekdays 09:00", "daily 07:00"), or a date ("2027-01-15 14:00") to run
once; several times go in one ("daily 08:00,16:00", "mon 08:30; fri
14:00"), and `--repo` more than once for several repositories. `--kind`,
`--model` and `--effort` when the user names an agent, model or effort. Prefer it to your own tools' schedules or cron in a nerdr tab: the
user sees and changes it in nerdr (`ctrl+q z`).

The agent has none of your conversation, and the user may not be there:
write the task in full, with what to do at the end, such as opening a pull
request. Tell the user when it runs next, as nerdr answers.

## Another repository in the tab: `nerdr repo add`

```sh
"${NERDR_BIN:-nerdr}" repo list        # the tab's, and those that can be added
"${NERDR_BIN:-nerdr}" repo add api     # by the name list gives it
```

When the work needs a repository that is not in your tab — the user asks
for it, or the change spans it — ask nerdr for it rather than reading or
changing its main checkout, or making a worktree yourself. It gets a
worktree on the tab's branch, in the tab's folder under its name. Not for
a repository you only want to look something up in.

nerdr asks the user first and answers you at once: say what you asked for
and why, end your turn, and wait for the message telling you it is there,
with the worktree's path, or that they said no. In a tab with one
repository the worktree you are in moves into a folder of its own and you
are started again on your conversation, so commit or note down what you
are in the middle of before you ask.

`--no-ask` adds it without asking, only when the user said outright that
they do not want to be asked; it is refused where an agent runs in a
sandbox. You cannot take a repository away: ask the user to.

## Past conversations: `nerdr search WORDS…`

Finds earlier claude and codex conversations in this nerdr's repositories
with all of the words; `nerdr search --show ID` prints one. Use it when
the user refers to earlier work ("as we decided last week") or you need a
decision from a conversation you were not in, and say which conversation
you took it from.

## The tab's ports: `nerdr ports`

```sh
"${NERDR_BIN:-nerdr}" ports    # prints the first and last, e.g. 20010 20019
read -r first last < <("${NERDR_BIN:-nerdr}" ports)
"${NERDR_BIN:-nerdr}" terminal npm run dev -- --port "$first"
```

The tab has a range of ports no other tab is given, for its dev servers,
databases and the like; ask for it before you start one. In a terminal or
plugin of the tab, `$NERDR_PORT` and `$NERDR_PORT_END` hold the same.
Use the range for what you start yourself, not to stop what listens
elsewhere.

## Rate limits: `nerdr usage`

How much of the Claude and Codex plans' 5-hour and weekly limits is used,
and when each resets. Look before starting several agents or long work:
when a limit is nearly used, tell the user, and prefer an agent whose plan
has room, or a smaller model.
