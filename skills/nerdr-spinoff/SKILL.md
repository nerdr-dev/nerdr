---
name: nerdr-spinoff
description: Make new branches the nerdr way, splitting work off into new nerdr tabs, one branch, worktree and agent per part. Inside nerdr (NERDR=1), use this whenever the user asks for work on new or separate branches, worktrees, tabs or pull requests ("in two branches", "a branch for the parser fix", "split this up", "split these tasks out into tabs"), whether the work is done or still to do — instead of making or switching branches with git in your own worktree, which belongs to your tab, and instead of nerdr tab new, which is only for when the user says not to be asked. Only when the user asks for new branches.
---

<!-- nerdr: installed and kept up to date by nerdr. Remove this line to keep your own edits. -->

# Splitting work off into new nerdr tabs

You are running in a nerdr tab: each tab has one branch across one or
more repositories, with a git worktree of that branch in each. When a
long session has grown into several unrelated changes, the user may ask
you to hand some of them to new tabs, so each becomes a branch and a pull
request of its own.

You do not make the branches or tabs yourself. You send nerdr a plan;
nerdr shows the user one part at a time, where they name the branch
(your proposal filled in), choose whether it starts with the commits you
listed or is written anew, pick the agent to run in it — which may be
another kind of agent than you — or skip the part. When they are through, you
get a message saying what became of each part. If `NERDR_SANDBOXED=1` is
set, you run in a sandbox, and the user can pick only agents in a sandbox
too.

## Only when asked

Use this only when the user asks for it. If they ask for one piece, send
that one part — not the rest of what you have done. If they ask to split
everything up, decide the parts yourself: one per change that could be
reviewed and merged on its own. Say what parts you propose before sending
them if the split is not obvious.

## 1. Commit each part's work separately

The user can have a new branch start with the work you already did, but
only work that is committed, and only commits that hold that part and
nothing else: nerdr cherry-picks them onto a branch from main.

So before sending the plan, for every part you have already written code
for:

- Commit what is not committed, **one part per commit** (or several
  commits, as long as none mixes parts). Use `git add -p` or add
  individual files to keep parts apart.
- If an earlier commit mixes two parts, you can leave it out of both
  lists; say in each prompt which files in it belong to the part, so the
  new agent can take them.
- Note the commit ids for each part (`git log --oneline`).

Do this on your own branch only. Do not push, rebase or rewrite history
the user did not ask you to.

## 2. Send the plan, without the prompts

Send the plan as soon as the commits are made: a branch name to propose,
a summary for the user, and the commits and repositories, with no prompts
yet. nerdr then asks the user about the first part at once, while you
write the prompts, and prints the id it gave each part. This is all the
plan takes; you need no `--help`.

```bash
"${NERDR_BIN:-nerdr}" spinoff - <<'JSON'
{"parts": [
  {"branch":  "fix/parser-nil",
   "summary": "The parser no longer crashes on an empty file.",
   "commits": ["a1b2c3d"]},
  {"branch":  "docs/config",
   "summary": "The config page documents the new keys."}
]}
JSON
```

- **branch** — the name you propose; the user may change it.
- **summary** — one to three sentences: what the part is, not how.
  Under 600 bytes.
- **commits** — optional: the commits with this part's work and nothing
  else, from step 1. Leave it out for a part with no code yet.
- **repos** — optional; leave it out when the part is in your tab's
  repositories. In a tab with several (a folder each in yours), the
  folders of those it changes; give another repository's name only when
  the user asks for the part to be made in one your tab does not have.
  Name it then even if you run in a sandbox: nerdr does not tick it for
  you, but shows the user that you asked for it. Tell them to tick it in
  the dialog, and never send the part for your own repository instead.

The command checks the plan and says what is wrong with which part: fix it
and send it again. If it fails for another reason, show the user its
message and stop there. Do not look for, build or run another nerdr, and
do not talk to nerdr's socket yourself: the command is the only way to send
a plan.

## 3. Send each part's prompt

Then, at once and before anything else, write each part's prompt and send
it, one command a part, with the id nerdr printed for it — the command is
printed too:

```bash
"${NERDR_BIN:-nerdr}" spinoff --prompt 3f9a01bc - <<'PROMPT'
…
PROMPT
```

The user goes through the parts meanwhile, and nerdr makes each tab at
once and gives its agent the prompt as it comes: one not sent leaves that
agent with nothing to do. The new agent has
**none of your conversation**, so put in everything it needs, as fully as
you can:

- the goal, and why the user wants it;
- what has been decided already, and the reasons, including options you
  or the user rejected;
- what you found out: the relevant files, functions, the cause of a bug,
  constraints, pitfalls you hit;
- what is done and what is left, and how to check it (tests to run);
- what is *not* part of this branch, so it stays focused.

Write it in the language the user is working with you in. If nerdr
answers that no part waits for the prompt, the user skipped it: go on
with the next. nerdr tells you what became of each.

This skill is up to date: nerdr writes it anew whenever it changes. An old
date on the file means only that it has not changed since.

## 4. After sending

Tell the user briefly what you sent. Then leave those parts alone: do not
go on with work you handed off.

When the user has been through the parts, and the agents of the new tabs
have started on their prompts (or a couple of minutes have passed), nerdr
types a message to you starting with `nerdr: the user has gone through the
parts`. It says which became tabs (on which branch), whether each one's
agent has started, and which were skipped. If it says that an agent still
waits for its prompt, send that prompt at once. Take the rest as what happened: do
not check on the new tabs yourself, in git or in the agents' own files
and logs. An agent still starting has written nothing there yet, and you
would take it for a prompt that was lost. If the user asks how the new
tabs are doing, `"${NERDR_BIN:-nerdr}" tabs` shows it. A skipped part is
still yours. The commits that went to new branches are still on yours:
keep them out of any pull request from your branch, but do not remove
them unless the user asks.
