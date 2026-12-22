package core

import (
	"reflect"
	"testing"
)

// A core speaks only of its own tabs: a ref of its that names another core
// of the client's is taken for one of its own.
func TestAdoptRefs(t *testing.T) {
	for _, to := range []string{"box", ""} {
		for _, named := range []string{"", "box", "other"} {
			ev := reflect.New(reflect.TypeFor[Event]()).Elem()
			ev.Set(reflect.ValueOf(StartedMsg{A: TabRef{Core: named, Tab: "t"}}))
			adoptRefs(ev, to)
			if got := ev.Interface().(StartedMsg).A; got != (TabRef{Core: to, Tab: "t"}) {
				t.Errorf("a ref naming %q from %q became %+v", named, to, got)
			}
		}
		zero := StartedMsg{}
		adoptRefs(reflect.ValueOf(&zero).Elem(), to)
		if zero.A != (TabRef{}) {
			t.Errorf("a zero ref became %+v", zero.A)
		}
	}
}
