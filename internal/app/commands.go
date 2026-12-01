package app

// commandOff says why command run cannot do anything now, or "". z v
// needs a second tab in the active tab's repository.
func (m *Model) commandOff(run string) string {
	switch run {
	case "t r", "a c":
		return m.reviewOff()
	case "t e":
		if m.Cur() == nil {
			return "no tab open"
		}
	case "C":
		if tabRepo(m.Cur()) == "" {
			return "a branch is stacked on a tab with one repository"
		}
	case "g r":
		return m.machineOf(m.Cur()).Core.ReposOff(m.Cur())
	case "a m":
		if len(m.fleet.Machines()) < 2 {
			return "connect to another machine first (d)"
		}
	case "l v":
		if m.splitTab() == nil && m.neighbour(m.Cur()) == nil {
			return "two tabs need a second tab in this repository"
		}
	}
	return ""
}
