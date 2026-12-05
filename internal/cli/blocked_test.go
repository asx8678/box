package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asx8678/box/internal/egress"
	"github.com/asx8678/box/internal/host"
	"github.com/asx8678/box/internal/profile"
	"github.com/asx8678/box/internal/tui"
)

// netHome is a throwaway home with box's folders and a project in it.
func netHome(t *testing.T) (profile.Dirs, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := profile.Dirs{Home: home, Config: filepath.Join(home, ".config/box"),
		Data: filepath.Join(home, ".local/share/box"), State: filepath.Join(home, ".local/state/box")}
	proj := filepath.Join(home, "code/shop")
	for _, dir := range []string{d.Config, proj} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return d, proj
}

func saveProfile(t *testing.T, d profile.Dirs, program, name string, edit func(*profile.Profile)) {
	t.Helper()
	p := profile.Default(program)
	p.Network = profile.NetRestricted
	if edit != nil {
		edit(&p)
	}
	if err := profile.Save(profile.Path(d, program, name), p); err != nil {
		t.Fatal(err)
	}
}

func loadProfile(t *testing.T, d profile.Dirs, program, name string) profile.Profile {
	t.Helper()
	p, err := profile.Load(profile.Path(d, program, name), program)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func block(l *netLog, host string, port uint16, reason string) {
	l.write(egress.Event{Host: host, Port: port, Reason: reason})
}

const notAllowed = "not in the allowed network"

func TestBlockedRows(t *testing.T) {
	d, proj := netHome(t)
	other := filepath.Join(d.Home, "code/other")
	saveProfile(t, d, "tool", "default", func(p *profile.Profile) { p.Allow.Hosts = []string{"typed.example.com"} })
	os.WriteFile(profile.NetworkFoldersPath(d), []byte("mute = [\"telemetry.example.com\"]\n\n"+
		"[folder.\""+proj+"\"]\nhosts = [\"allowed-here.example.com\"]\n"), 0o600)

	// A line from before box logged the folder still counts.
	os.MkdirAll(d.State, 0o700)
	os.WriteFile(netLogPath(d), []byte("2020-01-01T00:00:00Z\ttool/default\tblocked\told.example.com:443\t"+notAllowed+"\n"), 0o600)
	l := openNetLog(d, "tool/default", proj)
	for range 3 {
		block(l, "a.example.com", 443, notAllowed)
	}
	block(l, "registry.npmjs.org", 443, notAllowed)
	block(l, "API.Example.org.", 8443, notAllowed)
	block(l, "foo.co.uk", 443, notAllowed)
	block(l, "lan.example.com", 443, "resolves only to private addresses")
	// None of these is offered: muted, allowed in this folder by now, typed
	// by the user (so allowed even into the LAN), and not a host at all.
	block(l, "telemetry.example.com", 443, notAllowed)
	block(l, "allowed-here.example.com", 443, notAllowed)
	block(l, "typed.example.com", 443, "resolves only to private addresses")
	block(l, "evil\n\x1b[31m", 443, notAllowed)
	l.close()
	elsewhere := openNetLog(d, "tool/default", other)
	block(elsewhere, "a.example.com", 443, notAllowed)
	block(elsewhere, "allowed-here.example.com", 443, notAllowed)
	elsewhere.close()
	gone := openNetLog(d, "removed/default", proj) // a program with no profile left
	block(gone, "b.example.com", 443, notAllowed)
	gone.close()

	shared, err := profile.LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	rows := blockedRows(d, shared, "", "")
	find := func(entry, folder string) *blockedRow {
		i := slices.IndexFunc(rows, func(r blockedRow) bool { return r.entry == entry && r.folder == folder })
		if i < 0 {
			return nil
		}
		return &rows[i]
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.entry+" "+filepath.Base(r.folder))
	}
	want := []string{"a.example.com shop", "registry.npmjs.org shop", "api.example.org:8443 shop", "foo.co.uk shop",
		"lan.example.com shop", "a.example.com other", "allowed-here.example.com other", "old.example.com ."}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("rows %q\nwant %q", got, want)
	}
	if rows[len(rows)-1].entry != "old.example.com" {
		t.Errorf("the oldest isn't last: %q", rows[len(rows)-1].entry)
	}
	if r := find("a.example.com", proj); r.count != 3 || r.wildcard != "*.example.com" || r.group.ID != "" || r.private ||
		r.program != "tool" || r.profile != "default" {
		t.Errorf("a.example.com: %+v", r)
	}
	if r := find("registry.npmjs.org", proj); r.group.ID != "npm" {
		t.Errorf("registry.npmjs.org should name the npm group: %+v", r)
	}
	if r := find("api.example.org:8443", proj); r.wildcard != "*.example.org:8443" {
		t.Errorf("a port other than 80 and 443 stays on the entry: %+v", r)
	}
	if r := find("foo.co.uk", proj); r.wildcard != "" {
		t.Errorf("foo.co.uk must not offer %q", r.wildcard)
	}
	if r := find("lan.example.com", proj); !r.private || r.wildcard != "" || r.group.ID != "" {
		t.Errorf("a host in a private network offers nothing wider: %+v", r)
	}

	if got := blockedRows(d, shared, "", other); len(got) != 2 {
		t.Errorf("under %s: %d rows, want 2", other, len(got))
	}
	if got := blockedRows(d, shared, "removed", ""); len(got) != 0 {
		t.Errorf("a program without a profile: %v", got)
	}
	var out bytes.Buffer
	printBlocked(&out, rows, d.Home)
	for _, want := range []string{"HOST", "~/code/shop", "the npm group allows it", "box --allow HOST --here"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the table lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Error("an escape sequence from the program reached the table")
	}
}

func TestApplyBlocked(t *testing.T) {
	d, proj := netHome(t)
	saveProfile(t, d, "tool", "default", nil)
	os.WriteFile(profile.NetworkPath(d), []byte("[[group]]\nid = \"company\"\nhosts = [\"wiki.corp.example\"]\n"), 0o600)
	l := openNetLog(d, "tool/default", proj)
	for _, h := range []string{"a.example.com", "b.example.com", "registry.npmjs.org", "wiki.corp.example", "noise.example.net"} {
		block(l, h, 443, notAllowed)
	}
	block(l, "lan.example.com", 443, "resolves only to private addresses")
	l.close()
	row := func(entry string) blockedRow {
		t.Helper()
		shared, err := profile.LoadNetwork(host.OS{}, d)
		if err != nil {
			t.Fatal(err)
		}
		rows := blockedRows(d, shared, "", "")
		i := slices.IndexFunc(rows, func(r blockedRow) bool { return r.entry == entry })
		if i < 0 {
			t.Fatalf("%s isn't listed any more", entry)
		}
		return rows[i]
	}
	listed := func(entry string) bool {
		shared, _ := profile.LoadNetwork(host.OS{}, d)
		return slices.ContainsFunc(blockedRows(d, shared, "", ""), func(r blockedRow) bool { return r.entry == entry })
	}
	apply := func(entry, action string, folder bool) error {
		t.Helper()
		_, err := applyBlocked(host.OS{}, d, row(entry), action, folder)
		return err
	}

	// For the profile: with the hosts that may not lead into the LAN.
	if err := apply("a.example.com", tui.AllowHost, false); err != nil {
		t.Fatal(err)
	}
	if p := loadProfile(t, d, "tool", "default"); !slices.Equal(p.Allow.Public, []string{"a.example.com"}) || len(p.Allow.Hosts) != 0 {
		t.Errorf("profile allow: %+v", p.Allow)
	}
	// For the folder, more widely: the other host under it is covered too.
	if err := apply("b.example.com", tui.AllowWildcard, true); err != nil {
		t.Fatal(err)
	}
	if listed("a.example.com") || listed("b.example.com") {
		t.Error("hosts that are allowed now are still listed")
	}
	// A group of box's for the profile; one of the user's only per folder.
	if err := apply("registry.npmjs.org", tui.AllowGroup, false); err != nil {
		t.Fatal(err)
	}
	if err := apply("wiki.corp.example", tui.AllowGroup, false); err == nil || !strings.Contains(err.Error(), "per folder") {
		t.Errorf("a group of the user's own in a profile: %v", err)
	}
	if err := apply("wiki.corp.example", tui.AllowGroup, true); err != nil {
		t.Fatal(err)
	}
	if err := apply("noise.example.net", tui.Mute, true); err != nil {
		t.Fatal(err)
	}
	// One key never lets a name lead into the user's own network.
	for _, action := range []string{tui.AllowHost, tui.AllowWildcard, tui.AllowGroup} {
		if err := apply("lan.example.com", action, true); err == nil || !strings.Contains(err.Error(), "box -e tool") {
			t.Errorf("%s on a host in a private network: %v", action, err)
		}
	}
	shared, err := profile.LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	fa := shared.Folder[proj]
	if !slices.Equal(fa.Hosts, []string{"*.example.com"}) || !slices.Equal(fa.Groups, []string{"company"}) ||
		!slices.Equal(shared.Mute, []string{"noise.example.net"}) {
		t.Errorf("folder %+v, mute %v", fa, shared.Mute)
	}
	if p := loadProfile(t, d, "tool", "default"); !slices.Equal(p.Allow.Groups, []string{"npm"}) {
		t.Errorf("profile groups: %v", p.Allow.Groups)
	}
	if rows := blockedRows(d, shared, "", ""); len(rows) != 1 || rows[0].entry != "lan.example.com" {
		t.Errorf("left to review: %+v", rows)
	}
}

func TestAllowCommand(t *testing.T) {
	d, proj := netHome(t)
	t.Chdir(proj)
	saveProfile(t, d, "tool", "default", func(p *profile.Profile) { p.Allow.Hosts = []string{"typed.example.com"} })
	os.WriteFile(profile.NetworkPath(d), []byte("[[group]]\nid = \"company\"\nhosts = [\"wiki.corp.example\"]\n"), 0o600)
	run := func(o options, rest ...string) (string, int) {
		var out, errs bytes.Buffer
		code := allow(host.OS{}, d, o, rest, &out, &errs)
		return out.String() + errs.String(), code
	}

	if out, code := run(options{allow: "API.Example.com"}, "tool"); code != 0 || !strings.Contains(out, "allowed api.example.com in tool's profile default") ||
		!strings.Contains(out, "picks it up") {
		t.Fatalf("exit %d: %s", code, out)
	}
	p := loadProfile(t, d, "tool", "default")
	if !slices.Equal(p.Allow.Public, []string{"api.example.com"}) || !slices.Equal(p.Allow.Hosts, []string{"typed.example.com"}) {
		t.Errorf("allow %+v", p.Allow)
	}
	for _, h := range []string{"api.example.com", "typed.example.com"} {
		if out, code := run(options{allow: h}, "tool"); code != 0 || !strings.Contains(out, "already allowed") {
			t.Errorf("%s again: exit %d: %s", h, code, out)
		}
	}
	if out, code := run(options{allowGroup: "github"}, "/usr/bin/tool"); code != 0 || !strings.Contains(out, "the github group") {
		t.Errorf("a group of box's: exit %d: %s", code, out)
	}

	// For the folder: no program, and the user's own groups too.
	for _, o := range []options{{allow: "here.example.com", here: true}, {allowGroup: "npm", here: true}, {allowGroup: "company", here: true}} {
		if out, code := run(o); code != 0 || !strings.Contains(out, "in ~/code/shop,") {
			t.Errorf("%+v: exit %d: %s", o, code, out)
		}
	}
	if out, code := run(options{allow: "here.example.com", here: true}); code != 0 || !strings.Contains(out, "already allowed") {
		t.Errorf("again for the folder: exit %d: %s", code, out)
	}
	shared, err := profile.LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	if fa := shared.Folder[proj]; !slices.Equal(fa.Hosts, []string{"here.example.com"}) || !slices.Equal(fa.Groups, []string{"npm", "company"}) {
		t.Errorf("folder %+v", fa)
	}
	if fi, _ := os.Stat(profile.NetworkFoldersPath(d)); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}

	for name, tt := range map[string]struct {
		o    options
		rest []string
		want string
	}{
		"a group of the user's own in a profile": {options{allowGroup: "company"}, []string{"tool"}, "--allow-group company --here"},
		"a group nobody has":                     {options{allowGroup: "nope", here: true}, nil, "there is no group"},
		"what isn't a host":                      {options{allow: "*.com"}, []string{"tool"}, "every host under"},
		"a range":                                {options{allow: "10.0.0.0/8", here: true}, nil, "ranges"},
		"--here with a program":                  {options{allow: "x.example.com", here: true}, []string{"tool"}, "leave the program out"},
		"neither a program nor --here":           {options{allow: "x.example.com"}, nil, "--here"},
		"a program without a profile":            {options{allow: "x.example.com"}, []string{"nothing"}, "no profile yet"},
		"a profile that doesn't exist":           {options{allow: "x.example.com", profile: "gone"}, []string{"tool"}, "no profile \"gone\""},
	} {
		if out, code := run(tt.o, tt.rest...); code != ExitBox || !strings.Contains(out, tt.want) {
			t.Errorf("%s: exit %d, want %d and %q:\n%s", name, code, ExitBox, tt.want, out)
		}
	}

	// With several profiles and none remembered here, -p says which.
	saveProfile(t, d, "tool", "web", func(p *profile.Profile) { p.Network = profile.NetOff })
	if out, code := run(options{allow: "x.example.com"}, "tool"); code != ExitBox || !strings.Contains(out, "several profiles") {
		t.Errorf("several profiles: exit %d: %s", code, out)
	}
	if out, code := run(options{allow: "x.example.com", profile: "web"}, "tool"); code != 0 || !strings.Contains(out, "only used when it is") {
		t.Errorf("-p web, whose network is off: exit %d: %s", code, out)
	}
	folders, _ := profile.LoadFolders(profile.FoldersPath(d))
	folders.Set(proj, "tool", "default")
	folders.Save()
	if out, code := run(options{allow: "remembered.example.com"}, "tool"); code != 0 || !strings.Contains(out, "profile default") {
		t.Errorf("the profile remembered for this folder: exit %d: %s", code, out)
	}
}

// A host allowed while the program runs reaches the proxy without a
// restart, and only what the user typed may lead into a private network.
func TestRefresherFollowsTheFiles(t *testing.T) {
	d, proj := netHome(t)
	saveProfile(t, d, "tool", "default", nil)
	r := &runner{h: host.OS{}, dirs: d, wd: proj}
	r.prog.Name = "tool"
	refresh := r.refresher("default")
	if refresh() != nil {
		t.Fatal("nothing changed, yet there is a new policy")
	}
	if _, _, err := allowInProfile(d, "tool", "default", "later.example.com", ""); err != nil {
		t.Fatal(err)
	}
	p := refresh()
	if p == nil || !p.Allows("later.example.com", 443) || p.AllowsPrivate("later.example.com", 443) {
		t.Fatalf("after allowing it in the profile: %v", p)
	}
	if refresh() != nil {
		t.Error("a second look without a change gave a new policy")
	}

	os.WriteFile(profile.NetworkPath(d), []byte("[[group]]\nid = \"company\"\nhosts = [\"wiki.corp.example\"]\n"), 0o600)
	shared, err := profile.LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	shared.AllowHost(proj, "here.example.com")
	shared.AllowGroup(proj, "company")
	if err := shared.Save(); err != nil {
		t.Fatal(err)
	}
	p = refresh()
	if p == nil || !p.Allows("here.example.com", 443) || !p.Allows("later.example.com", 443) || !p.AllowsPrivate("wiki.corp.example", 443) {
		t.Fatalf("after allowing for the folder: %v", p)
	}
	// Another folder's run doesn't get this folder's hosts.
	elsewhere := &runner{h: host.OS{}, dirs: d, wd: filepath.Join(d.Home, "code/other")}
	elsewhere.prog.Name = "tool"
	fresh := elsewhere.refresher("default")
	shared.MuteHost("noise.example.com") // any change, so that it looks
	shared.Save()
	if p := fresh(); p == nil || p.Allows("here.example.com", 443) || !p.Allows("later.example.com", 443) {
		t.Errorf("another folder: %v", p)
	}

	// A file with a mistake in it keeps the policy the run has.
	os.WriteFile(profile.Path(d, "tool", "default"), []byte("not = toml ="), 0o600)
	if refresh() != nil {
		t.Error("a profile that can't be read replaced the policy")
	}
}

func TestHintSummaryAndWildcards(t *testing.T) {
	r := &runner{}
	r.prog.Name = "tool"
	for _, tt := range []struct {
		e    egress.Event
		want string
	}{
		{egress.Event{Host: "Docs.Example.com", Port: 443, Reason: notAllowed}, "run outside the box: box --allow docs.example.com tool"},
		{egress.Event{Host: "git.example.com", Port: 8443, Reason: notAllowed}, "box --allow git.example.com:8443 tool"},
		{egress.Event{Host: "lan.example.com", Port: 443, Reason: "resolves only to private addresses"}, "box -e tool"},
		{egress.Event{Host: "bad host;rm", Port: 443, Reason: notAllowed}, "allow it in the profile"},
	} {
		if got := r.hint(tt.e); !strings.Contains(got, tt.want) || strings.Contains(got, ";rm") {
			t.Errorf("hint for %s: %q, want %q", tt.e.Host, got, tt.want)
		}
	}

	d, proj := netHome(t)
	l := openNetLog(d, "tool/default", proj)
	block(l, "a.example.com", 443, notAllowed)
	block(l, "noise.example.com", 443, notAllowed)
	l.close()
	mute := mutePolicy(&profile.Network{Mute: []string{"noise.example.com"}})
	if got := l.blockedSummary(mute); got != "1 connection: a.example.com:443" {
		t.Errorf("summary with a muted host: %q", got)
	}
	if got := l.blockedSummary(mutePolicy(&profile.Network{Mute: []string{"*.example.com"}})); got != "" {
		t.Errorf("everything muted: %q", got)
	}
	// The folder is on the line, after the reason.
	if lines := readNetLog(d); len(lines) != 2 || lines[0].folder != proj || lines[0].reason != notAllowed {
		t.Errorf("log lines %+v", lines)
	}

	for host, want := range map[string]string{
		"api.example.com":   "*.example.com",
		"a.b.example.com":   "*.b.example.com",
		"www.foo.co.uk":     "*.foo.co.uk",
		"example.com":       "", // nothing below it to widen to
		"foo.co.uk":         "", // *.co.uk would be everyone's
		"localhost":         "",
		"10.0.0.5":          "",
		"2001:db8::1":       "",
		"deep.example.info": "*.example.info",
	} {
		if got := wildcardFor(host, 443); got != want {
			t.Errorf("wildcardFor(%s) = %q, want %q", host, got, want)
		}
	}
	if got := wildcardFor("api.example.com", 8443); got != "*.example.com:8443" {
		t.Errorf("with a port: %q", got)
	}
}

func TestParseNetworkFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--allow", "a.example.com", "tool"},
		{"--allow", "a.example.com", "-p", "web", "tool"},
		{"--allow", "a.example.com", "--here"},
		{"--allow-group", "npm", "--here"},
		{"--blocked"},
		{"--blocked", "--here", "--no-tui", "tool"},
	} {
		if _, _, err := parse(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"--here", "tool"},
		{"--allow", "a.example.com", "--allow-group", "npm", "tool"},
		{"--blocked", "--allow", "a.example.com"},
		{"--allow", "a.example.com", "--dry-run", "tool"},
		{"--allow", "a.example.com", "-e", "tool"},
		{"--blocked", "-r", "tool"},
		{"--allow", "a.example.com", "--net", "tool"},
		{"--allow", "a.example.com", "--here", "-p", "web"},
	} {
		if _, _, err := parse(args); err == nil {
			t.Errorf("%v should be refused", args)
		}
	}
}
