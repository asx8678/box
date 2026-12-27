package cli

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/asx8678/box/internal/host"
	"github.com/asx8678/box/internal/profile"
)

func TestDisallowReportsInheritedDuplicates(t *testing.T) {
	d, proj := netHome(t)
	t.Chdir(proj)
	saveProfile(t, d, "tool", "web", func(p *profile.Profile) {
		p.Allow.Public = []string{"api.example.com"}
		p.Allow.Groups = []string{"npm"}
	})
	const folders = `[folder."~/code"]
hosts = ["api.example.com"]
groups = ["npm"]
[folder."~/code/shop"]
hosts = ["api.example.com"]
groups = ["npm"]
`
	if err := os.WriteFile(profile.NetworkFoldersPath(d), []byte(folders), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, o := range []options{
		{here: true, disallow: "api.example.com"},
		{here: true, disallowGroup: "npm"},
		{disallow: "api.example.com"},
		{disallowGroup: "npm"},
	} {
		var out bytes.Buffer
		var args []string
		if !o.here {
			args = []string{"tool"}
		}
		if code := disallow(host.OS{}, d, o, args, &out, &out); code != 0 ||
			!strings.Contains(out.String(), "still allowed by ~/code") || strings.Contains(out.String(), "no longer allowed") {
			t.Errorf("disallow %+v: exit %d, %q", o, code, out.String())
		}
	}
	n, err := profile.LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	parent := n.Folder["~/code"]
	if len(n.Folder) != 1 || !slices.Equal(parent.Groups, []string{"npm"}) || !slices.Equal(parent.Hosts, []string{"api.example.com"}) {
		t.Fatalf("expected only the parent settings, got %+v", n.Folder)
	}
	if a := loadProfile(t, d, "tool", "web").Allow; len(a.Public)+len(a.Groups) != 0 {
		t.Fatalf("profile entries were not removed: %+v", a)
	}
}
