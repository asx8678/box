package profile

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/asx8678/box/internal/host"
)

// lockConfig serializes short read-modify-write operations across box
// processes. WriteAtomic replaces the data files, so lock a separate file
// that is never renamed or removed, even by a full reset. Closing the file
// releases the lock, including if the process exits unexpectedly.
func lockConfig(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ".write.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	return func() { f.Close() }, nil
}

// Snapshot keeps the original settings independent of the editor's copy.
func Snapshot(p Profile) *Profile {
	p.Tools = slices.Clone(p.Tools)
	p.Home.RW, p.Home.RO = slices.Clone(p.Home.RW), slices.Clone(p.Home.RO)
	p.Extra.RW, p.Extra.RO = slices.Clone(p.Extra.RW), slices.Clone(p.Extra.RO)
	p.Allow.Groups = slices.Clone(p.Allow.Groups)
	p.Allow.Hosts, p.Allow.Public = slices.Clone(p.Allow.Hosts), slices.Clone(p.Allow.Public)
	p.Env.Pass, p.Env.Set = slices.Clone(p.Env.Pass), maps.Clone(p.Env.Set)
	p.System.ExtraRO = slices.Clone(p.System.ExtraRO)
	return &p
}

// SaveEdited checks for changes made while the editor was open. Passing
// nil as original creates a new profile and never replaces an existing one.
func SaveEdited(d Dirs, name string, p Profile, original *Profile) error {
	if !ValidName(p.Program) || !ValidName(name) {
		return fmt.Errorf("invalid program or profile name %q/%q", p.Program, name)
	}
	unlock, err := lockConfig(d.Config)
	if err != nil {
		return err
	}
	defer unlock()
	path := Path(d, p.Program, name)
	if original == nil {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("profile %q already exists for %s", name, p.Program)
		} else if !os.IsNotExist(err) {
			return err
		}
	} else {
		current, err := Load(path, p.Program)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, *original) {
			return fmt.Errorf("profile %q changed. Save under a new name or reopen to load the latest settings", name)
		}
	}
	return Save(path, p)
}

// Update changes the latest saved profile. The callback reports whether
// it changed anything and must not prompt the user or take another lock.
func Update(d Dirs, program, name string, change func(*Profile) bool) (Profile, bool, error) {
	unlock, err := lockConfig(d.Config)
	if err != nil {
		return Profile{}, false, err
	}
	defer unlock()
	path := Path(d, program, name)
	p, err := Load(path, program)
	if err != nil || !change(&p) {
		return p, false, err
	}
	err = Save(path, p)
	return p, err == nil, err
}

// UpdateNetwork applies one command or browser action to the latest folder
// settings and returns the result for messages about inherited entries.
func UpdateNetwork(h host.Host, d Dirs, change func(*Network) bool) (*Network, bool, error) {
	unlock, err := lockConfig(d.Config)
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	n, err := LoadNetwork(h, d)
	if err != nil || !change(n) {
		return n, false, err
	}
	err = n.Save()
	return n, err == nil, err
}
