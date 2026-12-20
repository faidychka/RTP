package main

// The live page. The speed of the nodes is read every 10 seconds, as often as they report it. While
// somebody has the page open, the users of a node are read again as soon as its next flush is due.
// A node flushes user counters once in 2 minutes, so nothing fresher than that exists per user.

import (
	"context"
	"log"
	"slices"
	"sync"
	"time"
)

const (
	flushSecs = 120
	liveTick  = 10 * time.Second
	pulseKeep = 60          // points on the live chart
	liveIdle  = time.Minute // stop this long after the last viewer
)

// flow is what the users of one node moved between its last two flushes.
type flow struct {
	at, secs int64
	users    map[int64]int64
}

// pulse is how much all nodes sent at one moment.
type pulse struct {
	T  int64   `json:"t"`
	Tx float64 `json:"tx"`
}

type watcher struct {
	mu      sync.Mutex
	seen    time.Time
	on      bool
	ver     int64 // bumped on every flush, so that the page knows when to reload the users
	nodes   []Node
	pulse   []pulse
	flows   map[int64]*flow // by node id
	total   pack            // today's counters as last read
	day, to int64
	since   int64 // when total was first read
}

// look marks a viewer and starts the watching if it is not running.
func (a *App) look() {
	w := &a.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	w.seen = time.Now()
	if !w.on {
		w.on = true
		go a.watchLoop()
	}
}

func (a *App) watchLoop() {
	w := &a.watch
	defer func() {
		w.mu.Lock()
		w.on, w.flows, w.total = false, nil, nil
		w.mu.Unlock()
		a.forgetLive()
	}()
	last := a.getInt("last_poll")
	total, err := loadPack(a.db, kDay, last/86400*86400)
	if err != nil {
		log.Print("live: ", err)
		return
	}
	a.mu.RLock()
	v := a.speed
	a.mu.RUnlock()
	w.mu.Lock()
	w.begin(total, last, v)
	w.mu.Unlock()
	tick := time.NewTicker(liveTick)
	defer tick.Stop()
	for {
		w.mu.Lock()
		idle := time.Since(w.seen) > liveIdle
		w.mu.Unlock()
		if idle {
			return
		}
		if err := a.watchOnce(); err != nil {
			log.Print("live: ", err)
		}
		<-tick.C
	}
}

// runPulse reads the nodes all the time: a tiny request, and the chart is full whenever one opens it.
func (a *App) runPulse() {
	for ; ; time.Sleep(liveTick) {
		ctx, cancel := context.WithTimeout(context.Background(), liveTick)
		nodes, err := call[[]Node](ctx, a.remote(), "GET", "/api/nodes", nil)
		cancel()
		if err != nil {
			continue // the collector reports connection errors
		}
		p := pulse{T: time.Now().Unix()}
		for i := range nodes {
			_, tx := nodes[i].speed()
			p.Tx += tx
		}
		w := &a.watch
		w.mu.Lock()
		w.nodes, w.pulse = nodes, append(w.pulse, p)
		w.pulse = w.pulse[max(0, len(w.pulse)-pulseKeep):]
		w.mu.Unlock()
	}
}

func (n *Node) speed() (rx, tx float64) {
	if !n.IsConnected || n.System == nil || n.System.Stats.Interface == nil {
		return 0, 0
	}
	return n.System.Stats.Interface.RxSec, n.System.Stats.Interface.TxSec
}

func (a *App) watchOnce() error {
	w, r := &a.watch, a.remote()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ids := map[string]int64{}
	for id, n := range a.snapshot().nodeName {
		ids[n.UUID] = id
	}
	now := time.Now().Unix()
	var due []string
	w.mu.Lock()
	for _, n := range w.nodes {
		if id, ok := ids[n.UUID]; ok && w.due(id, now) {
			due = append(due, n.UUID)
		}
	}
	w.mu.Unlock()
	if len(due) == 0 {
		return nil
	}
	u, err := r.usage(ctx, now/86400, due)
	if err != nil {
		return err
	}
	w.mu.Lock()
	changed := w.merge(u, ids, now)
	w.mu.Unlock()
	if changed {
		a.forgetLive()
	}
	return nil
}

// begin starts from what the last poll knew.
func (w *watcher) begin(total pack, last int64, v speed) {
	w.total, w.day, w.since, w.to = total, last/86400, last, v.to
	w.flows = map[int64]*flow{}
	for k, b := range v.grown {
		u, n := k.split()
		if w.flows[n] == nil {
			w.flows[n] = &flow{secs: v.to - v.from, users: map[int64]int64{}}
		}
		w.flows[n].users[u] = b
	}
}

// due: the next flush is near, or the last one was just seen and may not have been complete.
func (w *watcher) due(node, now int64) bool {
	f := w.flows[node]
	return f == nil || now-f.at >= flushSecs-10 || now-f.at < 15
}

func (w *watcher) merge(u nodeUsage, ids map[string]int64, now int64) (changed bool) {
	if d := now / 86400; d != w.day { // counters start again with the UTC day
		w.day, w.total = d, pack{}
	}
	w.to = now
	for _, n := range u.Nodes {
		id, ok := ids[n.UUID]
		if !ok {
			continue
		}
		f := w.flows[id]
		if f == nil {
			f = &flow{}
			w.flows[id] = f
		}
		grown := map[int64]int64{}
		for _, x := range n.Users {
			k, t := mkKey(x.ID, id), int64(x.Total)
			if t > w.total[k] {
				grown[x.ID] = t - w.total[k]
				w.total[k] = t
			}
		}
		prev := max(f.at, w.since)
		switch {
		case len(grown) > 0 && f.at > 0 && now-f.at < flushSecs/2: // the rest of the same flush
			for k, b := range grown {
				f.users[k] += b
			}
		case len(grown) > 0:
			f.secs = max(1, (now-prev+flushSecs/2)/flushSecs) * flushSecs
			f.users, f.at = grown, now
		case now-prev > 2*flushSecs-30 && len(f.users) > 0: // a flush came without any traffic
			f.users, f.at = nil, now-flushSecs+20
		default:
			continue
		}
		changed = true
	}
	if changed {
		w.ver++
	}
	return changed
}

// forgetLive drops the cached live summary.
func (a *App) forgetLive() {
	a.mu.Lock()
	delete(a.cache, "sum/"+live)
	a.mu.Unlock()
}

// liveRows is the current speed in bytes per second, per user and node.
func (a *App) liveRows() (from, to int64, out []row) {
	w := &a.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.on && w.ver > 0 && w.flows != nil {
		for n, f := range w.flows {
			for u, b := range f.users {
				out = append(out, row{u, n, float64(b) / float64(f.secs)})
			}
		}
		return w.to - flushSecs, w.to, out
	}
	a.mu.RLock()
	v := a.speed
	a.mu.RUnlock()
	for k, b := range v.grown {
		u, n := k.split()
		out = append(out, row{u, n, float64(b) / float64(v.to-v.from)})
	}
	return v.from, v.to, out
}

type nodeNet struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Cc     string  `json:"cc"`
	Rx     float64 `json:"rx"`
	Tx     float64 `json:"tx"`
	Online int     `json:"online"`
}

// liveNet is the network speed of the nodes a moment ago.
func (a *App) liveNet() any {
	a.look()
	d := a.snapshot()
	a.watch.mu.Lock()
	nodes, ver, pulses := a.watch.nodes, a.watch.ver, slices.Clone(a.watch.pulse)
	a.watch.mu.Unlock()
	if nodes == nil {
		nodes = d.Nodes
	}
	ids := map[string]int64{}
	for id, n := range d.nodeName {
		ids[n.UUID] = id
	}
	out := struct {
		Ver    int64     `json:"ver"`
		Rx     float64   `json:"rx"`
		Tx     float64   `json:"tx"`
		Online int       `json:"online"`
		Nodes  []nodeNet `json:"nodes"`
		Pulse  []pulse   `json:"pulse"`
	}{Ver: ver, Nodes: []nodeNet{}, Pulse: pulses}
	for _, n := range nodes {
		x := nodeNet{ID: ids[n.UUID], Name: n.Name, Cc: n.Country, Online: n.UsersOnline}
		x.Rx, x.Tx = n.speed()
		out.Rx += x.Rx
		out.Tx += x.Tx
		out.Online += x.Online
		out.Nodes = append(out.Nodes, x)
	}
	return out
}
