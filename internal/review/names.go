package review

// names.go holds going by the names in the code, as in an editor: one is
// marked on the cursor's line, by → and ← or a click, and followed to
// where it is defined, or to where it is used.

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nerdr-dev/nerdr/internal/analysis"
)

// nameMark is a name marked in the diff: the line it is on, and the bytes
// of the line's text (diffPlain) it is. The zero one marks nothing.
type nameMark struct {
	line     int
	from, to int
	word     string
}

// on is whether n is of line i of lines, as it is now.
func (n nameMark) on(lines []diffLine, i int) bool {
	if n.word == "" || n.line != i || i < 0 || i >= len(lines) || !isCode(lines[i]) {
		return false
	}
	text := diffPlain(lines[i])
	return n.to <= len(text) && text[n.from:n.to] == n.word
}

// isCode is whether dl is a line of the file, not one of the diff's own.
func isCode(dl diffLine) bool {
	return dl.kind == '+' || dl.kind == '-' || dl.kind == ' '
}

// marked is the name marked on the cursor's line, if one is.
func (m *Model) marked() (nameMark, bool) {
	if !m.markedName.on(m.diffLines, m.diffCursor) {
		return nameMark{}, false
	}
	return m.markedName, true
}

// keywords are words of the languages most code is in that → passes by.
// Some are names in other languages; a click marks those.
var keywords = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(`
		abstract as async await boolean break case catch chan class const continue debugger declare def default
		defer do elif else enum except export extends extern false finally fn for fallthrough from func function
		go goto if impl implements import in infer instanceof interface is keyof lambda let mut namespace never
		new nil None not null number of or and package pass private protected pub public raise range readonly
		return satisfies self static string struct super switch this throw True False true try type typeof
		undefined unknown use val var void while with yield any bool int
	`) {
		out[w] = true
	}
	return out
}()

// namesOn are the names of line i that → steps through: not keywords, nor
// words of a string or a comment.
func (m *Model) namesOn(i int) []nameMark {
	if i < 0 || i >= len(m.diffLines) || !isCode(m.diffLines[i]) {
		return nil
	}
	text := diffPlain(m.diffLines[i])
	code := codeOnly(text)
	var out []nameMark
	for _, w := range analysis.Words(code) {
		if word := code[w[0]:w[1]]; !keywords[word] && strings.Trim(word, "$_") != "" {
			out = append(out, nameMark{line: i, from: w[0], to: w[1], word: word})
		}
	}
	return out
}

// codeOnly is line with its strings and a comment it ends in, or is of,
// blanked, every byte else where it was. A quote with no other after it is
// no string.
func codeOnly(line string) string {
	trimmed := strings.TrimSpace(line)
	for _, p := range []string{"//", "/*", "* ", "*/", "# "} {
		if strings.HasPrefix(trimmed, p) {
			return ""
		}
	}
	b := []byte(line)
	for i := 0; i < len(b); i++ {
		switch c := b[i]; c {
		case '"', '\'':
			end := i + 1
			for end < len(b) && b[end] != c {
				if b[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(b) {
				continue
			}
			for ; i < end; i++ {
				b[i] = ' '
			}
		case '/':
			if i+1 < len(b) && b[i+1] == '/' && (i == 0 || b[i-1] == ' ') {
				return string(b[:i])
			}
		}
	}
	return string(b)
}

// stepName marks the next name on the cursor's line, or the one before;
// before the first, none. It reports whether there was a step to take.
func (m *Model) stepName(delta int) bool {
	names := m.namesOn(m.diffCursor)
	cur, ok := m.marked()
	if !ok {
		if delta < 0 || len(names) == 0 {
			return false
		}
		m.markedName = names[0]
		return true
	}
	if delta > 0 {
		for _, n := range names {
			if n.from > cur.from {
				m.markedName = n
				break
			}
		}
		return true
	}
	m.markedName = nameMark{}
	for _, n := range names {
		if n.from < cur.from {
			m.markedName = n
		}
	}
	return true
}

// nameAt is the name drawn at screen column x on row i of the diff's
// visible rows, in r.
func (m *Model) nameAt(r rect, i, x int) (nameMark, bool) {
	v := m.diffView()
	line := v.lineAt(m.diffViewTop, i)
	if line < 0 || !isCode(m.diffLines[line]) {
		return nameMark{}, false
	}
	col := x - r.x - 1 - v.gutter
	if v.bodyW(line) < v.textW {
		col-- // the sign's column
	}
	if col < 0 || col >= v.bodyW(line) {
		return nameMark{}, false
	}
	text := diffPlain(m.diffLines[line])
	col += wrapStarts(text, v.bodyW(line))[m.diffViewTop+i-v.rowOf(line)]
	// Each stretch is measured once: a minified line has many.
	at, end := 0, 0
	for _, w := range analysis.Words(text) {
		at += ansi.StringWidth(text[end:w[0]])
		if col < at {
			break
		}
		at += ansi.StringWidth(text[w[0]:w[1]])
		if col < at {
			return nameMark{line: line, from: w[0], to: w[1], word: text[w[0]:w[1]]}, true
		}
		end = w[1]
	}
	return nameMark{}, false
}

// onMarked is whether what is drawn at (x, y) is already marked: the name
// there, or the cursor's row in a list of places.
func (m *Model) onMarked(l paneLayout, x, y int) bool {
	r, header, ok := m.diffArea(l)
	if !ok || !r.contains(x, y) || m.focus != focusDiff {
		return false
	}
	i := r.contentRow(y, header)
	if i < 0 {
		return false
	}
	if line := m.diffView().lineAt(m.diffViewTop, i); line >= 0 && line == m.diffCursor && m.diffLines[line].refFile != "" {
		return true
	}
	at, ok := m.nameAt(r, i, x)
	cur, has := m.marked()
	return ok && has && at == cur
}

// markForKey is the name a key is about: the one marked, or with none, the
// one the cursor's line defines, which it marks.
func (m *Model) markForKey() (nameMark, bool) {
	if n, ok := m.marked(); ok {
		return n, true
	}
	file, _ := m.shownFile()
	for _, n := range m.namesOn(m.diffCursor) {
		if decl, _ := analysis.Declares(file, codeOf(m.diffLines[m.diffCursor]), n.word); decl {
			m.markedName = n
			return n, true
		}
	}
	return nameMark{}, false
}

// follow is enter on the diff's code: to where the name marked is defined,
// or from there to where it is used. With none to follow, it marks one.
func (m *Model) follow() tea.Cmd {
	if _, ok := m.markForKey(); !ok {
		m.stepName(1)
		return nil
	}
	return m.findName(false)
}

// followUses is f: to where the name marked is used.
func (m *Model) followUses() tea.Cmd {
	if _, ok := m.markForKey(); !ok {
		if !m.stepName(1) {
			m.setToast("no name on this line to look for")
		}
		return nil
	}
	return m.findName(true)
}

// foundMsg is where the name of mark, in file of worktree wt, was found.
type foundMsg struct {
	token    int
	wt, file string
	mark     nameMark
	of       diffSide // what the line the name is on is of, and which it is:
	line     lineKey  // its row may be another once the answer comes
	uses     bool     // asked for where it is used, not where it is defined
	found    analysis.Found
	err      error
}

// findName looks for the name marked, in the background.
func (m *Model) findName(uses bool) tea.Cmd {
	file, ok := m.shownFile()
	wt := m.curWorktree()
	if !ok || wt == "" {
		return nil
	}
	if m.diffOf.path != file {
		m.setToast("the diff is still loading") // the name is of the last file's
		return nil
	}
	m.findToken++
	msg := foundMsg{token: m.findToken, wt: wt, file: file, mark: m.markedName, uses: uses,
		of: m.diffOf, line: keyOf(m.diffLines, m.markedName.line)}
	src := m.src
	return func() tea.Msg {
		msg.found, msg.err = src.Find(msg.wt, msg.file, msg.mark.word)
		return msg
	}
}

// onFound goes to the one place a name was found, or lists them under its
// line, unless the name is no longer the one marked.
func (m *Model) onFound(msg foundMsg) tea.Cmd {
	file, _ := m.shownFile()
	cur, ok := m.marked()
	if msg.token != m.findToken || msg.wt != m.curWorktree() || file != msg.file || msg.of != m.diffOf || !ok ||
		keyOf(m.diffLines, cur.line) != msg.line || cur.from != msg.mark.from || cur.word != msg.mark.word ||
		m.focus != focusDiff || m.mode != modeReview {
		return nil
	}
	if msg.err != nil {
		m.setToast("could not look for " + cur.word + ": " + msg.err.Error())
		return nil
	}
	// A removed line, or one of the old file, has no place in the file as
	// it is now. A new file is shown as it is in every view.
	line := m.diffLines[cur.line].newLine
	if m.diffMode == diffModeOld && m.peek == nil && !m.untracked(file) {
		line = 0
	}
	places, what := usesOf(msg.found.Refs, file, line), "used"
	// How many there are in all, without the line the cursor is on.
	n := msg.found.Uses
	atDecl := false
	for _, r := range msg.found.Refs {
		if here := r.File == file && r.Line == line; here && r.Decl {
			atDecl = true
		} else if here {
			n--
		}
	}
	if !msg.uses && !atDecl {
		text := diffPlain(m.diffLines[cur.line])
		places, what = definitionsOf(msg.found.Refs, file, line, isMember(text[:cur.from])), "defined"
		n = len(places)
	}
	switch {
	case len(places) == 0 && what == "defined" && msg.found.Partial:
		m.setToast("found no definition of " + cur.word + ", but not every file was searched · f where it is used")
	case len(places) == 0 && what == "defined":
		m.setToast("found no definition of " + cur.word + " · f where it is used")
	case len(places) == 0 && msg.found.Partial:
		m.setToast("found no other use of " + cur.word + ", but not every file was searched")
	case len(places) == 0:
		m.setToast(cur.word + " is not used anywhere else")
	case len(places) == 1 && n == 1 && !msg.found.Partial:
		return m.goTo(places[0].File, places[0].Line, cur.word)
	default:
		m.listPlaces(cur, what, places, n, msg.found.Partial)
	}
	return nil
}

// usesOf are the refs that use the name, but the one at line of file.
func usesOf(refs []analysis.Ref, file string, line int) []analysis.Ref {
	var out []analysis.Ref
	for _, r := range refs {
		if !r.Decl && (r.File != file || r.Line != line) {
			out = append(out, r)
		}
	}
	return out
}

// definitionsOf are the refs that may define the name used at line of
// file: the one in the file, the nearest above when there are more, and
// else those of the other files. A member of something, as b is in a.b,
// may be any of them, whichever file it is in.
func definitionsOf(refs []analysis.Ref, file string, line int, member bool) []analysis.Ref {
	var all []analysis.Ref
	here := -1
	for _, r := range refs {
		if !r.Decl || (r.Local && (member || r.File != file)) {
			continue
		}
		if r.File == file && (here < 0 || r.Line <= line) {
			here = len(all)
		}
		all = append(all, r)
	}
	if here >= 0 && !member {
		return all[here : here+1]
	}
	return all
}

// isMember is whether a name with before in front of it on its line is of
// something other than the object the code itself is of.
func isMember(before string) bool {
	before, ok := strings.CutSuffix(before, ".")
	if !ok || strings.HasSuffix(before, "..") { // ...spread
		return false
	}
	return !strings.HasSuffix(before, "this") && !strings.HasSuffix(before, "self")
}

// listPlaces puts places in the diff under the line of mark, each a row to
// go to, with the cursor on the first. n is how many there are in all.
func (m *Model) listPlaces(mark nameMark, what string, places []analysis.Ref, n int, partial bool) {
	m.closePlaces()
	mark = m.markedName // its line may have moved as a list above it closed
	count := fmt.Sprint(n)
	if partial {
		count = "at least " + count
	}
	rows := []diffLine{{kind: 'a', place: true, text: fmt.Sprintf("    ↳ %s %s (%s):", mark.word, what, count)}}
	w := max(m.diffInnerWidth(), 20)
	for _, r := range places {
		at := fmt.Sprintf("      • %s:%d", printableLine(r.File), r.Line)
		if room := w - ansi.StringWidth(at) - 2; room >= 12 {
			at += "  " + ansi.Truncate(printableLine(r.Text), room, "…")
		}
		rows = append(rows, diffLine{kind: 'a', place: true, text: at, refFile: r.File, refLine: r.Line, refWord: mark.word})
	}
	if more := n - len(places); more > 0 {
		rows = append(rows, diffLine{kind: 'a', place: true, text: fmt.Sprintf("      (+%d more not shown)", more)})
	}
	m.diffLines = slices.Concat(m.diffLines[:mark.line+1], rows, m.diffLines[mark.line+1:])
	// As much of the list as fits in view, under its line.
	m.setDiffCursor(min(mark.line+len(rows), mark.line+m.diffInnerHeight()-1))
	m.setDiffCursor(mark.line + 2)
}

// closePlaces takes the list of places out of the diff. The cursor goes
// from it to the line it was under, the name still marked. It reports
// whether the cursor was in one.
func (m *Model) closePlaces() bool {
	isPlace := func(dl diffLine) bool { return dl.place }
	from := slices.IndexFunc(m.diffLines, isPlace)
	if from < 0 {
		return false
	}
	to := from
	for to < len(m.diffLines) && m.diffLines[to].place {
		to++
	}
	m.diffLines = slices.Concat(m.diffLines[:from], m.diffLines[to:])
	if m.markedName.line >= to {
		m.markedName.line -= to - from
	}
	in := m.diffCursor >= from && m.diffCursor < to
	switch {
	case in:
		m.setDiffCursor(from - 1)
	case m.diffCursor >= to:
		m.setDiffCursor(m.diffCursor - (to - from))
	}
	return in
}

// goTo goes to line of file, with word marked on it, and u back.
func (m *Model) goTo(file string, line int, word string) tea.Cmd {
	m.closePlaces()
	m.pushJumpState()
	cmd := m.jumpTo(file, line)
	if m.diffAim != nil {
		m.diffAim.word = word
	}
	return cmd
}

// markWord marks word on the cursor's line, where it first is.
func (m *Model) markWord(word string) {
	m.markedName = nameMark{}
	if m.diffCursor < 0 || m.diffCursor >= len(m.diffLines) || !isCode(m.diffLines[m.diffCursor]) {
		return
	}
	text := diffPlain(m.diffLines[m.diffCursor])
	for _, w := range analysis.Words(text) {
		if text[w[0]:w[1]] == word {
			m.markedName = nameMark{line: m.diffCursor, from: w[0], to: w[1], word: word}
			return
		}
	}
}
