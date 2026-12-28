# internal/vt

A fork of `github.com/charmbracelet/x/vt`, MIT licensed (see `LICENSE`).

- Upstream: https://github.com/charmbracelet/x, directory `vt`
- Based on: `v0.0.0-20260924144451-d676b019604b` (commit `d676b019604b`)

nerdr needs the emulator's private state to take a checkpoint of a screen
and put it back, which the public API does not give.

## Changes from upstream

Every file not listed here is upstream's, byte for byte; `go.mod` and
`go.sum` are left out, since the fork is part of nerdr's module.

- `checkpoint.go` and `checkpoint_test.go` (new): `Emulator.Checkpoint`,
  `Restore`, `AtGround` and `CheckpointVersionOf`. All of the emulator's
  state, both screens and their scrollback, in a compact format of nerdr's
  own with a version. It reads private fields: a change upstream to the
  fields it reads (`Emulator`, `Screen`, `Scrollback`, `Cursor`) must be
  matched there, and `CheckpointVersion` raised if what is written changes.

- `handlers.go`, DECSTBM: a bottom margin below the screen is taken as the
  screen's bottom once it is checked to be below the top. Upstream keeps it, and IL, DL and a line
  feed in the region then index past the buffer and panic. DECSLRM the
  same for a right margin past the screen, which ICH, DCH, IL and DL
  index past. Tests in `margins_test.go` (new).

- `screen.go`, `DeleteLine`: a scroll over the whole width moves the
  lines instead of copying their cells, and blanks those leaving to come in
  at the bottom; `copyOnScroll` turns it off for the tests. About 7 times
  faster on scrolling output. Tests in `fastscroll_test.go` (new) compare
  it with upstream's.

- `emulator.go`, `Resize`, and `screen.go`, `scrollOff` (new): a main
  screen made lower with the cursor below the new bottom first moves the
  lines at the top to the scrollback, so the cursor stays on its line.
  Upstream cuts the screen at the bottom, the lines written last with it,
  and the output that follows is written over older lines. Tests in
  `resize_test.go`.

- `emulator.go`, `StringEnd` (new): the byte that ended the string whose
  handler runs, BEL or ST, so a reply to an OSC query ends as the query
  did, as nerdr's answer to OSC 7501 ; ? does. Upstream does not say.

- `csi.go`, `capParams` (new): a CSI parameter is at most 65535, as in
  xterm. `csi_cursor.go`: REP prints a screenful at most, and CHT and CBT
  stop where there is no further tab stop; `csi_screen.go`: ECH stops at the
  end of the line. Upstream counts as far as it is told, so a dozen bytes
  (`a`, then `CSI 2000000000 b`) hold the screen for minutes. Tests in
  `params_test.go` (new).

- `utf8.go`, `handleGrapheme`: REP repeats the last character printed, also
  one that is wide or not ASCII. Upstream remembers only those of a single
  byte, so `CSI b` after a `─` repeats some older character, and as they were
  before the character set, so one drawn by a single shift comes back as a
  letter. Of a cluster of more runes the first is repeated, without its
  marks: `lastChar` is one rune, in the checkpoint too. `csi_cursor.go`: the
  repeated characters do not join each other into clusters. Tests in
  `repeat_test.go` (new).

## Updating

1. Copy the new upstream version over this directory, leaving out `go.mod`
   and `go.sum`, and put back the changes listed above.
2. Update "Based on" and run `go mod tidy`.
3. `diff -r` against the upstream version in the module cache must show only
   the changes listed above.
4. `go test -race ./internal/vt ./internal/term`.
