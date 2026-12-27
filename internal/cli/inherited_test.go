package cli

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/asx8678/box/internal/host"
	"github.com/asx8678/box/internal/profile"
	"github.com/asx8678/box/internal/tui"
)

func TestDisallowReportsWildcardGroupAndPortMatches(t *testing.T) {
	d, proj := netHome(t)
	t.Chdir(proj)
	const folders = `[folder."~/code"]
hosts = ["*.example.com:8443", "one.test:443"]
groups = ["npm"]
[folder."~/code/shop"]
hosts = ["api.example.com:8443", "api.example.com:9443", "registry.npmjs.org", "one.test"]
`
	if err := os.WriteFile(profile.NetworkFoldersPath(d), []byte(folders), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ entry, source string }{
		{"api.example.com:8443", "~/code"},
		{"api.example.com:9443", ""},
		{"registry.npmjs.org", "~/code"},
		{"one.test", "~/code (port 443)"},
	} {
		var out bytes.Buffer
		code := disallow(host.OS{}, d, options{disallow: tt.entry, here: true}, nil, &out, &out)
		if code != 0 || !strings.HasPrefix(out.String(), "removed "+tt.entry+" from ~/code/shop") || strings.Contains(out.String(), "no longer allowed") {
			t.Errorf("removing %s: exit %d, %q", tt.entry, code, out.String())
		}
		if tt.source == "" && strings.Contains(out.String(), "still allowed") ||
			tt.source != "" && !strings.Contains(out.String(), "still allowed by "+tt.source) {
			t.Errorf("remaining source for %s: want %q, got %q", tt.entry, tt.source, out.String())
		}
	}
}

func TestBrowserUndoPreservesPromotedCustomHost(t *testing.T) {
	d, proj := netHome(t)
	t.Chdir(proj)
	saveProfile(t, d, "tool", "web", nil)
	row := blockedRow{entry: "api.example.com", program: "tool", profile: "web", folder: proj}
	_, undo, err := applyBlocked(host.OS{}, d, row, tui.AllowHost, false)
	if err != nil || undo == nil {
		t.Fatalf("allowing a host: %v, undo available %v", err, undo != nil)
	}
	if _, _, err := profile.Update(d, "tool", "web", func(p *profile.Profile) bool {
		p.Allow.Hosts, p.Allow.Public = p.Allow.Public, nil
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := undo(); err != nil {
		t.Fatal(err)
	}
	if a := loadProfile(t, d, "tool", "web").Allow; !slices.Equal(a.Hosts, []string{row.entry}) || len(a.Public) != 0 {
		t.Fatalf("undo changed the later custom setting: %+v", a)
	}
	var out bytes.Buffer
	if code := disallow(host.OS{}, d, options{disallow: row.entry}, []string{"tool"}, &out, &out); code != 0 {
		t.Fatalf("explicit disallow: exit %d, %s", code, out.String())
	}
	if a := loadProfile(t, d, "tool", "web").Allow; len(a.Hosts)+len(a.Public) != 0 {
		t.Fatalf("explicit disallow left the host: %+v", a)
	}
}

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
