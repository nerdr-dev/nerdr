---
name: nerdr-tester
description: Start or stop the tester of a nerdr tab — another agent beside yours that takes over all the tab's testing, checking the coverage, writing the tests and running them — with the agent and model the user names. Inside nerdr (NERDR=1), use this when the user asks for a tester or a test agent in any words ("start a test agent in codex with model astra 6.2", "let codex write the tests", "stop the tester"), and when nerdr tells you the tab has a tester or that it has stopped. Not on your own initiative.
---

<!-- nerdr: installed and kept up to date by nerdr. Remove this line to keep your own edits. -->

# The tab's tester

nerdr can give a tab a tester: another agent, in a pane beside yours, that
takes over all the testing of the work in the tab. It has none of your
conversation, on purpose — it tests what the code is meant to do, from the
task and the change, not what you meant it to do. It checks the coverage
of the change, writes the tests that are missing, runs them, and sends you
the tests that fail. nerdr tells it each time the tab's agents end a turn
that changed files. A tab has one tester at most, and it stays until the
user stops it.

A tester costs the user tokens, so it is theirs to start. Start it when
they ask for one, in any words:

```sh
"${NERDR_BIN:-nerdr}" tester
"${NERDR_BIN:-nerdr}" tester --agent codex --model "astra 6.2" "The retry loop in fetch.go: the backoff after a success."
```

The text is optional: what it should test most, in a sentence or two, in
the user's language. `--agent` is the kind of agent to test with (claude,
codex, opencode, cursor, copilot, agy, gemini, grok, or another the user
set up), and `--model` the model it runs, as the user said it: do not look
its name up first, nerdr finds the agent's own name for it and says which
it took. A name the user says that is none of the kinds ("test it with
chatgpt") may be an alias of theirs for an agent with its model: give it to
`--agent` as they said it, with no `--model`. Leave both out when the user named no one: the tester the user set
up tests, another kind of agent than yours where there is one. If nerdr
answers that the model could be several, ask the user which, in a line,
and run the command again with the one they pick. If it answers that it
takes only the agent's own names, look the name up where the answer says
and run the command again with it.

When the user asks to stop the tester:

```sh
"${NERDR_BIN:-nerdr}" tester --stop
```

If the command fails, show the user its message and stop there; do not
look for, build or run another nerdr. Do not start a tester with `nerdr
agent` and a task instead: only nerdr's tester is told of the changes, and
only with it are the tab's agents told to leave the tests to it.

## While the tab has a tester

nerdr tells you, and each agent of the tab, when a tester starts and when
it stops. Until it stops:

- Do not write, change or run tests yourself, and leave the test files to
  it. Building the code is fine.
- When you want tests for some behaviour, ask the tester for them with
  the nerdr-send skill (`nerdr send N "…"`) instead of writing them.
- When it sends you failing tests, fix the code, not the tests. If you
  think a test is wrong, tell it why.
- End your turns as you normally would: nerdr tells the tester what you
  changed once you have.

Once nerdr tells you the tester has stopped, write and run tests yourself
again, as you normally would.
