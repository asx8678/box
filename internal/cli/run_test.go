package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/asx8678/box/internal/host"
	"github.com/asx8678/box/internal/profile"
)

func TestParse(t *testing.T) {
	o, rest, err := parse([]string{"-p", "online", "--no-net", "kiro-cli", "-p", "x", "--net"})
	if err != nil {
		t.Fatal(err)
	}
	if o.profile != "online" || !o.noNet || o.net {
		t.Errorf("options %+v", o)
	}
	if strings.Join(rest, " ") != "kiro-cli -p x --net" {
		t.Errorf("program args changed: %q", rest)
	}
	for _, bad := range [][]string{
		{"--net", "--no-net", "x"},
		{"-p", "a", "-n", "b", "x"},
		{"--bogus", "x"},
		{"-e", "--no-tui", "x"},
		{"-y", "x"},
		{"-r", "-p", "a", "x"},
	} {
		if _, _, err := parse(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestExitCodes(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run([]string{"--bogus"}, &out, &errb); code != ExitBox {
		t.Errorf("bad flag: exit %d", code)
	}
	if code := Run([]string{"--version"}, &out, &errb); code != 0 {
		t.Errorf("--version: exit %d", code)
	}
	if code := Run(nil, &out, &errb); code != ExitBox {
		t.Errorf("no program: exit %d", code)
	}
}

func TestOlder(t *testing.T) {
	for _, c := range []struct {
		v, than string
		want    bool
	}{{"0.9.0", "0.12.0", true}, {"0.12.0", "0.12.0", false}, {"0.13.1", "0.12.0", false}, {"0.11", "0.12.0", true}} {
		if got := older(c.v, c.than); got != c.want {
			t.Errorf("older(%s, %s) = %v", c.v, c.than, got)
		}
	}
}

// TestDryRunEndToEnd builds box and runs it for real in a throwaway home,
// on any OS: --dry-run doesn't need bubblewrap.
func TestDryRunEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds box")
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	bin := filepath.Join(root, "bin", "box")
	build := exec.Command("go", "build", "-o", bin, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	home := filepath.Join(root, "home")
	proj := filepath.Join(home, "code", "proj")
	os.MkdirAll(proj, 0o755)
	boxRun := func(args ...string) (string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = proj
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "TERM=dumb", "SECRET=x"}
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return string(out), code
	}

	// A folder box can't run in is refused before any profile is chosen.
	home1 := exec.Command(bin, "--dry-run", "--no-tui", "sh")
	home1.Dir = home
	home1.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	if out, _ := home1.CombinedOutput(); !strings.Contains(string(out), "whole home folder") {
		t.Errorf("running in home:\n%s", out)
	}
	out, code := boxRun("--dry-run", "sh", "-c", "echo hi")
	if code != ExitBox || !strings.Contains(out, "no profile yet") {
		t.Fatalf("without a profile: exit %d\n%s", code, out)
	}
	out, code = boxRun("--dry-run", "-n", "default", "--no-tui", "sh", "-c", "echo 'hi there'")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, want := range []string{"env -i", "--unshare-all", "--bind " + proj + " " + proj, "'echo '\\''hi there'\\'''"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "SECRET") {
		t.Errorf("host variable leaked into the dry run")
	}
	if _, err := os.Stat(filepath.Join(home, ".config/box/profiles/sh/default.toml")); err == nil {
		t.Error("--dry-run saved a profile")
	}
	// A restricted profile's dry run shows its allowlist, the proxy socket,
	// and no host network.
	restricted := filepath.Join(home, ".config/box/profiles/sh/web.toml")
	os.MkdirAll(filepath.Dir(restricted), 0o700)
	os.WriteFile(restricted, []byte("version = 1\nprogram = \"sh\"\nnetwork = \"restricted\"\n"+
		"[workdir]\nmode = \"rw\"\n[allow]\ngroups = [\"docs-microsoft\"]\nhosts = [\"wiki.example.com\"]\n"), 0o600)
	out, code = boxRun("--dry-run", "--no-tui", "-p", "web", "sh")
	if code != 0 || strings.Contains(out, "--share-net") {
		t.Fatalf("restricted dry run: exit %d\n%s", code, out)
	}
	for _, want := range []string{"# Network: restricted", "learn.microsoft.com", "wiki.example.com", "/run/box/egress.sock", "--box-init"} {
		if !strings.Contains(out, want) {
			t.Errorf("restricted dry run lacks %q:\n%s", want, out)
		}
	}
	if out, code = boxRun("-l"); code != 0 || !strings.Contains(out, "net restricted (docs-microsoft, 1 custom)") {
		t.Errorf("list: exit %d\n%s", code, out)
	}
	// What the folder allows, and a host allowed from the command line, are
	// part of the next plan.
	if out, code = boxRun("--allow", "api.stripe.com", "--here"); code != 0 || !strings.Contains(out, "allowed api.stripe.com in ~/code/proj,") {
		t.Fatalf("--allow --here: exit %d\n%s", code, out)
	}
	if out, code = boxRun("--allow", "later.example.com", "-p", "web", "sh"); code != 0 || !strings.Contains(out, "sh's profile web") {
		t.Fatalf("--allow: exit %d\n%s", code, out)
	}
	out, code = boxRun("--dry-run", "--no-tui", "-p", "web", "sh")
	for _, want := range []string{"unblocked: later.example.com", "unblocked for " + proj + ": api.stripe.com"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("dry run after allowing lacks %q: exit %d\n%s", want, code, out)
		}
	}
	if out, code = boxRun("--blocked", "--no-tui"); code != 0 || !strings.Contains(out, "nothing to review") {
		t.Errorf("--blocked with an empty log: exit %d\n%s", code, out)
	}
	// A mistake in the shared settings stops a restricted run, which uses
	// them, and no other.
	groups := filepath.Join(home, ".config/box/network.toml")
	os.WriteFile(groups, []byte("[[group]]\nid = \"npm\"\n"), 0o600)
	if out, code = boxRun("--dry-run", "--no-tui", "-p", "web", "sh"); code != ExitBox || !strings.Contains(out, "already has a group") {
		t.Errorf("a broken network.toml: exit %d\n%s", code, out)
	}
	if out, code = boxRun("--dry-run", "--no-tui", "--no-net", "-p", "web", "sh"); code != 0 {
		t.Errorf("a run that doesn't use network.toml: exit %d\n%s", code, out)
	}
	os.Remove(groups)
	if _, code = boxRun("--dry-run", "no-such-program"); code != 127 {
		t.Errorf("missing program: exit %d, want 127", code)
	}
	if runtime.GOOS != "linux" {
		if out, code = boxRun("-n", "default", "--no-tui", "sh"); code != ExitBox || !strings.Contains(out, "needs Linux") {
			t.Errorf("running off Linux must fail closed: exit %d\n%s", code, out)
		}
	}
}

func TestCheckPathRefusesTheWholeHome(t *testing.T) {
	f := host.NewFake().Dir("/home/u/code")
	f.Env["HOME"] = "/home/u"
	dirs, _ := profile.DirsFor(f)
	prot, err := profile.NewProtected(f, dirs, "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rw := range []bool{false, true} {
		if err := checkPath(f, "/home/u", prot, "~", rw, true); err == nil || !strings.Contains(err.Error(), "whole home folder") {
			t.Errorf("rw=%v: got %v", rw, err)
		}
	}
	if err := checkPath(f, "/home/u", prot, "~/code", false, true); err != nil {
		t.Errorf("~/code: %v", err)
	}
}

func TestEmptyFlagsFailBeforeDispatch(t *testing.T) {
	for _, key := range []string{"-p", "-n", "--delete-profile", "--allow", "--allow-group", "--disallow", "--disallow-group", "--unmute"} {
		for _, args := range [][]string{
			{key, "", "tool"}, {key + "=", "tool"}, {key, "  ", "tool"},
			{key, "", key, "valid", "tool"},
		} {
			var out, stderr bytes.Buffer
			if code := Run(args, &out, &stderr); code != ExitBox || !strings.Contains(stderr.String(), "non-empty") || out.Len() != 0 {
				t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
			}
		}
	}
	for _, args := range [][]string{
		{"-r", "-p", "", "tool"}, {"-r", "-e", "tool"}, {"--doctor", "--net-log"},
		{"--list", "--allow", "example.com", "tool"}, {"--blocked", "-p", "profile"},
		{"--delete-profile", "web", "-r", "tool"}, {"--delete-profile", "../", "tool"},
		{"--delete-profile", "web", "--dry-run", "tool"}, {"--list", "tool"},
	} {
		if _, _, err := parse(args); err == nil {
			t.Errorf("accepted incompatible flags: %q", args)
		}
	}
	_, rest, err := parse([]string{"tool", "--allow", ""})
	if err != nil || len(rest) != 3 || rest[2] != "" {
		t.Fatalf("a program's own empty argument must survive: %q, %v", rest, err)
	}
}

func TestChooseExplicitRememberedAndMissing(t *testing.T) {
	d, wd := netHome(t)
	folders, err := profile.LoadFolders(profile.FoldersPath(d))
	if err != nil {
		t.Fatal(err)
	}
	saveProfile(t, d, "tool", "offline", nil)
	saveProfile(t, d, "tool", "online", nil)
	folders.Set(wd, "tool", "offline")
	for _, tc := range []struct{ requested, want string }{
		{"", "offline"}, {"online", "online"}, {"missing", ""},
	} {
		sel, err := choose(d, folders, options{profile: tc.requested, noTUI: true}, "tool", wd)
		if (err != nil) != (tc.want == "") || sel.name != tc.want || sel.edit || sel.picked {
			t.Errorf("requested %q: selection %+v, error %v", tc.requested, sel, err)
		}
	}
}
