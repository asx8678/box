package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asx8678/box/internal/egress"
	"github.com/asx8678/box/internal/host"
	"github.com/asx8678/box/internal/profile"
)

func TestNetLogAndRecentlyBlocked(t *testing.T) {
	d := profile.Dirs{State: filepath.Join(t.TempDir(), "state")}
	l := openNetLog(d, "tool/default", "/home/u/code/proj")
	l.write(egress.Event{Outcome: egress.Connected, Host: "ok.example.com", Port: 443})
	for range 3 {
		l.write(egress.Event{Outcome: egress.Blocked, Host: "a.example.com", Port: 443, Reason: "not in the allowed network"})
	}
	l.write(egress.Event{Outcome: egress.Blocked, Host: "b.example.com", Port: 8443, Reason: "not in the allowed network"})
	l.write(egress.Event{Outcome: egress.Blocked, Host: "evil\n\x1b[31m", Port: 443, Reason: "x"})
	l.write(egress.Event{Outcome: egress.Blocked, Host: "lan.example.com", Port: 443, Reason: "resolves only to private addresses"})
	l.close()
	if got := l.blockedSummary(nil); !strings.HasPrefix(got, "6 connections: a.example.com:443 (3), ") {
		t.Errorf("summary %q", got)
	}
	data, _ := os.ReadFile(netLogPath(d))
	if n := strings.Count(string(data), "\n"); n != 7 || strings.Contains(string(data), "\x1b") {
		t.Errorf("a name from the program broke the log:\n%s", data)
	}
	// Another program's blocks aren't offered; an allowed host isn't either.
	other := openNetLog(d, "other/default", "/home/u/code/proj")
	other.write(egress.Event{Outcome: egress.Blocked, Host: "c.example.com", Port: 443})
	other.close()
	p := profile.Default("tool")
	p.Allow.Hosts = []string{"b.example.com:8443"}
	// Nor is one that resolved into the LAN: that takes typing it.
	if got := recentlyBlocked(d, "tool", p, nil, "/home/u/code/proj"); len(got) != 1 || got[0].Host != "a.example.com" {
		t.Errorf("recently blocked %v", got)
	}
}

func TestEgressSocket(t *testing.T) {
	f := newFakeHome(t)
	f.Env["XDG_RUNTIME_DIR"] = "/run/user/1000"
	if s := egressSocket(f); !strings.HasPrefix(s, "/run/user/1000/box/egress-") || len(s) > 100 {
		t.Errorf("socket %s", s)
	}
	delete(f.Env, "XDG_RUNTIME_DIR")
	if s := egressSocket(f); !strings.HasPrefix(s, filepath.Join(os.TempDir(), "box-")) {
		t.Errorf("socket without a runtime folder: %s", s)
	}
}

func newFakeHome(t *testing.T) *host.Fake {
	f := host.NewFake().Dir("/home/u")
	f.Env["HOME"] = "/home/u"
	return f
}

func TestNetLogStaysBounded(t *testing.T) {
	d := profile.Dirs{State: t.TempDir()}
	l := openNetLog(d, "tool/default", "/home/u/code/proj")
	defer l.close()
	const n = 20000 // well over a megabyte of lines, and of distinct names
	for i := range n {
		l.write(egress.Event{Outcome: egress.Blocked, Host: fmt.Sprintf("host-%d.a-long-made-up-name.example.com", i), Port: 443, Reason: "not in the allowed network"})
	}
	if len(l.blocked) > 1000 {
		t.Errorf("%d blocked hosts are remembered, want at most 1000", len(l.blocked))
	}
	if got := l.blockedSummary(nil); !strings.HasPrefix(got, fmt.Sprintf("%d connections: ", n)) {
		t.Errorf("summary %q doesn't count all %d", got, n)
	}
	for _, path := range []string{netLogPath(d), netLogPath(d) + ".1"} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("%v", err)
		}
		if fi.Size() > netLogMax+4096 {
			t.Errorf("%s grew to %d bytes, over the %d limit", path, fi.Size(), netLogMax)
		}
	}
}

func TestConnectionFailuresStayOutOfBlockedSummary(t *testing.T) {
	d, proj := netHome(t)
	saveProfile(t, d, "tool", "default", nil)
	l := openNetLog(d, "tool/default", proj)
	for _, reason := range []string{"can't resolve: no such host", "connection refused"} {
		l.write(egress.Event{Outcome: egress.Failed, Host: "api.example.com", Port: 443, Reason: reason})
	}
	l.close()
	if got := l.blockedSummary(nil); got != "" {
		t.Errorf("allow suggestion for a connection error: %q", got)
	}
	lines := readNetLog(d)
	if len(lines) != 2 || lines[0].verdict != "failed" || lines[1].verdict != "failed" {
		t.Fatalf("network log: %+v", lines)
	}
	if rows := blockedRows(d, nil, "", ""); len(rows) != 0 {
		t.Errorf("connection failures offered for unblocking: %+v", rows)
	}
}
