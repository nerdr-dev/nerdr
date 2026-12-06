//go:build !linux && !darwin

package tabprocs

// list finds nothing where nerdr cannot read other processes' environment.
func list() []Proc { return nil }

type handle struct{}

func open(Proc) (handle, bool) { return handle{}, false }
func (handle) term() bool      { return false }
func (handle) kill()           {}
func (handle) close()          {}
func (handle) alive() bool     { return false }
