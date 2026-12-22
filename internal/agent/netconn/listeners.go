// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package netconn

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rbferreira/epiak/internal/agent/report"
	"github.com/rbferreira/epiak/internal/agent/system"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// maxPIDs is how many processes one walk looks at to find an owner (a variable so a test can make
// the walk end early).
var maxPIDs = 20_000

// Bounds of the listener reader (spec 087, FR-020). A host that has more of anything than this is
// not one these lists are meant for, and the reader says it does not know instead of reading on.
const (
	maxTableLines = 200_000 // sockets of one table, TCP or UDP
	maxFDs        = 400_000 // descriptors read in one walk
	walkBudget    = 2 * time.Second
	// confirmRounds is how many rounds in a row a listener on an ephemeral port must be seen
	// before it is reported: a short-lived one (a passive FTP data port, an RPC callback, a UDP
	// client's socket) never is, a lasting one (WireGuard on 51820) is.
	confirmRounds = 3
	// ownerTries is how often the owner of a new listener is looked for. The socket can be held
	// by a process in another PID namespace this agent cannot see.
	ownerTries  = 2
	maxProcName = 32
)

// ListenerOptions configure Listeners; zero fields take the host's defaults.
type ListenerOptions struct {
	Proc string // "/proc" by default; tests point it at a tree
	Log  *slog.Logger
}

// Listeners reads the sockets the host listens on, once per round, and keeps the list that is
// pending for the server. The owner of a socket is looked up only when the socket is new.
type Listeners struct {
	o ListenerOptions

	Latest report.Latest[agentproto.ListenerReport]

	mu    sync.Mutex
	known map[lkey]*lentry
}

type lkey struct {
	proto string
	addr  netip.Addr
	port  uint16
}

type lentry struct {
	inodes  []uint64 // its sockets: several share an address and port with SO_REUSEPORT
	process string
	tries   int
	rounds  int // consecutive rounds seen
	ephem   bool
}

// NewListeners returns a Listeners.
func NewListeners(o ListenerOptions) *Listeners {
	if o.Proc == "" {
		o.Proc = "/proc"
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Listeners{o: o, known: map[lkey]*lentry{}}
}

// Collector is the `listeners` collector: each gather reads the sockets and says whether it could.
// It describes nothing (an unchecked collector), so it registers beside any other.
func (l *Listeners) Collector() prometheus.Collector { return listenersCollector{l} }

type listenersCollector struct{ l *Listeners }

func (listenersCollector) Describe(chan<- *prometheus.Desc) {}

func (c listenersCollector) Collect(ch chan<- prometheus.Metric) {
	state := system.StateOK
	if err := c.l.Round(); err != nil {
		state = system.StateError
		c.l.o.Log.Warn("reading the listening sockets failed; the list is kept as it was", "err", err)
	}
	ch <- system.SourceMetric(system.SourceListeners, state)
}

// Report sends the pending list; Reconnected sends it again after a connection.
func (l *Listeners) Report(ctx context.Context, send func(context.Context, *agentproto.ListenerReport) error) {
	l.Latest.Report(ctx, send)
}

// Reconnected sends the list again: the server may have restarted, or missed a change.
func (l *Listeners) Reconnected(ctx context.Context, send func(context.Context, *agentproto.ListenerReport) error) {
	l.Latest.Reconnected(ctx, send)
}

// raw is one socket as a table gives it.
type raw struct {
	k     lkey
	inode uint64
}

// Round reads the tables and updates the pending list. A table that cannot be read leaves the
// list as it was: unknown is not "nothing is listening".
func (l *Listeners) Round() error {
	socks, err := readSockets(l.o.Proc)
	if err != nil {
		return err
	}
	lo, hi := ephemeralRange(l.o.Proc)
	l.mu.Lock()
	defer l.mu.Unlock()
	present := map[lkey][]uint64{}
	for _, s := range socks {
		present[s.k] = append(present[s.k], s.inode)
	}
	for k, inodes := range present {
		e := l.known[k]
		// A listener is new when none of the sockets it was seen with is still there.
		if e == nil || !slices.ContainsFunc(inodes, func(n uint64) bool { return slices.Contains(e.inodes, n) }) {
			e = &lentry{}
			l.known[k] = e
		}
		e.inodes = inodes
		e.ephem = int(k.port) >= lo && int(k.port) <= hi // the range can change under a socket that stays
		e.rounds++
	}
	for k := range l.known {
		if present[k] == nil {
			delete(l.known, k)
		}
	}
	l.findOwners()
	rep := &agentproto.ListenerReport{Version: agentproto.PortReportVersion, At: time.Now().UTC().Truncate(time.Second)}
	keys := make([]lkey, 0, len(l.known))
	for k, e := range l.known {
		if e.ephem && e.rounds < confirmRounds {
			continue
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.proto != b.proto {
			return a.proto < b.proto
		}
		if a.port != b.port {
			return a.port < b.port
		}
		return a.addr.Compare(b.addr) < 0
	})
	for _, k := range keys {
		if len(rep.Listeners) == agentproto.MaxListeners {
			rep.Omitted++
			continue
		}
		e := l.known[k]
		rep.Listeners = append(rep.Listeners, agentproto.Listener{Proto: k.proto, Addr: k.addr.String(), Port: int(k.port),
			Process: e.process, Ephemeral: e.ephem})
	}
	if rep.Listeners == nil {
		rep.Listeners = []agentproto.Listener{}
	}
	body, _ := json.Marshal(struct {
		L []agentproto.Listener
		O int
	}{rep.Listeners, rep.Omitted})
	sum := sha256.Sum256(body)
	l.Latest.Set(rep, hex.EncodeToString(sum[:8]))
	return nil
}

// findOwners looks up, in one walk of /proc, the owner of every listener that has none yet and
// has not been tried twice. It runs with l.mu held.
func (l *Listeners) findOwners() {
	want := map[uint64][]*lentry{}
	for _, e := range l.known {
		if e.process == "" && e.tries < ownerTries && (!e.ephem || e.rounds >= confirmRounds) && e.inodes[0] != 0 {
			e.tries++
			want[e.inodes[0]] = append(want[e.inodes[0]], e)
		}
	}
	if len(want) == 0 {
		return
	}
	for inode, comm := range walkOwners(l.o.Proc, want) {
		for _, e := range want[inode] {
			e.process = comm
		}
	}
}

// walkOwners finds, for each inode wanted, the command name of the first process holding it,
// except that process 1 only counts when nothing else holds the socket: with socket activation
// (rpcbind, cockpit, sshd on some systems) systemd holds the listening socket for the program it
// starts, and "systemd" is not the program that answers. A socket only systemd holds (the service
// has not started) is named for it. It reads only /proc/<pid>/fd and /proc/<pid>/comm, within a
// budget of processes, descriptors and time, and stops as soon as everything is found by a
// process other than 1. A socket only process 1 holds, or whose other holders are not reached
// before the budget ends, keeps process 1's name.
func walkOwners(proc string, want map[uint64][]*lentry) map[uint64]string {
	out := map[uint64]string{}
	viaInit := map[uint64]bool{} // the name in out is process 1's, to be replaced by another holder's
	found := 0                   // the sockets held by a process other than 1
	deadline := time.Now().Add(walkBudget)
	ents, err := os.ReadDir(proc)
	if err != nil {
		return out
	}
	pids, fds := 0, 0
	for _, d := range ents {
		if _, err := strconv.Atoi(d.Name()); err != nil || !d.IsDir() {
			continue
		}
		if pids++; pids > maxPIDs || fds > maxFDs || time.Now().After(deadline) {
			break
		}
		fdDir := filepath.Join(proc, d.Name(), "fd")
		links, err := os.ReadDir(fdDir)
		if err != nil {
			continue // the process ended, or is not ours to read
		}
		for _, f := range links {
			// One process can hold more descriptors than the whole walk may read.
			if fds++; fds > maxFDs || fds%1024 == 0 && time.Now().After(deadline) {
				return out
			}
			t, err := os.Readlink(filepath.Join(fdDir, f.Name()))
			if err != nil || !strings.HasPrefix(t, "socket:[") {
				continue
			}
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(t, "socket:["), "]"), 10, 64)
			if err != nil {
				continue
			}
			if _, ok := want[n]; !ok {
				continue
			}
			if _, done := out[n]; done && !viaInit[n] {
				continue
			}
			name, forked, ok := commOf(filepath.Join(proc, d.Name(), "comm"))
			if forked || !ok {
				// systemd's child between fork and exec, still holding what it inherited, or a
				// process that ended during the walk: it does not replace what is known.
				continue
			}
			out[n] = name
			if viaInit[n] = d.Name() == "1"; !viaInit[n] {
				found++
			}
			if found == len(want) {
				return out
			}
		}
	}
	return out
}

// commOf reads a process's command name, cleaned: it is text any process can choose. forked says it
// is the "(name)" systemd gives a child it has forked and not yet executed.
func commOf(path string) (name string, forked, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, false
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 64))
	raw := strings.TrimSpace(string(b))
	name = system.CleanName(raw, maxProcName)
	if err != nil || raw == "" || name == "" {
		return "", false, false // it ended while being read: no name, and not a holder to take
	}
	return name, len(raw) > 2 && strings.HasPrefix(raw, "(") && strings.HasSuffix(raw, ")"), true
}

// readSockets reads the TCP sockets in LISTEN state and the bound, unconnected UDP sockets of
// proc's network namespace. IPv6 tables that do not exist (a kernel without IPv6) are no sockets;
// any other failure to read a table is an error, and so is a table too long to be one a host has.
func readSockets(proc string) ([]raw, error) {
	var out []raw
	for _, t := range []struct {
		name, proto string
		optional    bool
	}{{"tcp", agentproto.ProtoTCP, false}, {"tcp6", agentproto.ProtoTCP, true},
		{"udp", agentproto.ProtoUDP, false}, {"udp6", agentproto.ProtoUDP, true}} {
		socks, err := readTable(filepath.Join(proc, "net", t.name), t.proto)
		if err != nil && (!t.optional || !errors.Is(err, fs.ErrNotExist)) {
			return nil, err
		}
		out = append(out, socks...)
	}
	return out, nil
}

func readTable(path, proto string) ([]raw, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	sc.Scan() // header
	var out []raw
	lines := 0
	for sc.Scan() {
		if lines++; lines > maxTableLines {
			return nil, errors.New("netconn: " + filepath.Base(path) + " is too long to read")
		}
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		switch proto {
		case agentproto.ProtoTCP:
			if fields[3] != stateListen {
				continue
			}
		default: // UDP: bound and not connected
			if fields[3] != "07" || !strings.HasPrefix(fields[2], "00000000") || !strings.HasSuffix(fields[2], ":0000") {
				continue
			}
		}
		local, ok := parseAddr(fields[1])
		if !ok || local.Port == 0 {
			continue
		}
		inode, _ := strconv.ParseUint(fields[9], 10, 64)
		out = append(out, raw{lkey{proto, local.Addr, local.Port}, inode})
	}
	return out, sc.Err()
}

// ephemeralRange is the port range the kernel hands to outgoing connections.
func ephemeralRange(proc string) (lo, hi int) {
	lo, hi = 32768, 60999
	b, err := os.ReadFile(filepath.Join(proc, "sys", "net", "ipv4", "ip_local_port_range"))
	if err != nil || len(b) > 64 {
		return
	}
	f := strings.Fields(string(b))
	if len(f) != 2 {
		return
	}
	a, err1 := strconv.Atoi(f[0])
	z, err2 := strconv.Atoi(f[1])
	if err1 == nil && err2 == nil && a > 0 && z >= a && z < 65536 {
		lo, hi = a, z
	}
	return
}
