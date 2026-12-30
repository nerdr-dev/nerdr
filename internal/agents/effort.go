package agents

import "strings"

// OwnEffort is the effort named for an agent to run at its own.
const OwnEffort = "default"

// WithoutEffort is args, k's, without those that give it an effort.
func WithoutEffort(k Kind, args []string) []string {
	if k != Codex {
		return withoutFlags(args, effortFlags[k])
	}
	sets := func(v string) bool {
		key, _, ok := strings.Cut(v, "=")
		return ok && strings.TrimSpace(key) == codexEffort
	}
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if (a == "-c" || a == "--config") && i+1 < len(args) {
			if !sets(args[i+1]) {
				out = append(out, a, args[i+1])
			}
			i++
			continue
		}
		v, ok := strings.CutPrefix(a, "--config=")
		if !ok && !strings.HasPrefix(a, "--") {
			v, ok = strings.CutPrefix(a, "-c")
			v = strings.TrimPrefix(v, "=")
		}
		if !ok || !sets(v) {
			out = append(out, a)
		}
	}
	return out
}

// WithoutModel is args, k's, without those that give it a model.
func WithoutModel(k Kind, args []string) []string { return withoutFlags(args, modelFlags[k]) }
