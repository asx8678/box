package profile

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/asx8678/box/internal/host"
)

func TestSaveEditedDetectsConflicts(t *testing.T) {
	d := netDirs(t)
	p := Default("tool")
	p.Allow.Hosts = []string{"old.example.com"}
	p.Env.Set["EDITOR"] = "vi"
	if err := SaveEdited(d, "web", p, nil); err != nil {
		t.Fatal(err)
	}
	if err := SaveEdited(d, "web", Default("tool"), nil); err == nil {
		t.Fatal("a second create replaced an existing profile")
	}
	path := Path(d, "tool", "web")
	p, err := Load(path, "tool")
	if err != nil {
		t.Fatal(err)
	}
	original := Snapshot(p)
	p.Allow.Hosts[0] = "new.example.com"
	p.Env.Set["EDITOR"] = "nano"
	if err := SaveEdited(d, "web", p, original); err != nil {
		t.Fatalf("editing slices and maps changed the original: %v", err)
	}
	p, err = Load(path, "tool")
	if err != nil {
		t.Fatal(err)
	}
	original = Snapshot(p)
	if _, _, err := Update(d, "tool", "web", func(q *Profile) bool {
		q.Allow.Public = []string{"later.example.com"}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	p.Workdir.Mode = "ro"
	if err := SaveEdited(d, "web", p, original); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("expected a conflict, got %v", err)
	}
	current, err := Load(path, "tool")
	if err != nil || current.Workdir.Mode != "rw" || !slices.Equal(current.Allow.Public, []string{"later.example.com"}) {
		t.Fatalf("stale save replaced a newer setting: %+v, %v", current, err)
	}
	if err := Reset(d, "tool", "web"); err != nil {
		t.Fatal(err)
	}
	if err := SaveEdited(d, "web", p, original); err == nil {
		t.Fatal("an editor reopened a deleted profile")
	}
	if err := Remember(d, "/work", "tool", "web"); err == nil {
		t.Fatal("a stale launch remembered a deleted profile")
	}
	if err := Reset(d, "tool", "web"); err == nil {
		t.Fatal("reset accepted a missing profile")
	}
}

func TestRememberSkipsUnchangedFile(t *testing.T) {
	d := netDirs(t)
	if err := SaveEdited(d, "web", Default("tool"), nil); err != nil {
		t.Fatal(err)
	}
	if err := Remember(d, "/project", "tool", "web"); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(FoldersPath(d))
	if err != nil {
		t.Fatal(err)
	}
	if err := Remember(d, "/project", "tool", "web"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(FoldersPath(d))
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("unchanged folder memory was replaced: %v", err)
	}
}

func TestResetRechecksConfirmedNames(t *testing.T) {
	d := netDirs(t)
	if err := SaveEdited(d, "web", Default("tool"), nil); err != nil {
		t.Fatal(err)
	}
	if err := Remember(d, "/project", "tool", "web"); err != nil {
		t.Fatal(err)
	}
	confirmed, err := List(d, "tool")
	if err != nil {
		t.Fatal(err)
	}
	// Another terminal creates a profile while the prompt is open.
	if err := SaveEdited(d, "later", Default("tool"), nil); err != nil {
		t.Fatal(err)
	}
	if err := ResetConfirmed(d, "tool", "", confirmed); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a stale confirmation was accepted: %v", err)
	}
	if names, err := List(d, "tool"); err != nil || !slices.Equal(names, []string{"later", "web"}) {
		t.Fatalf("profiles after refused reset: %v, %v", names, err)
	}
	f, err := LoadFolders(FoldersPath(d))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Get("/project", "tool"); got != "web" {
		t.Fatal("a refused reset changed folder memory")
	}
	// For a single deletion, only the selected profile was confirmed.
	if err := ResetConfirmed(d, "tool", "web", confirmed); err != nil {
		t.Fatal(err)
	}
	if names, err := List(d, "tool"); err != nil || !slices.Equal(names, []string{"later"}) {
		t.Fatalf("single reset left %v, %v", names, err)
	}
}

// Use separate processes so the test also catches a process-local mutex
// accidentally replacing the file lock.
func TestConcurrentConfigWriters(t *testing.T) {
	if id := os.Getenv("BOX_TEST_WRITER_ID"); id != "" {
		home, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		d := Dirs{Home: home, Config: filepath.Join(home, ".config/box")}
		folder := filepath.Join(home, "project"+id)
		entry := "project" + id + ".example.com"
		if err := Remember(d, folder, "tool", "web"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Update(d, "tool", "web", func(p *Profile) bool {
			p.Allow.Public = append(p.Allow.Public, entry)
			return true
		}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := UpdateNetwork(host.OS{}, d, func(n *Network) bool {
			return n.AllowHost(folder, entry)
		}); err != nil {
			t.Fatal(err)
		}
		return
	}

	d := netDirs(t)
	if err := SaveEdited(d, "web", Default("tool"), nil); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const count = 6
	var writers sync.WaitGroup
	for i := range count {
		writers.Go(func() {
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestConcurrentConfigWriters$")
			cmd.Dir = d.Home
			cmd.Env = append(cmd.Environ(), "BOX_TEST_WRITER_ID="+strconv.Itoa(i))
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("writer %d: %v\n%s", i, err, output)
			}
		})
	}
	writers.Wait()
	folders, err := LoadFolders(FoldersPath(d))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(Path(d, "tool", "web"), "tool")
	if err != nil {
		t.Fatal(err)
	}
	n, err := LoadNetwork(host.OS{}, d)
	if err != nil {
		t.Fatal(err)
	}
	for i := range count {
		folder := filepath.Join(d.Home, fmt.Sprintf("project%d", i))
		entry := fmt.Sprintf("project%d.example.com", i)
		if name, _ := folders.Get(folder, "tool"); name != "web" || !slices.Contains(p.Allow.Public, entry) ||
			!slices.Contains(n.Folder[folder].Hosts, entry) {
			t.Errorf("lost update from writer %d", i)
		}
	}
}
