package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/asx8678/box/internal/egress"
	"github.com/asx8678/box/internal/host"
	"github.com/asx8678/box/internal/profile"
	"github.com/asx8678/box/internal/tui"
)

// blockedRow is one host a restricted network refused, for one profile in
// one folder, with what would allow it.
type blockedRow struct {
	entry            string // as an allowed entry: the port only when it isn't 80 or 443
	program, profile string
	folder           string // "" in lines logged before box recorded it
	count            int
	last             string // when it was last blocked: RFC 3339, UTC
	reason           string
	private          bool             // it resolved into a private network
	group            profile.NetGroup // a group, not on yet, that allows it; ID "" for none
	wildcard         string           // "*.domain" as an entry, or ""
}

// effective is what one profile may reach in one folder.
type effective struct {
	policy *egress.Policy
	on     []string // the groups in effect
}

// blockedRows reads the log into one row per host, profile and folder,
// newest first, leaving out what is allowed or muted by now. program, if
// set, keeps that program's rows; under keeps those blocked in that folder
// or below it.
func blockedRows(d profile.Dirs, shared *profile.Network, program, under string) []blockedRow {
	type key struct{ who, folder, target string }
	found := map[key]*blockedRow{}
	var order []key
	for _, l := range readNetLog(d) {
		prog, name, ok := strings.Cut(l.who, "/")
		if l.verdict != "blocked" || !ok || program != "" && prog != program {
			continue
		}
		if under != "" && (l.folder == "" || !profile.Within(l.folder, under)) {
			continue
		}
		k := key{l.who, l.folder, l.target}
		row := found[k]
		if row == nil {
			row = &blockedRow{program: prog, profile: name, folder: l.folder}
			found[k], order = row, append(order, k)
		}
		row.count++
		row.last, row.reason = l.time, l.reason
	}

	mute, groups := mutePolicy(shared), indexGroups(shared.Groups())
	type scope struct{ program, profile, folder string }
	known := map[scope]*effective{}
	inEffect := func(s scope) *effective {
		if e, ok := known[s]; ok {
			return e
		}
		var e *effective
		if profile.ValidName(s.program) && profile.ValidName(s.profile) {
			if p, err := profile.Load(profile.Path(d, s.program, s.profile), s.program); err == nil {
				if policy, err := egress.NewPolicy(entries(shared.Allowed(p, s.folder))); err == nil {
					e = &effective{policy, shared.On(p, s.folder)}
				}
			}
		}
		known[s] = e
		return e
	}
	var rows []blockedRow
	for _, k := range order {
		row := found[k]
		host, port, entry, ok := logTarget(k.target)
		if !ok || muted(mute, host, port) {
			continue // not a host box could allow, or one the user is done with
		}
		e := inEffect(scope{row.program, row.profile, row.folder})
		if e == nil {
			continue // its profile is gone
		}
		row.entry, row.private = entry, strings.Contains(row.reason, "private")
		if row.private {
			// Its name is allowed already; what it resolved to wasn't, and
			// stays so until the user types the name.
			if e.policy.AllowsPrivate(host, port) {
				continue
			}
		} else {
			if e.policy.Allows(host, port) {
				continue
			}
			row.group = groups.find(e.on, host, port)
			row.wildcard = wildcardFor(host, port)
		}
		rows = append(rows, *row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].last > rows[j].last })
	return rows
}

// workdir is the folder box runs in, canonical.
func workdir(h host.Host) (string, error) {
	wd, err := h.Getwd()
	if err != nil {
		return "", err
	}
	return profile.Canonical(h, wd)
}

// showBlocked is box --blocked: the hosts restricted networks refused
// lately, to browse and allow on a terminal, or as a table anywhere else.
func showBlocked(h host.Host, dirs profile.Dirs, o options, rest []string, stdout, stderr io.Writer) int {
	program := ""
	switch {
	case len(rest) > 1:
		return fail(stderr, errors.New("usage: box --blocked [--here] [program]"))
	case len(rest) == 1:
		if program = filepath.Base(rest[0]); !profile.ValidName(program) {
			return fail(stderr, fmt.Errorf("%q is not a valid program name", program))
		}
	}
	under := ""
	if o.here {
		wd, err := workdir(h)
		if err != nil {
			return fail(stderr, err)
		}
		under = wd
	}
	shared, err := profile.LoadNetwork(h, dirs)
	if err != nil {
		return fail(stderr, err)
	}
	rows := blockedRows(dirs, shared, program, under)
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "nothing to review: restricted networks blocked nothing lately that isn't allowed or muted by now")
		printMuted(stdout, shared.Mute)
		return 0
	}
	if o.noTUI || !interactive() {
		printBlocked(stdout, rows, dirs.Home)
		printMuted(stdout, shared.Mute)
		return 0
	}
	// What this visit changed, newest last, each with its way back.
	var undo []func() (string, error)
	muted := len(shared.Mute)
	refresh := func() ([]tui.BlockedRow, error) {
		shared, err := profile.LoadNetwork(h, dirs)
		if err != nil {
			return nil, err
		}
		rows, muted = blockedRows(dirs, shared, program, under), len(shared.Mute)
		return browseRows(rows, dirs.Home), nil
	}
	title := "blocked hosts"
	if program != "" {
		title = program + " · blocked hosts"
	}
	err = tui.Browse(tui.BrowseOptions{
		Title: title,
		Rows:  browseRows(rows, dirs.Home),
		Muted: func() int { return muted },
		Apply: func(i int, action string, folder bool) ([]tui.BlockedRow, string, error) {
			if i < 0 || i >= len(rows) {
				return browseRows(rows, dirs.Home), "", nil
			}
			note, back, err := applyBlocked(h, dirs, rows[i], action, folder)
			if err != nil {
				return nil, "", err
			}
			if back != nil {
				undo = append(undo, back)
			}
			now, err := refresh()
			return now, note, err
		},
		Undo: func() ([]tui.BlockedRow, string, error) {
			if len(undo) == 0 {
				return browseRows(rows, dirs.Home), "Nothing to undo: this visit changed nothing yet.", nil
			}
			note, err := undo[len(undo)-1]()
			if err != nil {
				return nil, "", err
			}
			undo = undo[:len(undo)-1]
			now, err := refresh()
			return now, note, err
		},
	})
	if err != nil {
		return fail(stderr, err)
	}
	return 0
}

// browseRows are the rows as the browser shows them.
func browseRows(rows []blockedRow, home string) []tui.BlockedRow {
	out := make([]tui.BlockedRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, tui.BlockedRow{
			Host: r.entry, Who: r.program + "/" + r.profile, Program: r.program, Folder: tilde(r.folder, home),
			Count: r.count, Ago: ago(r.last), Reason: r.reason, Group: r.group.Label, GroupNote: r.group.Note,
			Wildcard: r.wildcard, Private: r.private,
		})
	}
	return out
}

// printBlocked is the table for a pipe or --no-tui.
func printBlocked(w io.Writer, rows []blockedRow, home string) {
	hostW, agoW, whoW, dirW := len("HOST"), len("LAST"), len("PROFILE"), len("FOLDER")
	for _, r := range rows {
		hostW, whoW = max(hostW, len(r.entry)), max(whoW, len(r.program)+1+len(r.profile))
		agoW, dirW = max(agoW, len(ago(r.last))), max(dirW, len(tilde(r.folder, home)))
	}
	fmt.Fprintf(w, "%-*s  %5s  %-*s  %-*s  %-*s  %s\n", hostW, "HOST", "TIMES", agoW, "LAST", whoW, "PROFILE", dirW, "FOLDER", "WHY")
	for _, r := range rows {
		why, dir := r.reason, tilde(r.folder, home)
		if r.group.ID != "" {
			why += "; the " + r.group.ID + " group allows it"
		}
		if dir == "" {
			dir = "-"
		}
		fmt.Fprintf(w, "%-*s  %5d  %-*s  %-*s  %-*s  %s\n", hostW, r.entry, r.count, agoW, ago(r.last), whoW, r.program+"/"+r.profile, dirW, dir, why)
	}
	fmt.Fprint(w, "\nallow one:  box --allow HOST <program>        in the program's profile\n"+
		"            box --allow HOST --here           in this folder, for every program\n"+
		"            box --allow-group GROUP --here    a whole group, in this folder\n"+
		"A box that is running picks the change up at its next try.\n")
}

// printMuted names the hosts that are blocked but no longer listed, and
// the way to list them again.
func printMuted(w io.Writer, muted []string) {
	if len(muted) > 0 {
		fmt.Fprintf(w, "muted, so not listed: %s (box --unmute HOST lists one again)\n", strings.Join(muted, ", "))
	}
}

// ago says how long ago an RFC 3339 time was, roughly.
func ago(stamp string) string {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// applyBlocked carries out one of the browser's actions on a row: for the
// folder it was blocked in, or else for the profile that asked. It returns
// a line saying what it did and the way back, which is nil when the action
// changed nothing, so that undoing never takes away what was there before.
func applyBlocked(h host.Host, dirs profile.Dirs, row blockedRow, action string, folder bool) (string, func() (string, error), error) {
	// inFolders changes network-folders.toml as it is by then.
	inFolders := func(change func(*profile.Network) bool, done string) func() (string, error) {
		return func() (string, error) {
			_, _, err := profile.UpdateNetwork(h, dirs, change)
			return done, err
		}
	}
	if action == tui.Mute {
		_, changed, err := profile.UpdateNetwork(h, dirs, func(n *profile.Network) bool { return n.MuteHost(row.entry) })
		if err != nil {
			return "", nil, err
		}
		if !changed {
			return fmt.Sprintf("%s is already muted.", row.entry), nil, nil
		}
		back := inFolders(func(n *profile.Network) bool { return n.Unmute(row.entry) }, fmt.Sprintf("Unmuted %s: it is listed again.", row.entry))
		return fmt.Sprintf("Muted %s: it stays blocked and is no longer listed. u undoes this.", row.entry), back, nil
	}
	// One key never lets a name lead into the user's own network.
	if row.private {
		return "", nil, fmt.Errorf("%s resolves into a private network; to allow that, type it under Custom: box -e %s", row.entry, row.program)
	}
	host, group, what := row.entry, "", row.entry
	switch action {
	case tui.AllowHost:
	case tui.AllowWildcard:
		if host, what = row.wildcard, row.wildcard; host == "" {
			return "", nil, fmt.Errorf("there is no wider name to offer for %s", row.entry)
		}
	case tui.AllowGroup:
		if host, group, what = "", row.group.ID, "the "+row.group.Label+" group"; group == "" {
			return "", nil, fmt.Errorf("none of the groups allows %s", row.entry)
		}
	default:
		return "", nil, fmt.Errorf("box doesn't know how to %q a blocked host", action)
	}
	var back func() (string, error)
	if folder {
		if !filepath.IsAbs(row.folder) {
			return "", nil, errors.New("box hadn't recorded the folder when this was blocked; allow it in the profile instead")
		}
		where := tilde(row.folder, dirs.Home)
		took := fmt.Sprintf("Took %s back from %s.", what, where)
		_, changed, err := profile.UpdateNetwork(h, dirs, func(n *profile.Network) bool {
			return changeFolder(n, row.folder, host, group, true)
		})
		if err != nil {
			return "", nil, err
		}
		if !changed {
			return fmt.Sprintf("%s is already allowed in %s.", what, where), nil, nil
		}
		back = inFolders(func(n *profile.Network) bool {
			return changeFolder(n, row.folder, host, group, false)
		}, took)
		return fmt.Sprintf("Allowed %s in %s, for every restricted program run there. u undoes this.", what, where), back, nil
	}
	if group != "" && row.group.Kind == profile.OwnKind {
		return "", nil, fmt.Errorf("%s is a group of your own; those are turned on per folder: press tab", row.group.Label)
	}
	_, changed, err := allowInProfile(dirs, row.program, row.profile, host, group)
	if err != nil {
		return "", nil, err
	}
	if !changed {
		return fmt.Sprintf("%s is already allowed in %s's profile %s.", what, row.program, row.profile), nil, nil
	}
	back = func() (string, error) {
		removed, err := disallowInProfile(dirs, row.program, row.profile, host, group, false)
		if err == nil && !removed {
			return fmt.Sprintf("Nothing changed. The browser entry for %s is already gone.", what), nil
		}
		return fmt.Sprintf("Took %s back from %s's profile %s.", what, row.program, row.profile), err
	}
	return fmt.Sprintf("Allowed %s in %s's profile %s. u undoes this.", what, row.program, row.profile), back, nil
}

// folderSource finds a folder that still allows this entry. Match the
// folder's groups and wildcards as the proxy does. A bare host requests
// both default ports, but a remaining rule may cover only one.
func folderSource(shared *profile.Network, wd, host, group string) string {
	target, port, _, explicit := logTarget(host)
	for _, key := range shared.Over(wd) {
		fa := shared.Folder[key]
		if group != "" {
			if slices.Contains(fa.Groups, group) {
				return key
			}
			continue
		}
		sets := []profile.AllowSet{{Hosts: fa.Hosts}}
		for _, id := range fa.Groups {
			if g, ok := shared.Group(id); ok {
				sets = append(sets, profile.AllowSet{Hosts: g.Hosts})
			}
		}
		policy, err := egress.NewPolicy(entries(sets))
		if err != nil {
			continue
		}
		if explicit {
			if policy.Allows(target, port) {
				return key
			}
			continue
		}
		http, https := policy.Allows(host, 80), policy.Allows(host, 443)
		switch {
		case http && https:
			return key
		case http:
			return key + " (port 80)"
		case https:
			return key + " (port 443)"
		}
	}
	return ""
}

// changeFolder applies a single host or group edit to the current settings.
func changeFolder(n *profile.Network, dir, host, group string, allow bool) bool {
	if group != "" {
		if allow {
			return n.AllowGroup(dir, group)
		}
		return n.DisallowGroup(dir, group)
	}
	if allow {
		return n.AllowHost(dir, host)
	}
	return n.DisallowHost(dir, host)
}

// disallowInProfile takes host, or else one of box's groups, out of a
// saved profile. Only an explicit --disallow can remove a typed host.
// Browser undo must preserve a host promoted to Custom in another editor.
func disallowInProfile(d profile.Dirs, program, name, host, group string, includeCustom bool) (bool, error) {
	_, changed, err := profile.Update(d, program, name, func(p *profile.Profile) bool {
		before := len(p.Allow.Groups) + len(p.Allow.Hosts) + len(p.Allow.Public)
		if group != "" {
			p.Allow.Groups = slices.DeleteFunc(p.Allow.Groups, func(g string) bool { return g == group })
		} else {
			if includeCustom {
				p.Allow.Hosts = slices.DeleteFunc(p.Allow.Hosts, func(h string) bool { return h == host })
			}
			p.Allow.Public = slices.DeleteFunc(p.Allow.Public, func(h string) bool { return h == host })
		}
		return len(p.Allow.Groups)+len(p.Allow.Hosts)+len(p.Allow.Public) != before
	})
	return changed, err
}

// disallow is box --disallow, --disallow-group and --unmute: the way back
// from box --allow, from the browser's keys, and from muting.
func disallow(h host.Host, dirs profile.Dirs, o options, rest []string, stdout, stderr io.Writer) int {
	if o.unmute != "" {
		host := profile.CleanHost(o.unmute)
		if len(rest) != 0 {
			return fail(stderr, errors.New("--unmute takes only the host: a host is muted for every program"))
		}
		shared, changed, err := profile.UpdateNetwork(h, dirs, func(n *profile.Network) bool { return n.Unmute(host) })
		if err != nil {
			return fail(stderr, err)
		}
		if !changed {
			fmt.Fprintf(stdout, "%s isn't muted; nothing changed\n", host)
			printMuted(stdout, shared.Mute)
			return 0
		}
		fmt.Fprintf(stdout, "%s is reported again when it is blocked\n", host)
		return 0
	}
	wd, err := workdir(h)
	if err != nil {
		return fail(stderr, err)
	}
	host, group := profile.CleanHost(o.disallow), o.disallowGroup
	what := host
	if group != "" {
		what = "the " + group + " group"
	}
	const live = "a box that is running follows at its next connection"

	if o.here {
		if len(rest) != 0 {
			return fail(stderr, errors.New("--here is for this folder, whatever the program: leave the program out"))
		}
		shared, changed, err := profile.UpdateNetwork(h, dirs, func(n *profile.Network) bool {
			return changeFolder(n, wd, host, group, false)
		})
		if err != nil {
			return fail(stderr, err)
		}
		if key := folderSource(shared, wd, host, group); key != "" {
			if changed {
				fmt.Fprintf(stdout, "removed %s from %s, but it is still allowed by %s\n", what, tilde(wd, dirs.Home), key)
				return 0
			}
			return fail(stderr, fmt.Errorf("%s is allowed by %s. Check its groups and hosts in %s",
				what, key, profile.NetworkFoldersPath(dirs)))
		}
		if !changed {
			fmt.Fprintf(stdout, "nothing changed. No entry for %s in %s\n", what, tilde(wd, dirs.Home))
			return 0
		}
		fmt.Fprintf(stdout, "removed %s from %s\n%s\n", what, tilde(wd, dirs.Home), live)
		return 0
	}

	if len(rest) != 1 {
		return fail(stderr, errors.New("name the program whose profile loses it, or add --here for this folder:\n"+
			"  box --disallow HOST <program>\n  box --disallow HOST --here"))
	}
	program := filepath.Base(rest[0])
	if !profile.ValidName(program) {
		return fail(stderr, fmt.Errorf("%q is not a valid program name", program))
	}
	name, err := profileFor(dirs, o, program, wd, stderr)
	if err != nil {
		return fail(stderr, err)
	}
	shared, err := profile.LoadNetwork(h, dirs)
	if err != nil {
		return fail(stderr, err)
	}
	changed, err := disallowInProfile(dirs, program, name, host, group, true)
	if err != nil {
		return fail(stderr, err)
	}
	if key := folderSource(shared, wd, host, group); key != "" {
		if changed {
			fmt.Fprintf(stdout, "removed %s from %s's profile %s, but it is still allowed by %s\n", what, program, name, key)
			return 0
		}
		return fail(stderr, fmt.Errorf("%s is allowed by %s. Edit that folder's entry in %s", what, key, profile.NetworkFoldersPath(dirs)))
	}
	if !changed {
		fmt.Fprintf(stdout, "%s isn't in %s's profile %s; nothing changed\n"+
			"box --dry-run %s shows where each allowed host comes from\n", what, program, name, program)
		return 0
	}
	fmt.Fprintf(stdout, "removed %s from %s's profile %s\n%s\n", what, program, name, live)
	return 0
}

// allowInProfile adds host, or else one of box's groups, to a saved
// profile, and reports whether that changed it. A host goes with those
// allowed from the list of blocked ones, which may not lead into the LAN.
func allowInProfile(d profile.Dirs, program, name, host, group string) (profile.Profile, bool, error) {
	return profile.Update(d, program, name, func(p *profile.Profile) bool {
		switch {
		case group != "":
			if slices.Contains(p.Allow.Groups, group) {
				return false
			}
			p.Allow.Groups = append(p.Allow.Groups, group)
		case slices.Contains(p.Allow.Public, host) || slices.Contains(p.Allow.Hosts, host):
			return false
		default:
			p.Allow.Public = append(p.Allow.Public, host)
		}
		return true
	})
}

// profileFor picks the profile box --allow changes: -p's, else the one
// remembered for this folder, else the program's only one.
func profileFor(dirs profile.Dirs, o options, program, wd string, stderr io.Writer) (string, error) {
	names, err := profile.List(dirs, program)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", fmt.Errorf("%s has no profile yet; run box %s once to create one", program, program)
	}
	name := o.profile
	if name == "" {
		if folders, err := loadFolders(dirs, stderr); err == nil {
			if remembered, ok := folders.Get(wd, program); ok && slices.Contains(names, remembered) {
				name = remembered
			}
		}
	}
	if name == "" && len(names) == 1 {
		name = names[0]
	}
	switch {
	case name == "":
		return "", fmt.Errorf("%s has several profiles (%s) and none is remembered for this folder; name one with -p",
			program, strings.Join(names, ", "))
	case !slices.Contains(names, name):
		return "", fmt.Errorf("%s has no profile %q", program, name)
	}
	return name, nil
}

// allow is box --allow and box --allow-group: a host or a whole group, for
// one program's profile, or with --here for this folder and every program
// run in it.
func allow(h host.Host, dirs profile.Dirs, o options, rest []string, stdout, stderr io.Writer) int {
	wd, err := workdir(h)
	if err != nil {
		return fail(stderr, err)
	}
	shared, err := profile.LoadNetwork(h, dirs)
	if err != nil {
		return fail(stderr, err)
	}
	host, group := profile.CleanHost(o.allow), o.allowGroup
	what := host
	var g profile.NetGroup
	if group != "" {
		var ok bool
		if g, ok = shared.Group(group); !ok {
			var ids []string
			for _, known := range shared.Groups() {
				ids = append(ids, known.ID)
			}
			return fail(stderr, fmt.Errorf("there is no group %q; the groups are %s (your own go in %s)",
				group, strings.Join(ids, ", "), profile.NetworkPath(dirs)))
		}
		what = "the " + group + " group"
	} else if err := profile.CheckHost(host); err != nil {
		return fail(stderr, err)
	}
	live := "a box that is running picks it up at its next try"
	if suffix := profile.EveryonesWildcard(host); suffix != "" {
		live += fmt.Sprintf("\nnote: anyone can get a name under %s, so %s reaches everybody's sites there, not one owner's", suffix, host)
	}

	if o.here {
		if len(rest) != 0 {
			return fail(stderr, errors.New("--here allows it for every program run in this folder: leave the program out"))
		}
		// box doesn't run in these folders either: an entry here would reach
		// every project. Whoever means that can write it by hand.
		if wd == "/" || profile.Within(dirs.Home, wd) {
			return fail(stderr, fmt.Errorf("refusing to allow it for %s: that would cover every project in it; cd into a project first\n"+
				"     (an entry for a folder of projects, such as ~/code, can be written by hand in %s)", tilde(wd, dirs.Home), profile.NetworkFoldersPath(dirs)))
		}
		_, changed, err := profile.UpdateNetwork(h, dirs, func(n *profile.Network) bool {
			return changeFolder(n, wd, host, group, true)
		})
		if err != nil {
			return fail(stderr, err)
		}
		if !changed {
			fmt.Fprintf(stdout, "%s is already allowed in %s\n", what, tilde(wd, dirs.Home))
			return 0
		}
		fmt.Fprintf(stdout, "allowed %s in %s, for every restricted program run there or below it\n%s\n", what, tilde(wd, dirs.Home), live)
		return 0
	}

	if len(rest) != 1 {
		return fail(stderr, errors.New("name the program whose profile gets it, or add --here for this folder:\n"+
			"  box --allow HOST <program>\n  box --allow HOST --here"))
	}
	program := filepath.Base(rest[0])
	if !profile.ValidName(program) {
		return fail(stderr, fmt.Errorf("%q is not a valid program name", program))
	}
	if g.Kind == profile.OwnKind {
		return fail(stderr, fmt.Errorf("%s is a group of your own; those are turned on per folder: box --allow-group %s --here", group, group))
	}
	name, err := profileFor(dirs, o, program, wd, stderr)
	if err != nil {
		return fail(stderr, err)
	}
	p, changed, err := allowInProfile(dirs, program, name, host, group)
	if err != nil {
		return fail(stderr, err)
	}
	if !changed {
		fmt.Fprintf(stdout, "%s is already allowed in %s's profile %s\n", what, program, name)
		return 0
	}
	fmt.Fprintf(stdout, "allowed %s in %s's profile %s\n", what, program, name)
	if p.Network != profile.NetRestricted {
		fmt.Fprintf(stdout, "note: that profile's network is %q; the list is only used when it is \"restricted\"\n", string(p.Network))
	} else {
		fmt.Fprintln(stdout, live)
	}
	return 0
}
