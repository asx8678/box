package cli

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/asx8678/box/internal/egress"
	"github.com/asx8678/box/internal/host"
	"github.com/asx8678/box/internal/profile"
	"github.com/asx8678/box/internal/sandbox"
	"github.com/asx8678/box/internal/tui"
)

// egressSocket is where this run's proxy socket goes: a folder of box's own
// in the runtime folder, or in /tmp when there is none. It is known before
// the socket exists, so the dry run can show it.
func egressSocket(h host.Host) string {
	dir := filepath.Join(os.TempDir(), "box-"+strconv.Itoa(os.Getuid()))
	if rt := h.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(rt) {
		dir = filepath.Join(rt, "box")
	}
	return filepath.Join(dir, fmt.Sprintf("egress-%d.sock", os.Getpid()))
}

// entries turns the allowed sets into the proxy's entries. Only what the
// user typed may lead into a private network.
func entries(sets []profile.AllowSet) []egress.Entry {
	var out []egress.Entry
	for _, set := range sets {
		for _, h := range set.Hosts {
			out = append(out, egress.Entry{Host: h, Trusted: set.Custom})
		}
	}
	return out
}

// entryFor writes host and port the way an allowed entry does: the port
// only when it isn't 80 or 443, which an entry without one covers.
func entryFor(host string, port uint16) string {
	if port == 80 || port == 443 {
		return host
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port)))
}

// logTarget reads a "host:port" from the log: the host in lower case, and
// the pair as an allowed entry. ok is false for what box couldn't allow,
// such as a name the program made up with odd characters in it.
func logTarget(target string) (host string, port uint16, entry string, ok bool) {
	h, portStr, err := net.SplitHostPort(target)
	n, perr := strconv.ParseUint(portStr, 10, 16)
	if err != nil || perr != nil || n == 0 {
		return "", 0, "", false
	}
	host, port = strings.TrimSuffix(strings.ToLower(h), "."), uint16(n)
	entry = entryFor(host, port)
	return host, port, entry, profile.CheckHost(entry) == nil
}

// wildcardFor offers "*.domain" for a host name with a label to spare, as
// an entry for port. One key must never allow more than one owner's names,
// so it offers nothing where anyone can get a name under the domain: a
// registry's suffix such as co.uk, or a host of other people's sites such
// as github.io or s3.amazonaws.com (the Public Suffix List knows both).
// The program chooses which hosts get blocked, so it could bait for that.
// Nor does it offer anything for an address or a bare domain.
func wildcardFor(host string, port uint16) string {
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	_, domain, ok := strings.Cut(host, ".")
	if !ok || !strings.Contains(domain, ".") {
		return ""
	}
	if shared, _ := profile.SharedSuffix(domain); shared {
		return ""
	}
	entry := entryFor("*."+domain, port)
	if profile.CheckHost(entry) != nil {
		return ""
	}
	return entry
}

// mutePolicy matches the hosts the user no longer wants reported; nil when
// there are none.
func mutePolicy(shared *profile.Network) *egress.Policy {
	if shared == nil || len(shared.Mute) == 0 {
		return nil
	}
	var es []egress.Entry
	for _, h := range shared.Mute {
		es = append(es, egress.Entry{Host: h})
	}
	p, err := egress.NewPolicy(es)
	if err != nil {
		return nil
	}
	return p
}

func muted(mute *egress.Policy, host string, port uint16) bool {
	return mute != nil && mute.Allows(host, port)
}

// groupIndex answers which group would allow a host.
type groupIndex []struct {
	group  profile.NetGroup
	policy *egress.Policy
}

func indexGroups(groups []profile.NetGroup) groupIndex {
	var idx groupIndex
	for _, g := range groups {
		var es []egress.Entry
		for _, h := range g.Hosts {
			es = append(es, egress.Entry{Host: h})
		}
		if p, err := egress.NewPolicy(es); err == nil {
			idx = append(idx, struct {
				group  profile.NetGroup
				policy *egress.Policy
			}{g, p})
		}
	}
	return idx
}

// find returns the first group, not among on, that allows host:port; its
// ID is "" when there is none.
func (idx groupIndex) find(on []string, host string, port uint16) profile.NetGroup {
	for _, g := range idx {
		if !slices.Contains(on, g.group.ID) && g.policy.Allows(host, port) {
			return g.group
		}
	}
	return profile.NetGroup{}
}

// folderAdds names what the folders at and above wd allow on top of a
// profile, for the editor to show.
func folderAdds(shared *profile.Network, wd string) []string {
	var adds []string
	for _, key := range shared.Over(wd) {
		adds = append(adds, shared.Folder[key].Groups...)
		adds = append(adds, shared.Folder[key].Hosts...)
	}
	return adds
}

// proxied runs a restricted plan: box's proxy on the socket, bwrap as a
// child, then a word about anything the proxy blocked.
func (r *runner) proxied(plan *sandbox.Plan, name string, stderr io.Writer) (int, error) {
	dir := filepath.Dir(r.egress)
	// The folder must be box's alone: whoever controls it could put their
	// own socket, and so their own proxy, in front of the box.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ExitBox, err
	}
	if err := profile.CheckPrivateDir(dir); err != nil {
		return ExitBox, err
	}
	os.Remove(r.egress)
	l, err := net.Listen("unix", r.egress)
	if err != nil {
		return ExitBox, fmt.Errorf("the network proxy: %w", err)
	}
	defer os.Remove(r.egress)
	defer l.Close()

	policy, err := egress.NewPolicy(entries(plan.Allowed))
	if err != nil {
		return ExitBox, err
	}
	nl := openNetLog(r.dirs, r.prog.Name+"/"+name, r.wd)
	defer nl.close()
	go (&egress.Server{Policy: policy, Log: nl.write, Refresh: r.refresher(name), Hint: r.hint}).Serve(l)

	code, err := sandbox.Spawn(r.probe.Bwrap, plan)
	// Read again: a host may have been muted while the program ran.
	shared, _ := profile.LoadNetwork(r.h, r.dirs)
	if b := nl.blockedSummary(mutePolicy(shared)); b != "" {
		fmt.Fprintf(stderr, "box: the restricted network blocked %s\n"+
			"     to allow one: box --allow HOST %s   to browse them: box --blocked %s\n", b, r.prog.Name, r.prog.Name)
	}
	return code, err
}

// Atomic replacement can preserve both size and timestamp.
func sameSettings(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// refresher is the proxy's Refresh for a run of profile name: a new policy
// when the profile or the shared network files changed since it last
// looked, so that a host allowed while the program runs works at its next
// try. Those files are in box's config folder, which the box can't see, so
// the program can't change them. A file that can't be read, or holds a
// mistake, keeps the policy the run has. Only the allowed list follows the
// files: a change of the network mode needs a new run.
func (r *runner) refresher(name string) func() *egress.Policy {
	paths := [3]string{profile.Path(r.dirs, r.prog.Name, name), profile.NetworkPath(r.dirs), profile.NetworkFoldersPath(r.dirs)}
	// The plan predates the launch delay. Read once on the first connection
	// even if the change happened before this callback was constructed.
	// Server serializes this callback and publication of its result.
	var last [3]os.FileInfo
	return func() *egress.Policy {
		var now [3]os.FileInfo
		changed := last[0] == nil
		for i, path := range paths {
			fi, err := os.Stat(path)
			if err != nil && !os.IsNotExist(err) {
				return nil
			}
			now[i] = fi
			changed = changed || !sameSettings(fi, last[i])
		}
		if !changed {
			return nil
		}
		p, err := profile.Load(paths[0], r.prog.Name)
		if err != nil {
			return nil
		}
		shared, err := profile.LoadNetwork(r.h, r.dirs)
		if err != nil {
			return nil
		}
		policy, err := egress.NewPolicy(entries(shared.Allowed(p, r.wd)))
		if err != nil {
			return nil
		}
		last = now // retry failed reads, even when the metadata stays the same
		return policy
	}
}

// hint tells a program's HTTP client how the user can allow what was
// blocked: the program often shows it, or an agent passes it on.
func (r *runner) hint(e egress.Event) string {
	_, _, entry, ok := logTarget(net.JoinHostPort(e.Host, strconv.Itoa(int(e.Port))))
	switch {
	case !ok:
		return "allow it in the profile"
	case strings.Contains(e.Reason, "private"):
		return "to allow a host in a private network, type it under Custom: box -e " + r.prog.Name
	}
	return fmt.Sprintf("to allow it, run outside the box: box --allow %s %s", entry, r.prog.Name)
}

// netLog appends every connection the proxy decided to net.log in box's
// state folder, and counts what it blocked in this run.
type netLog struct {
	mu      sync.Mutex
	f       *os.File
	path    string
	size    int64 // of the file, as far as this run knows
	who     string
	folder  string // the folder the program runs in
	blocked map[string]int
	others  int // blocked connections to targets beyond blockedMax
}

const (
	netLogMax = 1 << 20 // then it moves to net.log.1, replacing the older one
	// blockedMax is how many blocked targets one run remembers by name. The
	// program picks the names, so without a limit it could fill box's memory.
	blockedMax = 1000
)

func netLogPath(d profile.Dirs) string { return filepath.Join(d.State, "net.log") }

func openNetLog(d profile.Dirs, who, folder string) *netLog {
	l := &netLog{who: who, folder: folder, path: netLogPath(d), blocked: map[string]int{}}
	if os.MkdirAll(d.State, 0o700) == nil {
		l.open()
	}
	return l
}

// open opens the log for appending, first moving a full one aside. A log:
// box runs without it if it can't be written.
func (l *netLog) open() {
	if fi, err := os.Stat(l.path); err == nil && fi.Size() > netLogMax {
		os.Rename(l.path, l.path+".1")
	}
	l.f, l.size = nil, 0
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	if fi, err := f.Stat(); err == nil {
		l.size = fi.Size()
	}
	l.f = f
}

func (l *netLog) write(e egress.Event) {
	// The name comes from the program: escape anything that could break a
	// line of the log or drive the terminal that shows it.
	target := net.JoinHostPort(tui.Printable(e.Host), strconv.Itoa(int(e.Port)))
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.Outcome == egress.Blocked {
		if _, known := l.blocked[target]; known || len(l.blocked) < blockedMax {
			l.blocked[target]++
		} else {
			l.others++
		}
	}
	if l.f != nil {
		// The folder is last: lines from before box logged it have none.
		n, _ := fmt.Fprintf(l.f, "%s\t%s\t%s\t%s\t%s\t%s\n", time.Now().UTC().Format(time.RFC3339), l.who, e.Outcome, target,
			tui.Printable(e.Reason), tui.Printable(l.folder))
		// A long run rotates the log too, so the program can't fill the disk.
		if l.size += int64(n); l.size > netLogMax {
			l.f.Close()
			l.open()
		}
	}
}

// blockedSummary names what was blocked, the most often first: "3
// connections: a.example.com:443 (2), b.example.com:443". Hosts that mute
// matches are left out.
func (l *netLog) blockedSummary(mute *egress.Policy) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var targets []string
	total := l.others
	for t, n := range l.blocked {
		if host, port, _, ok := logTarget(t); ok && muted(mute, host, port) {
			continue
		}
		targets, total = append(targets, t), total+n
	}
	if len(targets) == 0 {
		return ""
	}
	slices.SortFunc(targets, func(a, b string) int { return cmp.Or(l.blocked[b]-l.blocked[a], strings.Compare(a, b)) })
	var parts []string
	for i, t := range targets {
		if i == 5 {
			more := strconv.Itoa(len(targets) - 5)
			if l.others > 0 {
				more = "over " + more
			}
			parts = append(parts, "and "+more+" more")
			break
		}
		if n := l.blocked[t]; n > 1 {
			t += fmt.Sprintf(" (%d)", n)
		}
		parts = append(parts, t)
	}
	noun := "connections"
	if total == 1 {
		noun = "connection"
	}
	return fmt.Sprintf("%d %s: %s", total, noun, strings.Join(parts, ", "))
}

func (l *netLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// logLine is one line of net.log. folder is "" in lines written before
// box logged it.
type logLine struct {
	time, who, verdict, target, reason, folder string
}

func readNetLog(d profile.Dirs) []logLine {
	var lines []logLine
	for _, path := range []string{netLogPath(d) + ".1", netLogPath(d)} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			f := strings.SplitN(sc.Text(), "\t", 6)
			if len(f) < 5 {
				continue
			}
			l := logLine{time: f[0], who: f[1], verdict: f[2], target: f[3], reason: f[4]}
			if len(f) == 6 {
				l.folder = f[5]
			}
			lines = append(lines, l)
		}
	}
	return lines
}

// recentlyBlocked lists, newest first, what program's runs had blocked and
// p, run in wd, still doesn't allow, as entries for the profile: the port
// only when it isn't 80 or 443. A host one of box's groups covers names
// that group, to tick instead. A name blocked for resolving into a private
// network isn't offered: one click would let it lead into the LAN, so that
// takes typing it under Custom. Muted hosts aren't offered either.
func recentlyBlocked(d profile.Dirs, program string, p profile.Profile, shared *profile.Network, wd string) []tui.Blocked {
	policy, err := egress.NewPolicy(entries(shared.Allowed(p, wd)))
	if err != nil {
		return nil
	}
	mute, groups := mutePolicy(shared), indexGroups(profile.NetGroups())
	lines := readNetLog(d)
	var out []tui.Blocked
	for i := len(lines) - 1; i >= 0 && len(out) < 8; i-- {
		l := lines[i]
		if l.verdict != "blocked" || !strings.HasPrefix(l.who, program+"/") || strings.Contains(l.reason, "private") {
			continue
		}
		host, port, entry, ok := logTarget(l.target)
		if !ok || policy.Allows(host, port) || muted(mute, host, port) ||
			slices.ContainsFunc(out, func(b tui.Blocked) bool { return b.Host == entry }) {
			continue
		}
		b := tui.Blocked{Host: entry, Reason: l.reason}
		if g := groups.find(p.Allow.Groups, host, port); g.ID != "" {
			b.Group, b.GroupLabel = g.ID, g.Label
		}
		out = append(out, b)
	}
	return out
}

// showNetLog prints the end of net.log.
func showNetLog(d profile.Dirs, stdout io.Writer) int {
	lines := readNetLog(d)
	if len(lines) == 0 {
		fmt.Fprintln(stdout, "no network log yet: it fills while a profile with network = \"restricted\" runs")
		return 0
	}
	for _, l := range lines[max(0, len(lines)-50):] {
		fmt.Fprintf(stdout, "%s  %-24s %-8s %s  %s", l.time, l.who, l.verdict, l.target, l.reason)
		if l.folder != "" {
			fmt.Fprintf(stdout, "  %s", l.folder)
		}
		fmt.Fprintln(stdout)
	}
	return 0
}
