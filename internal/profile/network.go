package profile

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/BurntSushi/toml"

	"github.com/asx8678/box/internal/host"
)

// Network holds the network settings that belong to no single profile: the
// user's own named groups, and what each folder allows on top of the
// profile that runs in it. They only matter to a restricted network.
//
// They live in two files in box's config folder, which no box can see:
// network.toml, which the user writes and box only reads, and
// network-folders.toml, which box also writes.
type Network struct {
	// Own are the user's groups. Their hosts were typed by the user, so
	// like a profile's custom hosts they may lead into the LAN.
	Own []NetGroup
	// Folder is what a folder allows for every restricted program run in
	// it or below it. Keys are as written: an absolute path or "~/…".
	Folder map[string]FolderAllow
	// Mute are hosts box no longer reports as blocked. They stay blocked.
	Mute []string

	path  string            // network-folders.toml
	canon map[string]string // Folder key → its canonical path
}

// FolderAllow is what one folder adds to the profiles run in it.
type FolderAllow struct {
	Groups []string `toml:"groups,omitempty"` // box's groups or the user's own
	// Hosts were allowed from the list of blocked ones, so they may not
	// resolve to a private address. A server on the LAN goes in a group of
	// the user's own.
	Hosts []string `toml:"hosts,omitempty"`
}

// OwnKind is the kind of the user's own groups.
const OwnKind = "own"

// NetworkPath is the file with the user's own groups.
func NetworkPath(d Dirs) string { return filepath.Join(d.Config, "network.toml") }

// NetworkFoldersPath is the file with what each folder allows.
func NetworkFoldersPath(d Dirs) string { return filepath.Join(d.Config, "network-folders.toml") }

type networkFile struct {
	Group []struct {
		ID    string   `toml:"id"`
		Label string   `toml:"label"`
		Note  string   `toml:"note"`
		Hosts []string `toml:"hosts"`
	} `toml:"group"`
}

type foldersFile struct {
	Mute   []string               `toml:"mute,omitempty"`
	Folder map[string]FolderAllow `toml:"folder,omitempty"`
}

// LoadNetwork reads both files; a missing one is empty. Like a profile,
// each must be owned by the user and not writable by anyone else, and a
// mistake in one is an error, not something to guess around: these files
// decide what a sandbox may reach.
func LoadNetwork(h host.Host, d Dirs) (*Network, error) {
	n := &Network{Folder: map[string]FolderAllow{}, path: NetworkFoldersPath(d), canon: map[string]string{}}
	var nf networkFile
	if err := decodeOwned(NetworkPath(d), &nf); err != nil {
		return nil, err
	}
	for _, g := range nf.Group {
		group := NetGroup{ID: g.ID, Label: g.Label, Kind: OwnKind, Note: g.Note, Hosts: g.Hosts}
		if group.Label == "" {
			group.Label = g.ID
		}
		if err := n.checkOwn(group); err != nil {
			return nil, fmt.Errorf("%s: %w", NetworkPath(d), err)
		}
		n.Own = append(n.Own, group)
	}
	var ff foldersFile
	if err := decodeOwned(n.path, &ff); err != nil {
		return nil, err
	}
	n.Mute = ff.Mute
	for key, fa := range ff.Folder {
		expanded, err := Expand(key, d.Home)
		if err != nil {
			return nil, fmt.Errorf("%s: folder %w", n.path, err)
		}
		// The folder box runs in is canonical, so the key is compared that
		// way; one that can't be resolved is compared as written.
		if c, err := Canonical(h, expanded); err == nil {
			expanded = c
		}
		n.Folder[key], n.canon[key] = fa, expanded
	}
	if err := n.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", n.path, err)
	}
	return n, nil
}

// decodeOwned reads the TOML file at path into v, refusing unknown keys
// and a file someone else could have written. A missing file leaves v empty.
func decodeOwned(path string, v any) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	}
	if err := checkOwner(path); err != nil {
		return err
	}
	md, err := toml.DecodeFile(path, v)
	if err == nil && len(md.Undecoded()) > 0 {
		err = fmt.Errorf("unknown key %s", md.Undecoded()[0])
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// checkOwn says why g can't be one of the user's groups, given the ones
// read so far.
func (n *Network) checkOwn(g NetGroup) error {
	switch {
	case !ValidName(g.ID):
		return fmt.Errorf("group id %q is not a valid name", g.ID)
	case slices.ContainsFunc(netGroups(), func(b NetGroup) bool { return b.ID == g.ID }):
		return fmt.Errorf("group %q: box already has a group with that name", g.ID)
	case slices.ContainsFunc(n.Own, func(o NetGroup) bool { return o.ID == g.ID }):
		return fmt.Errorf("group %q is defined twice", g.ID)
	}
	for _, h := range g.Hosts {
		if err := CheckHost(h); err != nil {
			return fmt.Errorf("group %q: %w", g.ID, err)
		}
	}
	return nil
}

// check validates what each folder allows and the muted hosts.
func (n *Network) check() error {
	for _, h := range n.Mute {
		if err := CheckHost(h); err != nil {
			return fmt.Errorf("mute: %w", err)
		}
	}
	for _, key := range n.keys() {
		if _, err := Expand(key, "/"); err != nil {
			return fmt.Errorf("folder %w", err)
		}
		fa := n.Folder[key]
		for i, id := range fa.Groups {
			if _, ok := n.Group(id); !ok {
				return fmt.Errorf("folder %s lists group %q, which doesn't exist: remove it there, or define it in network.toml", key, id)
			}
			if slices.Contains(fa.Groups[:i], id) {
				return fmt.Errorf("folder %s lists group %q twice", key, id)
			}
		}
		for i, h := range fa.Hosts {
			if err := CheckHost(h); err != nil {
				return fmt.Errorf("folder %s: %w", key, err)
			}
			if slices.Contains(fa.Hosts[:i], h) {
				return fmt.Errorf("folder %s lists %q twice", key, h)
			}
		}
	}
	return nil
}

// keys are the Folder keys, sorted.
func (n *Network) keys() []string {
	keys := make([]string, 0, len(n.Folder))
	for key := range n.Folder {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Groups are the groups a folder can turn on: box's, then the user's own.
// A nil Network has only box's.
func (n *Network) Groups() []NetGroup {
	if n == nil {
		return NetGroups()
	}
	return append(NetGroups(), n.Own...)
}

// Group finds one of Groups by its id.
func (n *Network) Group(id string) (NetGroup, bool) {
	groups := n.Groups()
	i := slices.IndexFunc(groups, func(g NetGroup) bool { return g.ID == id })
	if i < 0 {
		return NetGroup{}, false
	}
	return groups[i], true
}

// Over returns the keys of the folders that are dir or lie above it,
// outermost first. dir must be canonical.
func (n *Network) Over(dir string) []string {
	if n == nil || dir == "" {
		return nil
	}
	var keys []string
	for _, key := range n.keys() {
		if Within(dir, n.canon[key]) {
			keys = append(keys, key)
		}
	}
	sort.SliceStable(keys, func(i, j int) bool { return len(n.canon[keys[i]]) < len(n.canon[keys[j]]) })
	return keys
}

// Allowed lists everything a restricted run of p in dir may reach: what
// the profile allows, then what dir and each folder above it add. A nil
// Network adds nothing.
func (n *Network) Allowed(p Profile, dir string) []AllowSet {
	sets := p.Allowed()
	for _, key := range n.Over(dir) {
		fa := n.Folder[key]
		for _, id := range fa.Groups {
			if g, ok := n.Group(id); ok && !slices.Contains(p.Allow.Groups, id) {
				sets = append(sets, AllowSet{Name: id + ", for " + key, Hosts: g.Hosts, Custom: g.Kind == OwnKind})
			}
		}
		if len(fa.Hosts) > 0 {
			sets = append(sets, AllowSet{Name: "unblocked for " + key, Hosts: fa.Hosts})
		}
	}
	return sets
}

// On lists the groups in effect for p in dir: the profile's, then the
// folders'.
func (n *Network) On(p Profile, dir string) []string {
	on := slices.Clone(p.Allow.Groups)
	for _, key := range n.Over(dir) {
		on = append(on, n.Folder[key].Groups...)
	}
	return on
}

// key is the Folder key for the canonical folder dir: the one it already
// has, however it was written, or dir itself.
func (n *Network) key(dir string) string {
	for _, key := range n.keys() {
		if n.canon[key] == dir {
			return key
		}
	}
	n.canon[dir] = dir
	return dir
}

// AllowHost adds host to what the canonical folder dir allows. It reports
// false if dir already listed it.
func (n *Network) AllowHost(dir, host string) bool {
	key := n.key(dir)
	fa := n.Folder[key]
	if slices.Contains(fa.Hosts, host) {
		return false
	}
	fa.Hosts = append(fa.Hosts, host)
	n.Folder[key] = fa
	return true
}

// AllowGroup turns group id on for the canonical folder dir. It reports
// false if it was on there already.
func (n *Network) AllowGroup(dir, id string) bool {
	key := n.key(dir)
	fa := n.Folder[key]
	if slices.Contains(fa.Groups, id) {
		return false
	}
	fa.Groups = append(fa.Groups, id)
	n.Folder[key] = fa
	return true
}

// MuteHost stops box reporting host as blocked. It reports false if it
// was muted already.
func (n *Network) MuteHost(host string) bool {
	if slices.Contains(n.Mute, host) {
		return false
	}
	n.Mute = append(n.Mute, host)
	return true
}

// DisallowHost takes host out of what the canonical folder dir allows. It
// reports false if dir itself didn't list it.
func (n *Network) DisallowHost(dir, host string) bool {
	key := n.key(dir)
	fa := n.Folder[key]
	i := slices.Index(fa.Hosts, host)
	if i < 0 {
		return false
	}
	fa.Hosts = slices.Delete(slices.Clone(fa.Hosts), i, i+1)
	n.Folder[key] = fa
	return true
}

// DisallowGroup turns group id off for the canonical folder dir. It
// reports false if dir itself hadn't turned it on.
func (n *Network) DisallowGroup(dir, id string) bool {
	key := n.key(dir)
	fa := n.Folder[key]
	i := slices.Index(fa.Groups, id)
	if i < 0 {
		return false
	}
	fa.Groups = slices.Delete(slices.Clone(fa.Groups), i, i+1)
	n.Folder[key] = fa
	return true
}

// Unmute has box report host again. It reports false if it wasn't muted.
func (n *Network) Unmute(host string) bool {
	i := slices.Index(n.Mute, host)
	if i < 0 {
		return false
	}
	n.Mute = slices.Delete(slices.Clone(n.Mute), i, i+1)
	return true
}

// Save checks and writes network-folders.toml. Like a profile it is
// rewritten whole, so comments added by hand aren't kept; network.toml,
// the user's own file, is never written.
func (n *Network) Save() error {
	if err := n.check(); err != nil {
		return err
	}
	ff := foldersFile{Mute: n.Mute, Folder: map[string]FolderAllow{}}
	for key, fa := range n.Folder {
		if len(fa.Groups)+len(fa.Hosts) > 0 {
			ff.Folder[key] = fa
		}
	}
	buf := bytes.NewBufferString("# What each folder allows on a restricted network, on top of the profile run\n" +
		"# in it, and the blocked hosts box no longer reports (mute). box writes this\n" +
		"# file (box --allow --here, box --blocked) and doesn't keep comments in it;\n" +
		"# groups of your own go in network.toml, which box only reads.\n\n")
	if err := toml.NewEncoder(buf).Encode(ff); err != nil {
		return err
	}
	return WriteAtomic(n.path, buf.Bytes())
}
