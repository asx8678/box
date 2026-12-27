package profile

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/BurntSushi/toml"
)

// Folders remembers which profile each program last used in each folder.
type Folders struct {
	path    string
	Entries map[string]map[string]string `toml:"folders"` // folder → program → profile
	// Damaged says why the file couldn't be read and where it was moved;
	// the memory then starts empty. Callers show it as a warning.
	Damaged string `toml:"-"`
}

// FoldersPath is where folder memory is stored.
func FoldersPath(d Dirs) string {
	return filepath.Join(d.Config, "folders.toml")
}

// LoadFolders reads folder memory; a missing file is empty memory. A file
// box can't read is moved aside to <path>.bad, so a damaged file costs only
// the memory, not every command; one owned or writable by someone else is
// still refused.
func LoadFolders(path string) (*Folders, error) {
	return loadFolders(path, false)
}

func loadFolders(path string, locked bool) (*Folders, error) {
	f := &Folders{path: path, Entries: map[string]map[string]string{}}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return f, nil
	}
	if err := checkOwner(path); err != nil {
		return nil, err
	}
	md, err := toml.DecodeFile(path, f)
	if err == nil && len(md.Undecoded()) > 0 {
		err = fmt.Errorf("unknown key %s", md.Undecoded()[0])
	}
	if err != nil {
		// Re-read under the writers' lock before moving a damaged file.
		// Another process may have repaired or replaced it in the meantime.
		if !locked {
			unlock, err := lockConfig(filepath.Dir(path))
			if err != nil {
				return nil, err
			}
			defer unlock()
			return loadFolders(path, true)
		}
		if rerr := os.Rename(path, path+".bad"); rerr != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		f.Entries = map[string]map[string]string{}
		f.Damaged = fmt.Sprintf("%s couldn't be read (%v); moved it to %s.bad and forgot which profile each folder uses", path, err, path)
	}
	if f.Entries == nil {
		f.Entries = map[string]map[string]string{}
	}
	return f, nil
}

// Get returns the profile program last used in folder.
func (f *Folders) Get(folder, program string) (string, bool) {
	name, ok := f.Entries[folder][program]
	return name, ok
}

// Set records that program used profile name in folder.
func (f *Folders) Set(folder, program, name string) {
	if f.Entries[folder] == nil {
		f.Entries[folder] = map[string]string{}
	}
	f.Entries[folder][program] = name
}

// Uses counts, per profile name, the folders where program uses it.
func (f *Folders) Uses(program string) map[string]int {
	used := map[string]int{}
	for _, progs := range f.Entries {
		if name, ok := progs[program]; ok {
			used[name]++
		}
	}
	return used
}

// Forget drops program from every folder.
func (f *Folders) Forget(program string) {
	f.forget(program, "")
}

func (f *Folders) forget(program, name string) bool {
	changed := false
	for folder, progs := range f.Entries {
		if used, ok := progs[program]; !ok || name != "" && used != name {
			continue
		}
		changed = true
		delete(progs, program)
		if len(progs) == 0 {
			delete(f.Entries, folder)
		}
	}
	return changed
}

// Save writes folder memory atomically.
func (f *Folders) Save() error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(f); err != nil {
		return err
	}
	return WriteAtomic(f.path, buf.Bytes())
}

// Remember updates just this run's entry. The snapshot used to choose a
// profile may have been read long before the editor or picker closed.
func Remember(d Dirs, folder, program, name string) error {
	unlock, err := lockConfig(d.Config)
	if err != nil {
		return err
	}
	defer unlock()
	// A concurrent reset may have removed the chosen profile.
	if _, err := os.Lstat(Path(d, program, name)); err != nil {
		return err
	}
	f, err := loadFolders(FoldersPath(d), true)
	if err != nil {
		return err
	}
	if current, ok := f.Get(folder, program); ok && current == name {
		return nil
	}
	f.Set(folder, program, name)
	return f.Save()
}

// Reset removes one profile, or all of program's profiles when name is
// empty, and forgets only the corresponding entries. It never removes homes.
func Reset(d Dirs, program, name string) error {
	return ResetConfirmed(d, program, name, nil)
}

// ResetConfirmed checks the names shown at confirmation against the current
// deletion set under the writers' lock. A nil slice means no prompt was used.
func ResetConfirmed(d Dirs, program, name string, names []string) error {
	if !ValidName(program) || name != "" && !ValidName(name) {
		return fmt.Errorf("invalid program or profile name %q/%q", program, name)
	}
	unlock, err := lockConfig(d.Config)
	if err != nil {
		return err
	}
	defer unlock()
	if names != nil {
		current, err := List(d, program)
		if err != nil {
			return err
		}
		if name != "" {
			current = slices.DeleteFunc(current, func(n string) bool { return n != name })
		}
		if !slices.Equal(current, names) {
			return fmt.Errorf("%s's profiles changed during confirmation. Review them and try again", program)
		}
	}
	f, err := loadFolders(FoldersPath(d), true)
	if err != nil {
		return err
	}
	if name == "" {
		err = os.RemoveAll(filepath.Join(d.Config, "profiles", program))
	} else {
		err = os.Remove(Path(d, program, name))
		if os.IsNotExist(err) {
			return fmt.Errorf("%s has no profile %q", program, name)
		}
	}
	if err != nil {
		return err
	}
	if f.forget(program, name) {
		return f.Save()
	}
	return nil
}
