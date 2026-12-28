package review

import (
	"sort"
	"strings"

	"github.com/nerdr-dev/nerdr/internal/git"

	tea "charm.land/bubbletea/v2"
)

// treeNode is a directory (isDir) or file in the changed-files tree. Sections
// are synthetic directory nodes whose path is prefixed with "#".
type treeNode struct {
	name      string
	path      string // dir path, file path, or "#section"
	isDir     bool
	status    string // file status code (files only)
	children  []*treeNode
	fileCount int // changed files in the subtree (dirs only)
}

type flatRow struct {
	node  *treeNode
	depth int
}

// sectionPeek holds the file opened by following a reference out of the
// change set, so the tree marks what the diff pane is actually showing
// instead of leaving the previously selected file highlighted.
const sectionPeek = "not in this change · u back"

const (
	sectionChanged = "changed"
	sectionNew     = "new"
	sectionDeleted = "deleted"
)

func classify(code string) string {
	if code == "??" || (len(code) > 0 && code[0] == 'A') {
		return sectionNew
	}
	if len(code) > 0 && (code[0] == 'D' || (len(code) > 1 && code[1] == 'D')) {
		return sectionDeleted
	}
	return sectionChanged
}

// peekNode builds the synthetic section for a peeked file.
func peekNode(path string) *treeNode {
	root := &treeNode{name: sectionPeek, path: "#" + sectionPeek, isDir: true}
	root.children = append(root.children, &treeNode{name: path, path: path})
	computeCount(root)
	return root
}

// statusMark is the one-letter kind shown against a file: m)odified,
// n)ew, d)eleted. The raw porcelain codes it derives from ("??", " M",
// "A ", …) are precise but need decoding; the split they used to drive —
// separate sections per kind — scattered files that belong together.
func statusMark(code string) string {
	if strings.TrimSpace(code) == "" {
		return " " // the peeked file isn't part of the change set
	}
	switch classify(code) {
	case sectionNew:
		return "n"
	case sectionDeleted:
		return "d"
	default:
		return "m"
	}
}

// dirOf returns the folder a path sits in, "" for a file at the root.
func dirOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func computeCount(n *treeNode) int {
	if !n.isDir {
		return 1
	}
	c := 0
	for _, ch := range n.children {
		c += computeCount(ch)
	}
	n.fileCount = c
	return c
}

// isExpanded reports whether a directory node is expanded. Sections default to
// expanded; nested directories default to collapsed until toggled.
func (m *Model) isExpanded(n *treeNode) bool {
	if v, ok := m.expanded[n.path]; ok {
		return v
	}
	return strings.HasPrefix(n.path, "#")
}

// flatRows flattens the tree into the currently visible rows.
func (m *Model) flatRows() []flatRow {
	var out []flatRow
	var walk func(nodes []*treeNode, depth int)
	walk = func(nodes []*treeNode, depth int) {
		for _, n := range nodes {
			out = append(out, flatRow{node: n, depth: depth})
			if n.isDir && m.isExpanded(n) {
				walk(n.children, depth+1)
			}
		}
	}
	walk(m.tree, 0)
	return out
}

// currentFile returns the path of the file under the cursor, if any.
func (m *Model) currentFile() (string, bool) {
	rows := m.flatRows()
	if m.cursor < 0 || m.cursor >= len(rows) || rows[m.cursor].node.isDir {
		return "", false
	}
	return rows[m.cursor].node.path, true
}

// sectionFolder prefixes the folder nodes of the folder tree. Like the
// other sections they start expanded (see isExpanded): the point of the
// tree is to see every file where it lives.
const sectionFolder = "#folder/"

// buildFolderTree lists the changed files in their folders, as GitHub's
// file tree does: folders first, then files, each by name, and a folder
// holding nothing but one other folder joined with it ("internal/review")
// rather than taking a row of its own.
func buildFolderTree(files []git.FileStatus) []*treeNode {
	root := &treeNode{isDir: true}
	dirs := map[string]*treeNode{"": root}
	var dirFor func(p string) *treeNode
	dirFor = func(p string) *treeNode {
		if d, ok := dirs[p]; ok {
			return d
		}
		d := &treeNode{name: baseName(p), path: sectionFolder + p, isDir: true}
		dirs[p] = d
		parent := dirFor(dirOf(p))
		parent.children = append(parent.children, d)
		return d
	}
	for _, f := range files {
		d := dirFor(dirOf(f.Path))
		d.children = append(d.children, &treeNode{name: baseName(f.Path), path: f.Path, status: f.Code})
	}
	var tidy func(n *treeNode)
	tidy = func(n *treeNode) {
		for _, c := range n.children {
			if !c.isDir {
				continue
			}
			for len(c.children) == 1 && c.children[0].isDir {
				only := c.children[0]
				c.name += "/" + only.name
				c.path = only.path
				c.children = only.children
			}
			tidy(c)
		}
		sort.SliceStable(n.children, func(i, j int) bool {
			a, b := n.children[i], n.children[j]
			if a.isDir != b.isDir {
				return a.isDir
			}
			return a.name < b.name
		})
	}
	tidy(root)
	computeCount(root)
	return root.children
}

// toggleNotes is d: whether what the agent said each file is for stands
// behind its name.
func (m *Model) toggleNotes() tea.Cmd {
	m.hideNotes = !m.hideNotes
	switch {
	case m.orderIndex.Len() == 0:
		m.setToast("no explanation for this branch — " + m.askForOne())
	case m.hideNotes:
		m.setToast("explanations hidden · d shows them")
	default:
		m.setToast("the explanation behind each file · d hides it · e all of it")
	}
	return nil
}
