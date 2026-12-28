package main

// InventoryReport describes this device only. Counts distinguish a source,
// a physical installation and the paths through which agents can see it.
type InventoryReport struct {
	Items                                 []Installation
	Diagnostics                           []Issue
	Skills, Copies, Entrances, Historical int
	Cancelled                             bool
}

type Installation struct {
	ID, Name, Original, Directory, Project, Scope  string
	Manager, Maintenance, Distribution, SafeSource string
	Last, Baseline                                 string
	Count                                          int
	Present, Ambiguous                             bool
	Entries                                        []Entrance
	Sources                                        []Evidence
	Issues                                         []Issue
}

type Entrance struct {
	Agent, Path, Project, Scope string
	Link                        string `json:",omitempty"`
}
type Evidence struct {
	Manager, Repo, Path, Ref, Commit, Hash, Algorithm, Kind, Origin string
	// Local UI only. Dir is a declared folder, From an unverified hint.
	// Neither grants read access or belongs in a shareable source or CLI JSON.
	Dir, From, Agents string
}
type Issue struct{ Code, Message string }
type FileDiff struct {
	Added, Missing, Changed []string
	Issues                  []Issue
}
