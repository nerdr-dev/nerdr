package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nerdr-dev/nerdr/internal/proc"

	"github.com/BurntSushi/toml"
)

// The models an agent can be started with, as the agent itself lists
// them — nerdr keeps no list of its own, which would be out of date with
// the next release of any of them. Each lists them its own way: codex in
// the cache its /model picker reads, cursor, antigravity, grok and opencode
// with a command, copilot in its help on its config; claude names only
// its aliases, in its help. A kind with none of these has no list, and
// its model is typed in.

// AgentModel is a model an agent can be started with: ID is what it is
// given on the command line, Name what the agent calls it, if it says.
type AgentModel struct {
	ID, Name string
}

// modelsTimeout is how long an agent has to list its models.
const modelsTimeout = 15 * time.Second

// Models lists the models k can be started with, as the config runs it;
// none, with no error, for a kind that does not list them.
func Models(specs map[Kind]Spec, k Kind) ([]AgentModel, error) {
	if !TakesModel(k) {
		return nil, nil
	}
	switch k {
	case Codex:
		data, err := os.ReadFile(filepath.Join(codexHome(), "models_cache.json"))
		if err != nil {
			return nil, err
		}
		return codexModels(data)
	case Cursor:
		out, err := runListing(specs, k, "models")
		return cursorModels(out), err
	case Antigravity:
		out, err := runListing(specs, k, "models")
		return tabbedModels(out), err
	case Grok:
		out, err := runListing(specs, k, "models")
		return grokModels(out), err
	case OpenCode:
		out, err := runListing(specs, k, "models")
		return tabbedModels(out), err
	case Copilot:
		out, err := runListing(specs, k, "help", "config")
		if ms := copilotModels(out); len(ms) > 0 {
			return ms, nil
		}
		// A copilot that lists them in its help on --model instead.
		help, herr := runListing(specs, k, "--help")
		if ms := copilotChoices(help); len(ms) > 0 {
			return ms, nil
		}
		if err == nil {
			err = herr
		}
		return nil, err
	case Claude:
		out, err := runListing(specs, k, "--help")
		return claudeAliases(out), err
	}
	return nil, nil
}

// ModelsListing says where an agent asking for a review with k finds k's
// own names for its models: the command, or the file, nerdr reads them
// from. "" for a kind nerdr does not list.
func ModelsListing(k Kind) string {
	switch k {
	case Codex:
		return "the slugs in " + filepath.Join(codexHome(), "models_cache.json")
	case Cursor:
		return "cursor-agent models"
	case Antigravity:
		return "agy models"
	case Grok:
		return "grok models"
	case OpenCode:
		return "opencode models"
	case Copilot:
		return "copilot help config"
	case Claude:
		return "the --model aliases in claude --help, or a full model id"
	}
	return ""
}

// OwnModel is the model k starts with when nerdr names none, as far as
// can be told without starting it: the model flag on its command line in
// the config, opencode's config_model, or the model the agent's own
// settings give it. "" when none of them names one.
func OwnModel(specs map[Kind]Spec, k Kind) string {
	s := specFor(specs, k)
	flags := modelFlags[k]
	argv := append(append([]string{}, s.Command...), s.Args...)
	for i, a := range argv {
		for _, f := range flags {
			if a == f && i+1 < len(argv) {
				return argv[i+1]
			}
			if v, ok := strings.CutPrefix(a, f+"="); ok {
				return v
			}
		}
	}
	if k == OpenCode && s.ConfigModel != "" {
		return s.ConfigModel
	}
	home, _ := os.UserHomeDir()
	switch k {
	case Claude:
		return jsonModel(filepath.Join(claudeHome(), "settings.json"))
	case Codex:
		var c struct {
			Model string `toml:"model"`
		}
		if _, err := toml.DecodeFile(filepath.Join(codexHome(), "config.toml"), &c); err == nil {
			return c.Model
		}
	case Gemini:
		return jsonModel(filepath.Join(geminiHome(), "settings.json"))
	case Grok:
		var c struct {
			Models struct {
				Default string `toml:"default"`
			} `toml:"models"`
		}
		if _, err := toml.DecodeFile(filepath.Join(grokHome(), "config.toml"), &c); err == nil && modelID.MatchString(c.Models.Default) {
			return c.Models.Default
		}
	case Copilot:
		if home != "" {
			return jsonModel(filepath.Join(home, ".copilot", "config.json"))
		}
	case OpenCode:
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" && home != "" {
			dir = filepath.Join(home, ".config")
		}
		for _, name := range []string{"opencode.json", "opencode.jsonc", "config.json"} {
			if dir != "" {
				if m := jsonModel(filepath.Join(dir, "opencode", name)); m != "" {
					return m
				}
			}
		}
	}
	return ""
}

// jsonModel is the model named at the top of the JSON settings file at
// path: "model": "id", or "model": {"name": "id"} as gemini has it. The
// comments and trailing commas of JSONC are taken out first.
func jsonModel(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var top struct {
		Model json.RawMessage `json:"model"`
	}
	if json.Unmarshal(data, &top) != nil {
		data = trailingComma.ReplaceAll(lineComment.ReplaceAll(data, []byte("$1")), []byte("$1"))
		if json.Unmarshal(data, &top) != nil {
			return ""
		}
	}
	var id string
	if json.Unmarshal(top.Model, &id) != nil {
		var named struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(top.Model, &named) != nil {
			return ""
		}
		id = named.Name
	}
	if !modelID.MatchString(id) {
		return ""
	}
	return id
}

// Efforts lists the reasoning efforts k can be started with, by the id of
// the model they are for, those for any of its models under "". A model it
// says takes none has an empty list, and one it does not say of is not
// there.
func Efforts(specs map[Kind]Spec, k Kind) map[string][]string {
	switch k {
	case Codex:
		data, err := os.ReadFile(filepath.Join(codexHome(), "models_cache.json"))
		if err != nil {
			return nil
		}
		return codexEfforts(data)
	case OpenCode:
		out, _ := runListing(specs, k, "models", "--verbose")
		return openCodeEfforts(out)
	}
	flags := effortFlags[k]
	if len(flags) == 0 {
		return nil
	}
	if es := helpEfforts(runForHelp(specs, k), flags[0]); len(es) > 0 {
		return map[string][]string{"": es}
	}
	return nil
}

// codexEfforts reads the efforts of each model in codex's cache.
func codexEfforts(data []byte) map[string][]string {
	var cache struct {
		Models []struct {
			Slug   string `json:"slug"`
			Levels []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &cache) != nil {
		return nil
	}
	out := map[string][]string{}
	for _, m := range cache.Models {
		if m.Levels == nil {
			continue
		}
		out[m.Slug] = []string{}
		for _, l := range m.Levels {
			if ValidEffort(l.Effort) {
				out[m.Slug] = append(out[m.Slug], l.Effort)
			}
		}
	}
	return out
}

// openCodeEfforts reads `opencode models --verbose`: a model's id on a
// line, then what is known of it as JSON, its variants by name among it.
func openCodeEfforts(out string) map[string][]string {
	efforts := map[string][]string{}
	for out != "" {
		var id string
		id, out, _ = strings.Cut(out, "\n")
		if id = strings.TrimSpace(id); !modelID.MatchString(id) || !strings.HasPrefix(out, "{") {
			continue
		}
		var m struct {
			Variants json.RawMessage `json:"variants"`
		}
		dec := json.NewDecoder(strings.NewReader(out))
		if dec.Decode(&m) != nil {
			continue
		}
		out = out[dec.InputOffset():]
		if len(m.Variants) == 0 {
			continue
		}
		efforts[id] = []string{}
		for _, name := range keysInOrder(m.Variants) {
			if ValidEffort(name) {
				efforts[id] = append(efforts[id], name)
			}
		}
	}
	return efforts
}

// keysInOrder are the keys of the JSON object obj as it has them: from the
// least effort to the most, which a map would lose.
func keysInOrder(obj json.RawMessage) []string {
	dec := json.NewDecoder(bytes.NewReader(obj))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []string
	for dec.More() {
		t, err := dec.Token()
		name, ok := t.(string)
		var v json.RawMessage
		if err != nil || !ok || dec.Decode(&v) != nil {
			break
		}
		out = append(out, name)
	}
	return out
}

// helpEfforts reads the efforts listed in the description of flag in an
// agent's help: "(low, medium, high)", "(low|high)" or "[possible values:
// low, high]".
func helpEfforts(out, flag string) []string {
	m := effortList.FindStringSubmatch(helpOn(out, flag))
	if m == nil {
		return nil
	}
	return strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == '|' || r == ' ' })
}

// helpOn is what an agent's help says of flag, on one line.
func helpOn(out, flag string) string {
	var desc []string
	in := false
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, flag+" "):
			in = true
		case in && strings.HasPrefix(t, "-"):
			in = false
		}
		if in {
			desc = append(desc, t)
		}
	}
	return strings.Join(desc, " ")
}

// ValidEffort reports whether s can be the name of a reasoning effort,
// which goes on an agent's command line.
func ValidEffort(s string) bool { return effortName.MatchString(s) }

// runForHelp is k's help, as the config runs it, whether it writes it on
// stdout or, as agy does, on stderr.
func runForHelp(specs map[Kind]Spec, k Kind) string {
	argv, env := Command(specs, k)
	if len(argv) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), modelsTimeout)
	defer cancel()
	cmd := proc.Detach(exec.CommandContext(ctx, argv[0], append(slices.Clone(argv[1:]), "--help")...))
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = time.Second
	out, _ := proc.CombinedOutput(cmd)
	return string(out)
}

// runListing runs k, as the config runs it, with args, for what it
// writes.
func runListing(specs map[Kind]Spec, k Kind, args ...string) (string, error) {
	argv, env := Command(specs, k)
	if len(argv) == 0 {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), modelsTimeout)
	defer cancel()
	cmd := proc.Detach(exec.CommandContext(ctx, argv[0], append(append([]string{}, argv[1:]...), args...)...))
	cmd.Env = append(os.Environ(), env...)
	out, err := proc.Output(cmd)
	return string(out), err
}

// codexModels reads codex's cache of its models: those its picker lists,
// in its order.
func codexModels(data []byte) ([]AgentModel, error) {
	var cache struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
			Priority    int    `json:"priority"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	sort.SliceStable(cache.Models, func(i, j int) bool { return cache.Models[i].Priority < cache.Models[j].Priority })
	var out []AgentModel
	for _, m := range cache.Models {
		if m.Slug != "" && m.Visibility != "hide" {
			out = append(out, AgentModel{ID: m.Slug, Name: m.DisplayName})
		}
	}
	return out, nil
}

// cursorModels reads `cursor-agent models`: "id - Name" a line, under a
// heading.
func cursorModels(out string) []AgentModel {
	var models []AgentModel
	for _, l := range strings.Split(out, "\n") {
		id, name, ok := strings.Cut(strings.TrimSpace(l), " - ")
		if ok && modelID.MatchString(id) {
			models = append(models, AgentModel{ID: id, Name: strings.TrimSuffix(name, " (current, default)")})
		}
	}
	return models
}

// tabbedModels reads a listing of a model a line, its id first and what
// it is called after a tab, if anything: `agy models`, `opencode models`.
func tabbedModels(out string) []AgentModel {
	var models []AgentModel
	for _, l := range strings.Split(out, "\n") {
		id, name, _ := strings.Cut(strings.TrimSpace(l), "\t")
		if modelID.MatchString(id) {
			models = append(models, AgentModel{ID: id, Name: strings.TrimSpace(name)})
		}
	}
	return models
}

// grokModels reads `grok models`: one a line under "Available models:",
// the default marked "* grok-4.7 (default)".
func grokModels(out string) []AgentModel {
	var models []AgentModel
	in := false
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if !in {
			in = strings.HasPrefix(l, "Available models")
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(strings.TrimPrefix(l, "*"), "-"))
		if len(fields) > 0 && modelID.MatchString(fields[0]) {
			models = append(models, AgentModel{ID: fields[0]})
		}
	}
	return models
}

// copilotModels reads the models listed under `model` in `copilot help
// config`, a quoted name a line.
func copilotModels(out string) []AgentModel {
	var models []AgentModel
	in := false
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "`model`"):
			in = true
		case !in:
		case strings.HasPrefix(t, "- "):
			if id := strings.Trim(strings.TrimPrefix(t, "- "), `"'`+"`"); modelID.MatchString(id) {
				models = append(models, AgentModel{ID: id})
			}
		case t != "":
			if len(models) > 0 {
				return models
			}
		}
	}
	return models
}

// copilotChoices reads the models quoted in the description of --model
// in `copilot --help`, as some versions list them: (choices: "a", "b").
func copilotChoices(out string) []AgentModel {
	var models []AgentModel
	for _, q := range doubleQuoted.FindAllStringSubmatch(helpOn(out, "--model"), -1) {
		if modelID.MatchString(q[1]) {
			models = append(models, AgentModel{ID: q[1]})
		}
	}
	return models
}

// claudeAliases are the aliases claude's help gives for --model, quoted
// in its description ("an alias for the latest model (e.g. 'fable',
// 'opus', or 'sonnet')").
func claudeAliases(out string) []AgentModel {
	var models []AgentModel
	for _, q := range quoted.FindAllStringSubmatch(helpOn(out, "--model"), -1) {
		if modelID.MatchString(q[1]) {
			models = append(models, AgentModel{ID: q[1]})
		}
	}
	return models
}

var (
	// modelID is what a model's id looks like, to tell it from headings
	// and other text in a listing.
	modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]=-]*$`)
	quoted  = regexp.MustCompile(`'([^'\s]+)'`)
	// doubleQuoted is a word in double quotes.
	doubleQuoted = regexp.MustCompile(`"([^"\s]+)"`)
	effortName   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	// effortList is a list of efforts in a flag's help; see helpEfforts.
	effortList = regexp.MustCompile(`[(\[](?:possible values: )?([a-z]+(?:(?:, ?|\|)[a-z]+)+)[)\]]`)
	// lineComment is a // comment to the end of a line, after what is
	// kept ($1), outside a string; trailingComma a comma before } or ].
	lineComment   = regexp.MustCompile(`(?m)^((?:[^"/\n]|"(?:[^"\\\n]|\\.)*")*)//.*$`)
	trailingComma = regexp.MustCompile(`,(\s*[}\]])`)
)
