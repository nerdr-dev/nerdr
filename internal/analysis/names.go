package analysis

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// Ref is a line of a worktree's file with a name on it.
type Ref struct {
	File string
	Line int
	Text string
	// Decl is set when the line looks to define the name, and Local when
	// what it defines is seen in its own file alone, as a variable in a
	// function is.
	Decl, Local bool
}

// Found is where a name is in a worktree.
type Found struct {
	Refs []Ref
	// Uses is how many lines use the name without defining it: Refs has
	// the first of them only, when there are many.
	Uses int
	// Partial is set when the search stopped before it had seen all.
	Partial bool
}

const ident = `[\p{L}_$][\p{L}\p{N}_$]*`

var wordRe = regexp.MustCompile(ident)

// Words is where the names on line are, keywords too, as byte ranges.
func Words(line string) [][]int { return wordRe.FindAllStringIndex(line, -1) }

// HasWord reports whether name is one of line's Words.
func HasWord(line, name string) bool {
	return slices.ContainsFunc(Words(line), func(w []int) bool { return line[w[0]:w[1]] == name })
}

// The lines that define a name, in the languages most code is in. They are
// told by their looks, a line at a time: good enough to go to where a name
// is defined, with no compiler for each language.
var (
	// function name, class name, func (r T) name, pub fn name, …
	declRe = regexp.MustCompile(`^(\s*)(?:(?:export|default|declare|public|private|protected|internal|static|final|abstract|async|pub(?:\([^)]*\))?|unsafe|extern|open|override|sealed|data|inline|const|readonly|partial|suspend|virtual)\s+)*` +
		`(function|class|const|let|var|val|interface|type|enum|func|def|fn|fun|struct|trait|object|record|module|namespace|mod|union|protocol|typealias|static|#\s*define|macro_rules!)(?:\s*\*\s*|\s+)` +
		`(?:mut\s+|self\.|\([^)]*\)\s*)?(` + ident + `)(.*)$`)
	// const { a, b } = …, const [a, b] = …
	destructRe = regexp.MustCompile(`^(\s*)(?:export\s+)?(?:const|let|var)\s*[{\[]([^=]*)[}\]]\s*(?::[^=]+)?=`)
	// a, err := …, also after if, for and switch
	shortVarRe = regexp.MustCompile(`^\s*(?:(?:\}\s*else\s+)?(?:if|for|switch)\s+)?(` + ident + `(?:\s*,\s*` + ident + `)*)\s*:=`)
	// for (const x of …
	forRe = regexp.MustCompile(`^\s*for\s*(?:await\s*)?\(\s*(?:const|let|var)\s+(` + ident + `)`)
	// name struct {, in a group of Go's types
	groupedRe = regexp.MustCompile(`^\s+(` + ident + `)\s+(?:struct|interface)\s*\{`)
	// name: (a) => …, name = function …
	funcValueRe = regexp.MustCompile(`^\s*(?:(?:export|public|private|protected|static|readonly)\s+)*(` + ident + `)\s*[:=]\s*(?:async\s*)?(?:function\b|[(<].*=>|` + ident + `\s*=>)`)
	// NAME = …, at the start of the line
	assignRe = regexp.MustCompile(`^(` + ident + `)\s*(?::[^=]+)?=(?:[^=>~]|$)`)
	// name(a, b) {, with what comes before a method's name
	methodRe = regexp.MustCompile(`^\s*((?:[^\s()=;'"!|+{}/#]+\s+)*)[*&]*(?:` + ident + `::)*(` + ident + `)\s*(?:<[^()]*>)?\((.*)\)[^()=;]*\{\s*\}?\s*$`)
)

// notBeforeMethod are the words that make "word name(…) {" no method.
var notBeforeMethod = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "case": true, "else": true, "return": true,
	"await": true, "new": true, "throw": true, "go": true, "defer": true, "yield": true, "in": true,
	"of": true, "do": true, "not": true, "and": true, "or": true, "range": true, "match": true, "extends": true,
}

// proseExts are files whose lines define nothing, whatever they look like.
var proseExts = map[string]bool{
	".md": true, ".mdx": true, ".markdown": true, ".txt": true, ".rst": true, ".adoc": true,
	".json": true, ".jsonl": true, ".lock": true, ".html": true, ".svg": true, ".patch": true, ".diff": true, ".snap": true,
}

// blockArgExts are languages where "name(a) {" calls name with a block.
var blockArgExts = map[string]bool{
	".kt": true, ".kts": true, ".swift": true, ".scala": true, ".groovy": true, ".gradle": true,
}

// binds reports whether names, what is between the braces of a
// destructuring, gives a variable called name: in "error: err" that is err,
// and error only what it is read from.
func binds(names, name string) bool {
	return slices.ContainsFunc(Words(names), func(w []int) bool {
		return names[w[0]:w[1]] == name && !strings.HasPrefix(strings.TrimSpace(names[w[1]:]), ":")
	})
}

// Declares reports whether line, of file, looks to define name, and
// whether what it defines is local to the file.
func Declares(file, line, name string) (decl, local bool) {
	ext := strings.ToLower(path.Ext(file))
	if proseExts[ext] || len(line) > 1000 {
		return false, false
	}
	if m := declRe.FindStringSubmatch(line); m != nil && m[3] == name {
		after := strings.TrimSpace(m[4])
		if m[2] == "type" && (after == "" || after[0] == ',' || after[0] == '}') {
			return false, false // one of the names of an import
		}
		switch m[2] {
		case "const", "let", "var", "val":
			return true, m[1] != ""
		}
		return true, false
	}
	if m := destructRe.FindStringSubmatch(line); m != nil && binds(m[2], name) {
		return true, m[1] != ""
	}
	if m := shortVarRe.FindStringSubmatch(line); m != nil && HasWord(m[1], name) {
		return true, true
	}
	if m := forRe.FindStringSubmatch(line); m != nil && m[1] == name {
		return true, true
	}
	for _, re := range []*regexp.Regexp{groupedRe, funcValueRe, assignRe} {
		if m := re.FindStringSubmatch(line); m != nil && m[1] == name {
			return true, false
		}
	}
	if m := methodRe.FindStringSubmatch(line); m != nil && m[2] == name && !blockArgExts[ext] {
		if strings.Contains(m[3], "function") || strings.Contains(m[3], "func(") {
			return false, false // a call given a function
		}
		return !slices.ContainsFunc(strings.Fields(m[1]), func(w string) bool { return notBeforeMethod[w] }), false
	}
	return false, false
}
