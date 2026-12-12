package core

import (
	"testing"

	"github.com/nerdr-dev/nerdr/internal/store"
)

func TestSetupReportsExclusionErrors(t *testing.T) {
	dir := t.TempDir()
	p := projectSkills{dir: dir, paths: []string{dir}}
	store.SetDataDir(".nerdr")
	defer store.SetDataDir("")
	if failed := p.install(); len(failed) == 0 {
		t.Error("missing data exclusion warning")
	}
	if failed := p.exclude([]string{"/skills/"}); len(failed) == 0 {
		t.Error("missing skills exclusion warning")
	}
}
