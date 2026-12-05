package profile

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asx8678/box/internal/host"
)

// netDirs is a throwaway home with box's config folder in it.
func netDirs(t *testing.T) Dirs {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := Dirs{Home: home, Config: filepath.Join(home, ".config/box")}
	if err := os.MkdirAll(d.Config, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

func setNames(sets []AllowSet) []string {
	var names []string
	for _, s := range sets {
		names = append(names, s.Name)
	}
	return names
}

func TestNetworkFoldersAddToTheProfile(t *testing.T) {
	d := netDirs(t)
	shop := filepath.Join(d.Home, "code/shop")
	os.MkdirAll(filepath.Join(shop, "api"), 0o755)
	os.WriteFile(NetworkPath(d), []byte(`
[[group]]
id = "company"
hosts = ["wiki.corp.example", "registry.example.com:8443"]
`), 0o600)
	os.WriteFile(NetworkFoldersPath(d), []byte(`
mute = ["telemetry.example.com"]

[folder."~/code"]
groups = ["npm"]

[folder."`+shop+`"]
groups = ["company", "github"]
hosts = ["api.stripe.com"]
`), 0o600)
	n, err := LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	p := Default("tool")
	p.Allow = Allow{Groups: []string{"github"}, Hosts: []string{"typed.example"}, Public: []string{"clicked.example"}}

	// A folder's settings reach the folders below it, outermost first; a
	// group the profile already has isn't listed twice.
	sets := n.Allowed(p, filepath.Join(shop, "api"))
	want := []string{"github", "custom", "unblocked", "npm, for ~/code", "company, for " + shop, "unblocked for " + shop}
	if got := setNames(sets); !slices.Equal(got, want) {
		t.Errorf("sets %q\nwant %q", got, want)
	}
	// Only what the user typed may lead into the LAN: the profile's custom
	// hosts and a group of their own, not hosts allowed with a click.
	for _, s := range sets {
		if typed := s.Name == "custom" || strings.HasPrefix(s.Name, "company"); s.Custom != typed {
			t.Errorf("%s: Custom=%v", s.Name, s.Custom)
		}
	}
	if got := setNames(n.Allowed(p, filepath.Join(d.Home, "other"))); !slices.Equal(got, want[:3]) {
		t.Errorf("another folder got %q", got)
	}
	if got := n.On(p, shop); !slices.Equal(got, []string{"github", "npm", "company", "github"}) {
		t.Errorf("groups on: %q", got)
	}
	// No shared settings at all is the profile alone.
	var none *Network
	if got := setNames(none.Allowed(p, shop)); !slices.Equal(got, want[:3]) {
		t.Errorf("nil network: %q", got)
	}
}

func TestNetworkSaveRoundTrip(t *testing.T) {
	d := netDirs(t)
	proj := filepath.Join(d.Home, "proj")
	os.MkdirAll(proj, 0o755)
	groups := "# mine\n[[group]]\nid = \"company\"\nhosts = [\"wiki.corp.example\"]\n"
	os.WriteFile(NetworkPath(d), []byte(groups), 0o600)
	os.WriteFile(NetworkFoldersPath(d), []byte("[folder.\"~/proj\"]\nhosts = [\"a.example.com\"]\n"), 0o600)
	n, err := LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	// The folder keeps the key it was written with.
	if !n.AllowHost(proj, "b.example.com") || n.AllowHost(proj, "a.example.com") {
		t.Error("AllowHost: a new host must be added once, a listed one not again")
	}
	if !n.AllowGroup(proj, "company") || n.AllowGroup(proj, "company") || !n.MuteHost("noise.example.com") || n.MuteHost("noise.example.com") {
		t.Error("AllowGroup or MuteHost didn't report what changed")
	}
	if err := n.Save(); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(NetworkFoldersPath(d))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	again, err := LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	fa := again.Folder["~/proj"]
	if len(again.Folder) != 1 || !slices.Equal(fa.Hosts, []string{"a.example.com", "b.example.com"}) ||
		!slices.Equal(fa.Groups, []string{"company"}) || !slices.Equal(again.Mute, []string{"noise.example.com"}) {
		t.Errorf("after the round trip: %+v, mute %v", again.Folder, again.Mute)
	}
	// The user's own file is never rewritten.
	if data, _ := os.ReadFile(NetworkPath(d)); string(data) != groups {
		t.Errorf("network.toml changed:\n%s", data)
	}
}

func TestNetworkFilesAreChecked(t *testing.T) {
	for name, tt := range map[string]struct{ groups, folders, want string }{
		"a host that isn't one":       {"[[group]]\nid = \"x\"\nhosts = [\"*.com\"]\n", "", "every host under"},
		"a name box uses":             {"[[group]]\nid = \"npm\"\n", "", "already has a group"},
		"a program's group name":      {"[[group]]\nid = \"kiro\"\n", "", "already has a group"},
		"a group twice":               {"[[group]]\nid = \"x\"\n[[group]]\nid = \"x\"\n", "", "defined twice"},
		"an unknown key":              {"[[group]]\nid = \"x\"\nkind = \"program\"\n", "", "unknown key"},
		"a folder's unknown group":    {"", "[folder.\"/p\"]\ngroups = [\"gone\"]\n", "doesn't exist"},
		"a folder that isn't a path":  {"", "[folder.\"proj\"]\nhosts = [\"a.example.com\"]\n", "must start with"},
		"a folder's bad host":         {"", "[folder.\"/p\"]\nhosts = [\"10.0.0.0/24\"]\n", "ranges"},
		"a muted host that isn't one": {"", "mute = [\"*\"]\n", "mute"},
	} {
		d := netDirs(t)
		os.WriteFile(NetworkPath(d), []byte(tt.groups), 0o600)
		os.WriteFile(NetworkFoldersPath(d), []byte(tt.folders), 0o600)
		if _, err := LoadNetwork(host.OS{}, d); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want one containing %q", name, err, tt.want)
		}
	}
	// Whoever can write these files decides what a sandbox may reach.
	d := netDirs(t)
	os.WriteFile(NetworkPath(d), nil, 0o666)
	os.Chmod(NetworkPath(d), 0o666)
	if _, err := LoadNetwork(host.OS{}, d); err == nil || !strings.Contains(err.Error(), "writable") {
		t.Errorf("a file others can write: err = %v", err)
	}
	// Neither file existing is fine.
	if n, err := LoadNetwork(host.OS{}, netDirs(t)); err != nil || len(n.Groups()) != len(NetGroups()) {
		t.Errorf("no files: %v", err)
	}
}

func TestClickedHostsAreValidatedAndKeptApart(t *testing.T) {
	p := Default("tool")
	p.Allow = Allow{Hosts: []string{"a.example.com"}, Public: []string{"a.example.com", "*.com"}}
	err := p.Validate("tool")
	if err == nil || !strings.Contains(err.Error(), "listed twice") || !strings.Contains(err.Error(), "allow.public") {
		t.Errorf("err = %v", err)
	}
	p.Allow.Public = []string{"b.example.com"}
	data := filepath.Join(t.TempDir(), "p.toml")
	if err := Save(data, p); err != nil {
		t.Fatal(err)
	}
	got, err := Load(data, "tool")
	if err != nil || !slices.Equal(got.Allow.Public, []string{"b.example.com"}) {
		t.Errorf("round trip: %+v, %v", got.Allow, err)
	}
}

func TestWildcardsOnSharedSuffixes(t *testing.T) {
	// A registry's suffix is never one owner's.
	for _, bad := range []string{"*.co.uk", "*.com.au", "*.co.jp:8443"} {
		if err := CheckHost(bad); err == nil || !strings.Contains(err.Error(), "anyone can register") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// A company's shared suffix may be wanted (box's own lists hold some),
	// so it is allowed, and named so that the user can be told.
	for entry, suffix := range map[string]string{
		"*.github.io": "github.io", "*.githubusercontent.com": "githubusercontent.com", "*.s3.amazonaws.com:443": "s3.amazonaws.com",
		"*.example.com": "", "*.me.github.io": "", "github.io": "", "10.0.0.5": "",
	} {
		if err := CheckHost(entry); err != nil {
			t.Errorf("%q refused: %v", entry, err)
		}
		if got := EveryonesWildcard(entry); got != suffix {
			t.Errorf("EveryonesWildcard(%q) = %q, want %q", entry, got, suffix)
		}
	}
}
