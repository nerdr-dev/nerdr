---
name: nerdr-request-review
description: Have a second agent review your work in a nerdr tab, and say what it should look at most. Inside nerdr (NERDR=1), use this when the user asks for a code review or says yes to one, or when nerdr has told you code review is on in this tab — once you have finished what you were asked to do and it changed code. Otherwise do not start a review by yourself; ask the user first.
---

<!-- nerdr: installed and kept up to date by nerdr. Remove this line to keep your own edits. -->

# Ready for review

nerdr can have a second agent review your work, with none of your
conversation, and send you its findings to fix. It starts that review when
you say the work is ready, so it looks at finished work rather than work
halfway.

A review costs the user time and tokens, so it is theirs to start. Run the
command below by yourself only when nerdr has told you that code review
is on in this tab. Otherwise, when you have finished work that changed
code, end by asking the user, in a line, whether they want a second agent
to review it, and run the command only when they say yes, or when they
ask for a review themselves. Do not say a review is coming before you
have run it.

When you have finished what you were asked to do, checked it as you
normally would, and the review is wanted, run:

```sh
"${NERDR_BIN:-nerdr}" request-review "The retry loop in fetch.go: I am unsure the backoff resets after a success."
```

The text is optional. Use it for what you want looked at most — a part you
are unsure of, a trade-off you made — in a sentence or two, in the user's
language. Leave it out when nothing stands out: the reviewer reads the
whole change either way.

When the user names who should review — an agent, and perhaps its model
("have codex with astra 6.2 review it") — say so with `--agent` and
`--model`, before the text. Give the model as the user said it: do not
look its name up first, nerdr finds the agent's own name for it and says
which it took.

```sh
"${NERDR_BIN:-nerdr}" request-review --agent codex --model "astra 6.2" "The retry loop in fetch.go."
```

When the user names more than one, give `--agent` for each, each
followed by its own `--model` if the user gave one; they review together
("review it with codex on astra and agy on gemini 4"), up to 4. One kind
can be given more than once with a model of its own each ("copilot on
astra 6.2 and copilot on gemini neon"); the same kind with the same model
reviews once:

```sh
"${NERDR_BIN:-nerdr}" request-review --agent codex --model astra --agent agy --model "gemini 4" "The retry loop in fetch.go."
```

`--agent` is the kind: claude, codex, opencode, cursor, copilot, agy,
gemini, grok, or another the user set up, or an alias of the user's own
for an agent with its model and effort. When the user says a name that is
none of the kinds ("review it with chatgpt"), give it to `--agent` as they
said it, with no `--model`: do not guess which agent or model they mean.
If nerdr answers that there is no such agent, it lists those there are.
When the user names a reasoning effort ("codex on high"), add `--effort
high` after that `--agent`.
Leave both out when the user
named no one: the reviewer they set up reviews. If nerdr answers that the
model could be several, ask the user which, in a line, and run the command
again with the one they pick. If it answers that it takes only the
agent's own names, look the name up where the answer says and run the
command again with it. You need no `--help`: this is all the command
takes, besides `-` for reading the text from stdin. This is the review
that sends you findings to fix; do not start a reviewer with `nerdr
agent` and a message instead.

If the command fails, show the user its message and stop there; do not
look for, build or run another nerdr.

Then end your turn. Do not start more work: the review starts when your
turn ends. nerdr waits until every reviewer has sent theirs, and their
findings come to you together as one message; when they all approve with
nothing to fix, the message says so, and you finish as you would. Read all of it before you
change anything, then work on it as you would on the user's. nerdr does
not have it reviewed again by itself: when you are done, decide whether
what you changed needs another look, and if it does, run the command the
message gives you — the same reviewers — before you finish that turn.
When the message says it was the last round, or the command answers that
the work has been reviewed enough rounds in a row, do not ask again: tell
the user what you changed and what is left, and finish; the user decides
whether it is reviewed again.

Apart from that one, run it once per piece of work. Not for a turn that only answered a
question or changed nothing, and not to review someone else's work. If
the command fails, or says you are not in a nerdr tab, just finish as
usual.
