package main

// Queries and the attribution of traffic to hosts.
//
// Remnawave reports traffic per user and node, never per host. Within a node the bytes are split
// between the hosts that user can reach there, weighted by how busy each inbound is. One possible
// host means the number is exact; otherwise it is marked as an estimate ("approx").

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Dir struct {
	Nodes   []Node   `json:"nodes"`
	Hosts   []Host   `json:"hosts"`
	Squads  []Squad  `json:"squads"`
	Metrics []Metric `json:"metrics"`

	users    map[int64]*User
	nodeName map[int64]nodeRef
	live     map[string]*Node
	cand     map[int64][]cand
	squadIn  map[string]map[string]bool
}

type nodeRef struct {
	ID             int64
	UUID, Name, Cc string
}

type cand struct {
	host    int
	inbound string
	weight  float64
}

type share struct {
	parts    []cand // weights sum to 1
	lte      float64
	lteExact bool
}

const bypassTag = "LTE"

func (h *Host) lte() bool { return hasLTE(append([]string{h.Tag}, h.Tags...)) }

func hasLTE(tags []string) bool {
	return slices.ContainsFunc(tags, func(t string) bool { return strings.Contains(strings.ToUpper(t), bypassTag) })
}

// parseBytes accepts "123456" as well as "1.25 GiB".
func parseBytes(s string) float64 {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	unit := ""
	if i >= 0 {
		s, unit = s[:i], strings.ToUpper(strings.TrimSpace(s[i:]))
	}
	v, _ := strconv.ParseFloat(s, 64)
	base := 1000.0
	if strings.Contains(unit, "I") {
		base = 1024
	}
	if unit != "" {
		if p := strings.IndexByte("BKMGTPE", unit[0]); p > 0 {
			v *= math.Pow(base, float64(p))
		}
	}
	return v
}

func (a *App) loadDir() error {
	d := &Dir{}
	if s := a.get("dir"); s != "" {
		if err := json.Unmarshal([]byte(s), d); err != nil {
			return err
		}
	}
	d.users, d.nodeName = map[int64]*User{}, map[int64]nodeRef{}
	rows, err := a.db.Query("SELECT json FROM users")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		u := &User{}
		if err := rows.Scan(&s); err == nil && json.Unmarshal([]byte(s), u) == nil {
			d.users[u.ID] = u
		}
	}
	nr, err := a.db.Query("SELECT id,uuid,name,cc FROM nodes")
	if err != nil {
		return err
	}
	defer nr.Close()
	for nr.Next() {
		var n nodeRef
		if err := nr.Scan(&n.ID, &n.UUID, &n.Name, &n.Cc); err != nil {
			return err
		}
		d.nodeName[n.ID] = n
	}
	d.index()
	a.mu.Lock()
	a.dir = d
	a.gen++
	a.cache = map[string]any{}
	a.mu.Unlock()
	return nil
}

func (d *Dir) index() {
	d.live, d.cand, d.squadIn = map[string]*Node{}, map[int64][]cand{}, map[string]map[string]bool{}
	for i := range d.Nodes {
		d.live[d.Nodes[i].UUID] = &d.Nodes[i]
	}
	for _, s := range d.Squads {
		m := map[string]bool{}
		for _, in := range s.Inbounds {
			m[in.UUID] = true
		}
		d.squadIn[s.UUID] = m
	}
	load := map[string]float64{}
	for _, m := range d.Metrics {
		for _, in := range m.In {
			load[m.NodeUUID+"/"+in.Tag] = parseBytes(in.Up) + parseBytes(in.Down)
		}
	}
	for id, ref := range d.nodeName {
		n := d.live[ref.UUID]
		if n == nil {
			continue
		}
		active := map[string]string{}
		for _, in := range n.Profile.Inbounds {
			active[in.UUID] = in.Tag
		}
		for hi := range d.Hosts {
			h := &d.Hosts[hi]
			tag, ok := active[h.Inbound.UUID]
			if !ok || h.IsDisabled || !h.onNode(n.UUID) {
				continue
			}
			d.cand[id] = append(d.cand[id], cand{hi, h.Inbound.UUID, load[n.UUID+"/"+tag]})
		}
	}
}

// onNode: the explicit node list wins, then the address match, then any node with the inbound.
func (h *Host) onNode(node string) bool {
	if len(h.Nodes) > 0 {
		return slices.Contains(h.Nodes, node)
	}
	return len(h.OnNodes) == 0 || slices.Contains(h.OnNodes, node)
}

func (d *Dir) split(user, node int64) share {
	all := d.cand[node]
	list := all
	if u := d.users[user]; u != nil && len(u.Squads) > 0 && len(d.squadIn) > 0 {
		list = nil
		for _, c := range all {
			if d.allowed(u, &d.Hosts[c.host]) {
				list = append(list, c)
			}
		}
		if len(list) == 0 { // squads changed since the traffic was used
			list = all
		}
	}
	nodeLTE := false
	if n := d.live[d.nodeName[node].UUID]; n != nil {
		nodeLTE = hasLTE(n.Tags)
	}
	if len(list) == 0 {
		if nodeLTE {
			return share{lte: 1, lteExact: true}
		}
		return share{lteExact: true}
	}
	weight, count, sum := map[string]float64{}, map[string]float64{}, 0.0
	for _, c := range list {
		if count[c.inbound] == 0 {
			weight[c.inbound] = c.weight
			sum += c.weight
		}
		count[c.inbound]++
	}
	s := share{}
	lte := 0
	for _, c := range list {
		w := 1 / float64(len(weight))
		if sum > 0 {
			w = weight[c.inbound] / sum
		}
		w /= count[c.inbound]
		s.parts = append(s.parts, cand{c.host, c.inbound, w})
		if d.Hosts[c.host].lte() || nodeLTE {
			s.lte += w
			lte++
		}
	}
	s.lteExact = lte == 0 || lte == len(list)
	if lte == len(list) {
		s.lte = 1
	}
	return s
}

func (d *Dir) allowed(u *User, h *Host) bool {
	in := func(list []string) bool {
		for _, s := range u.Squads {
			if slices.Contains(list, s.UUID) {
				return true
			}
		}
		return false
	}
	if h.Squads != nil {
		if h.Squads.Mode == "EXCLUDE" && in(h.Squads.Squads) || h.Squads.Mode == "ALLOW_ONLY" && !in(h.Squads.Squads) {
			return false
		}
	}
	for _, s := range u.Squads {
		if d.squadIn[s.UUID][h.Inbound.UUID] {
			return true
		}
	}
	return false
}

// splitter memoises split() for one request: users with the same squads share a result.
func (d *Dir) splitter() func(user, node int64) share {
	memo := map[string]share{}
	return func(user, node int64) share {
		k := strconv.FormatInt(node, 10)
		if u := d.users[user]; u != nil {
			for _, s := range u.Squads {
				k += "/" + s.UUID
			}
		}
		s, ok := memo[k]
		if !ok {
			s = d.split(user, node)
			memo[k] = s
		}
		return s
	}
}

// ---------- windows ----------

type window struct {
	From    int64 `json:"from"`
	To      int64 `json:"to"`
	Daily   bool  `json:"daily"` // whole UTC days from the daily table instead of rolling data
	Step    int64 `json:"step"`
	Partial bool  `json:"partial"` // data collection started inside the window
	frac    float64
}

var ranges = map[string]struct{ dur, step int64 }{
	"15m": {900, 300}, "1h": {3600, 300}, "3h": {3 * 3600, 600}, "6h": {6 * 3600, 900},
	"12h": {12 * 3600, 1800}, "24h": {86400, 3600}, "3d": {3 * 86400, 3 * 3600}, "7d": {7 * 86400, 6 * 3600},
	"14d": {14 * 86400, 86400}, "30d": {30 * 86400, 86400}, "90d": {90 * 86400, 86400},
	"365d": {365 * 86400, 7 * 86400}, "all": {5 * 365 * 86400, 30 * 86400},
}

// live is a pseudo-range: bytes per second right now instead of a volume.
const live = "live"

func (a *App) window(name string) window {
	r, ok := ranges[name]
	if !ok {
		r = ranges["24h"]
	}
	to := a.getInt("data_to")
	if to == 0 {
		to = time.Now().Unix() / step * step
	}
	first := a.getInt("first_poll")
	if name == "all" {
		r.dur = ((to-1)/86400 - a.began() + 1) * 86400
		if r.dur <= 100*86400 {
			r.step = 86400
		} else if r.dur <= 500*86400 {
			r.step = 7 * 86400
		}
	}
	w := window{From: to - r.dur, To: to, Step: r.step, frac: 1}
	if r.dur >= 86400 { // older data only exists per hour
		w.From = w.From / 3600 * 3600
	}
	if r.dur < 3*86400 {
		w.Partial = first > w.From+step
		return w
	}
	if first > w.From || r.step >= 86400 { // long range, or not enough rolling data: calendar days
		day := (to - 1) / 86400
		w.Daily, w.Step = true, max(r.step, 86400)
		w.From = (day - r.dur/86400 + 1) * 86400
		w.frac = float64(to-day*86400) / 86400
	}
	return w
}

// prev is the same window one length earlier. With calendar days the last one is only partly
// over, so its counterpart is scaled by the same fraction.
func (w window) prev() window {
	p := w
	if w.Daily {
		n := (w.To-1)/86400 - w.From/86400 + 1
		p.From, p.To = w.From-n*86400, w.From
	} else {
		dur := w.To - w.From
		if dur >= 86400 {
			dur = dur / 3600 * 3600
		}
		p.From, p.To = w.From-dur, w.From
	}
	return p
}

type span struct {
	kind     int
	from, to int64
}

// spans covers the window with as few packs as possible: finished 30-day blocks and the days
// around them, or whole hours with 5-minute slots at the edges.
func (a *App) spans(w window) ([]span, error) {
	if w.Daily {
		var out []span
		at := w.From
		err := a.each("SELECT ts FROM totals WHERE kind=? AND node=0 AND ts>=? AND ts<=? ORDER BY ts", []any{kBlock, w.From, w.To - blockSecs}, func(scan func(...any) error) error {
			var b int64
			err := scan(&b)
			out = append(out, span{kDay, at, b}, span{kBlock, b, b + 1})
			at = b + blockSecs
			return err
		})
		return append(out, span{kDay, at, w.To}), err
	}
	lo, hi := (w.From+3599)/3600*3600, w.To/3600*3600
	if lo >= hi {
		return []span{{kSlot, w.From, w.To}}, nil
	}
	return []span{{kSlot, w.From, lo}, {kHour, lo, hi}, {kSlot, hi, w.To}}, nil
}

type row struct {
	user, node int64
	b          float64
}

func (a *App) rows(w window, isPrev bool) ([]row, error) {
	last := int64(-1)
	if isPrev && w.Daily {
		last = (w.To - 1) / 86400 * 86400
	}
	whole := w
	if last > 0 {
		whole.To = last
	}
	spans, err := a.spans(whole)
	if err != nil {
		return nil, err
	}
	if last > 0 {
		spans = append(spans, span{kDay, last, w.To})
	}
	var out []row
	for s := range int64(shards) {
		sum := map[key]float64{}
		for _, p := range spans {
			err := scan(a.db, p.kind, s, p.from, p.to, func(ts int64, k key, v int64) {
				if ts == last {
					sum[k] += float64(v) * w.frac
				} else {
					sum[k] += float64(v)
				}
			})
			if err != nil {
				return nil, err
			}
		}
		for k, b := range sum {
			u, n := k.split()
			out = append(out, row{u, n, b})
		}
	}
	return out, nil
}

type point struct {
	T     int64   `json:"t"`
	Bytes float64 `json:"b"`
	LTE   float64 `json:"lte"`
	Users int     `json:"u"`
}

// series buckets traffic over time; lteOf gives the bypass fraction per node. Zero user or node
// means all; a user together with a node is not needed anywhere.
func (a *App) series(w window, user, node int64, lteOf map[int64]float64) ([]point, error) {
	// Up to an hour, buckets sit on round clock times; longer ones are counted from the window start.
	start := w.From
	if !w.Daily && w.Step <= 3600 {
		start = w.From / w.Step * w.Step
	}
	var out []point
	for x := start; x < w.To; x += w.Step {
		out = append(out, point{T: x})
	}
	add := func(ts, n int64, b float64) {
		p := &out[(ts-start)/w.Step]
		p.Bytes += b
		p.LTE += b * lteOf[n]
	}
	spans := []span{{kSlot, w.From, w.To}}
	if w.Daily { // blocks are too coarse for a chart
		spans[0].kind = kDay
	} else if w.Step >= 3600 {
		spans, _ = a.spans(w)
	}
	if user != 0 {
		for _, p := range spans {
			err := scan(a.db, p.kind, user%shards, p.from, p.to, func(ts int64, k key, v int64) {
				if u, n := k.split(); u == user {
					add(ts, n, float64(v))
				}
			})
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	kind, unit := kSlot, int64(step)
	if w.Daily {
		kind, unit = kDay, 86400
	} else if w.Step >= 3600 {
		kind, unit = kHour, 3600
	}
	err := a.each("SELECT ts,node,bytes,users FROM totals WHERE kind=? AND ts>=? AND ts<?", []any{kind, w.From, w.To}, func(scan func(...any) error) error {
		var ts, n int64
		var b float64
		var users int
		err := scan(&ts, &n, &b, &users)
		if n == node && w.Step == unit { // distinct users do not add up over longer buckets
			out[(ts-start)/w.Step].Users = users
		}
		if n > 0 && (node == 0 || n == node) {
			add(ts, n, b)
		}
		return err
	})
	return out, err
}

// ---------- summary ----------

type userRow struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Status    string  `json:"status"`
	Tag       string  `json:"tag"`
	Squads    string  `json:"squads"`
	Bytes     float64 `json:"b"`
	Prev      float64 `json:"prev"`
	LTE       float64 `json:"lte"`
	LTEApprox bool    `json:"lteApprox"`
	Nodes     int     `json:"nodes"`
	TopNode   string  `json:"topNode"`
	TopHost   string  `json:"topHost"`
	Online    int64   `json:"online"`
	topB      float64
	hosts     map[int]float64
}

type nodeRow struct {
	ID       int64   `json:"id"`
	UUID     string  `json:"uuid"`
	Name     string  `json:"name"`
	Cc       string  `json:"cc"`
	Provider string  `json:"provider"`
	Bytes    float64 `json:"b"`
	Prev     float64 `json:"prev"`
	LTE      float64 `json:"lte"`
	Users    int     `json:"users"`
	TopUser  string  `json:"topUser"`
	TopID    int64   `json:"topId"`
	TopBytes float64 `json:"topB"`
	Live     *Node   `json:"live"`
}

type hostRow struct {
	UUID    string   `json:"uuid"`
	Remark  string   `json:"remark"`
	Address string   `json:"address"`
	Tags    []string `json:"tags"`
	LTE     bool     `json:"lte"`
	Off     bool     `json:"off"`
	Hidden  bool     `json:"hidden"`
	Nodes   []string `json:"nodes"`
	Bytes   float64  `json:"b"`
	Users   int      `json:"users"`
	Approx  bool     `json:"approx"`
}

type named struct {
	Name  string  `json:"name"`
	Bytes float64 `json:"b"`
	Users int     `json:"users"`
}

type summary struct {
	Window   window    `json:"window"`
	Total    float64   `json:"total"`
	Prev     float64   `json:"prev"`
	LTE      float64   `json:"lte"`
	LTEPrev  float64   `json:"ltePrev"`
	LTEUsers int       `json:"lteUsers"`
	LTEExact bool      `json:"lteExact"`
	NoHost   float64   `json:"noHost"` // traffic on nodes without any known host
	Users    []userRow `json:"users"`
	Nodes    []nodeRow `json:"nodes"`
	Hosts    []hostRow `json:"hosts"`
	Squads   []named   `json:"squads"`
	Tags     []named   `json:"tags"`
	Series   []point   `json:"series"`
	lteOf    map[int64]float64
}

func unix(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}

func (d *Dir) userName(id int64) string {
	if u := d.users[id]; u != nil {
		return u.Username
	}
	return "#" + strconv.FormatInt(id, 10)
}

func (a *App) snapshot() *Dir {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.dir
}

// cached computes a result once per data generation.
func cached[T any](a *App, key string, f func() (T, error)) (T, error) {
	a.mu.RLock()
	gen := a.gen
	v, ok := a.cache[key]
	a.mu.RUnlock()
	if ok {
		return v.(T), nil
	}
	r, err := f()
	if err == nil {
		a.mu.Lock()
		if a.gen == gen {
			if len(a.cache) > 500 {
				a.cache = map[string]any{}
			}
			a.cache[key] = r
		}
		a.mu.Unlock()
	}
	return r, err
}

func (a *App) summary(rng string) (*summary, error) {
	return cached(a, "sum/"+rng, func() (*summary, error) {
		d, w := a.snapshot(), a.window(rng)
		var rows, prev []row
		var err error
		if rng == live {
			w = window{}
			w.From, w.To, rows = a.liveRows()
		} else if rows, err = a.rows(w, false); err == nil && (!w.Daily || w.prev().From >= a.began()*86400) {
			prev, err = a.rows(w.prev(), true) // half a period would make a false comparison
		}
		if err != nil {
			return nil, err
		}
		s := &summary{Window: w, LTEExact: true, lteOf: map[int64]float64{}}
		split := d.splitter()
		users, nodes := map[int64]*userRow{}, map[int64]*nodeRow{}
		hosts := make([]hostRow, len(d.Hosts))
		for i := range d.Hosts {
			h := &d.Hosts[i]
			tags := append([]string{}, h.Tags...)
			if h.Tag != "" {
				tags = append(tags, h.Tag)
			}
			hosts[i] = hostRow{UUID: h.UUID, Remark: h.Remark, Address: h.Address, Tags: tags, LTE: h.lte(), Off: h.IsDisabled, Hidden: h.IsHidden, Nodes: []string{}}
		}
		for id, cs := range d.cand {
			for _, c := range cs {
				hosts[c.host].Nodes = append(hosts[c.host].Nodes, d.nodeName[id].Name)
			}
		}
		for i := range hosts {
			sort.Strings(hosts[i].Nodes)
		}
		node := func(id int64) *nodeRow {
			n := nodes[id]
			if n == nil {
				ref := d.nodeName[id]
				n = &nodeRow{ID: id, UUID: ref.UUID, Name: ref.Name, Cc: ref.Cc, Live: d.live[ref.UUID]}
				if n.Live != nil && n.Live.Provider != nil {
					n.Provider = n.Live.Provider.Name
				}
				nodes[id] = n
			}
			return n
		}
		for id, ref := range d.nodeName {
			if d.live[ref.UUID] != nil {
				node(id) // idle nodes are worth showing too
			}
		}
		for _, r := range rows {
			u := users[r.user]
			if u == nil {
				u = &userRow{ID: r.user, Name: d.userName(r.user), hosts: map[int]float64{}}
				if x := d.users[r.user]; x != nil {
					u.Status, u.Tag, u.Online = x.Status, x.Tag, unix(x.Traffic.OnlineAt)
					if x.Deleted {
						u.Status = "DELETED"
					}
					var names []string
					for _, q := range x.Squads {
						names = append(names, q.Name)
					}
					u.Squads = strings.Join(names, ", ")
				}
				users[r.user] = u
			}
			sh, n := split(r.user, r.node), node(r.node)
			s.Total += r.b
			u.Bytes += r.b
			u.Nodes++
			n.Bytes += r.b
			n.Users++
			if r.b > u.topB {
				u.topB, u.TopNode = r.b, n.Name
			}
			if r.b > n.TopBytes {
				n.TopBytes, n.TopUser, n.TopID = r.b, u.Name, r.user
			}
			s.LTE += r.b * sh.lte
			u.LTE += r.b * sh.lte
			n.LTE += r.b * sh.lte
			if !sh.lteExact {
				u.LTEApprox, s.LTEExact = true, false
			}
			if len(sh.parts) == 0 {
				s.NoHost += r.b
			}
			for _, p := range sh.parts {
				if p.weight == 0 {
					continue
				}
				h := &hosts[p.host]
				h.Bytes += r.b * p.weight
				h.Approx = h.Approx || len(sh.parts) > 1
				if u.hosts[p.host] == 0 {
					h.Users++
				}
				u.hosts[p.host] += r.b * p.weight
			}
		}
		for _, r := range prev {
			s.Prev += r.b
			s.LTEPrev += r.b * split(r.user, r.node).lte
			node(r.node).Prev += r.b
			if u := users[r.user]; u != nil {
				u.Prev += r.b
			}
		}
		squads, tags := map[string]*named{}, map[string]*named{}
		add := func(m map[string]*named, k, none string, b float64) {
			if k == "" {
				k = none
			}
			if m[k] == nil {
				m[k] = &named{Name: k}
			}
			m[k].Bytes += b
			m[k].Users++
		}
		s.Users, s.Nodes, s.Hosts = []userRow{}, []nodeRow{}, hosts
		for _, u := range users {
			best := 0.0
			for h, b := range u.hosts {
				if b > best || b == best && hosts[h].Remark < u.TopHost {
					best, u.TopHost = b, hosts[h].Remark
				}
			}
			if u.LTE > 0 {
				s.LTEUsers++
			}
			add(tags, u.Tag, "без тега", u.Bytes)
			add(squads, u.Squads, "без сквада", u.Bytes)
			u.hosts = nil // the result stays in the cache
			s.Users = append(s.Users, *u)
		}
		for id, n := range nodes {
			if n.Bytes > 0 {
				s.lteOf[id] = n.LTE / n.Bytes
			}
			s.Nodes = append(s.Nodes, *n)
		}
		s.Squads, s.Tags = flat(squads), flat(tags)
		sort.Slice(s.Users, func(i, j int) bool {
			x, y := s.Users[i], s.Users[j]
			return x.Bytes > y.Bytes || x.Bytes == y.Bytes && x.ID < y.ID
		})
		sort.Slice(s.Nodes, func(i, j int) bool {
			x, y := s.Nodes[i], s.Nodes[j]
			return x.Bytes > y.Bytes || x.Bytes == y.Bytes && x.ID < y.ID
		})
		sort.SliceStable(s.Hosts, func(i, j int) bool { return s.Hosts[i].Bytes > s.Hosts[j].Bytes })
		if rng == live { // the chart shows how the speed got here
			to := a.getInt("data_to")
			w = window{From: to - 3*3600, To: to, Step: step}
		}
		s.Series, err = a.series(w, 0, 0, s.lteOf)
		return s, err
	})
}

func flat(m map[string]*named) []named {
	out := []named{}
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Bytes > out[j].Bytes || out[i].Bytes == out[j].Bytes && out[i].Name < out[j].Name
	})
	return out
}

// ---------- when people use it ----------

type patterns struct {
	Hours   int            `json:"hours"` // observed hours behind the averages
	Since   int64          `json:"since"`
	Grid    [7][24]float64 `json:"grid"` // average bytes per hour, Monday first
	Seen    [7][24]int     `json:"seen"`
	Hour    [24]float64    `json:"hour"`
	HourLTE [24]float64    `json:"hourLte"`
	Users   [24]float64    `json:"users"`   // average distinct users in that hour
	Online  [24]float64    `json:"online"`  // average simultaneously online
	Weekday [7]float64     `json:"weekday"` // average bytes per day
}

// each runs a query and calls f for every row.
func (a *App) each(q string, args []any, f func(scan func(...any) error) error) error {
	rs, err := a.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rs.Close()
	for rs.Next() {
		if err := f(rs.Scan); err != nil {
			return err
		}
	}
	return rs.Err()
}

func (a *App) patterns(days int, user, node int64, loc *time.Location) (*patterns, error) {
	return cached(a, fmt.Sprintf("pat/%d/%d/%d/%s", days, user, node, loc), func() (*patterns, error) {
		sum, err := a.summary("7d")
		if err != nil {
			return nil, err
		}
		now := a.getInt("data_to")
		from := max(now-int64(days)*86400, (a.getInt("first_poll")+3599)/3600*3600)
		if user != 0 { // hours per user are not kept forever
			from = max(from, (now/3600-hourlyDays*24)*3600)
		}
		to := now / 3600 * 3600
		if to <= from { // under one full hour of data: show what there is
			from, to = (now-1)/3600*3600, now
		}
		p := &patterns{Since: from}
		type hr struct{ b, lte, users float64 }
		hours := map[int64]*hr{}
		at := func(h int64) *hr {
			if hours[h] == nil {
				hours[h] = &hr{}
			}
			return hours[h]
		}
		span := []any{from, to}
		// Hours when the collector ran count even if nobody used anything: zeros belong in an average.
		err = a.each("SELECT DISTINCT ts/3600 FROM online WHERE node=0 AND ts>=? AND ts<?", span, func(scan func(...any) error) error {
			var h int64
			err := scan(&h)
			at(h)
			return err
		})
		if err != nil {
			return nil, err
		}
		add := func(ts, n int64, b float64) {
			at(ts / 3600).b += b
			at(ts / 3600).lte += b * sum.lteOf[n]
		}
		if user != 0 {
			err = scan(a.db, kHour, user%shards, from, to, func(ts int64, k key, v int64) {
				if u, n := k.split(); u == user {
					add(ts, n, float64(v))
				}
			})
			if err != nil {
				return nil, err
			}
		}
		if user == 0 {
			err = a.each("SELECT ts,node,bytes,users FROM totals WHERE kind=? AND ts>=? AND ts<?", []any{kHour, from, to}, func(scan func(...any) error) error {
				var ts, n int64
				var b, users float64
				err := scan(&ts, &n, &b, &users)
				if n == node {
					at(ts / 3600).users = users
				}
				if n > 0 && (node == 0 || n == node) {
					add(ts, n, b)
				}
				return err
			})
			if err != nil {
				return nil, err
			}
			var cnt [24]float64
			err = a.each("SELECT ts/3600,AVG(n) FROM online WHERE ts>=? AND ts<? AND node=? GROUP BY 1", append(span, node), func(scan func(...any) error) error {
				var h int64
				var n float64
				err := scan(&h, &n)
				hh := time.Unix(h*3600, 0).In(loc).Hour()
				p.Online[hh] += n
				cnt[hh]++
				return err
			})
			if err != nil {
				return nil, err
			}
			for h := range 24 {
				p.Online[h] /= max(cnt[h], 1)
			}
		}
		var seen [24]float64
		for h, v := range hours {
			t := time.Unix(h*3600, 0).In(loc)
			wd, hh := (int(t.Weekday())+6)%7, t.Hour()
			p.Grid[wd][hh] += v.b
			p.Seen[wd][hh]++
			p.Hour[hh] += v.b
			p.HourLTE[hh] += v.lte
			p.Users[hh] += v.users
			seen[hh]++
			p.Hours++
		}
		for h := range 24 {
			for wd := range 7 {
				p.Grid[wd][h] /= float64(max(p.Seen[wd][h], 1))
			}
			n := max(seen[h], 1)
			p.Hour[h] /= n
			p.HourLTE[h] /= n
			p.Users[h] /= n
		}
		// Weekdays come from the daily table, so they work from day one thanks to the history load.
		today, weeks := now/86400, max(days/7, 4)
		week := func(ts int64, b float64) { p.Weekday[(ts/86400+3)%7] += b / float64(weeks) } // 1970-01-01 was a Thursday
		lo, hi := (today-int64(weeks*7))*86400, today*86400
		if user != 0 {
			err = scan(a.db, kDay, user%shards, lo, hi, func(ts int64, k key, v int64) {
				if u, _ := k.split(); u == user {
					week(ts, float64(v))
				}
			})
			return p, err
		}
		err = a.each("SELECT ts,bytes FROM totals WHERE kind=? AND ts>=? AND ts<? AND node=?", []any{kDay, lo, hi, node}, func(scan func(...any) error) error {
			var ts int64
			var b float64
			err := scan(&ts, &b)
			week(ts, b)
			return err
		})
		return p, err
	})
}

// ---------- insights ----------

type insight struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	A      float64 `json:"a"`
	B      float64 `json:"b"`
	T      int64   `json:"t"`
}

type insights struct {
	Spikes   []insight      `json:"spikes"`   // A: today, B: average day of the previous week
	Limits   []insight      `json:"limits"`   // A: used, B: limit, T: days left at this pace, -1 unknown
	Sleeping []insight      `json:"sleeping"` // active, nothing for a week; A: lifetime, T: last online
	Expiring []insight      `json:"expiring"` // A: last week's traffic, T: expires at
	New      []insight      `json:"new"`      // created in the last 7 days; A: traffic since
	Lifetime []insight      `json:"lifetime"` // A: lifetime traffic, T: created
	Counts   map[string]int `json:"counts"`
	Statuses map[string]int `json:"statuses"`
}

func (a *App) insights() (*insights, error) {
	return cached(a, "ins", func() (*insights, error) {
		d, now := a.snapshot(), time.Now().Unix()
		today := now / 86400
		cur, avg := map[int64]float64{}, map[int64]float64{}
		for s := range int64(shards) {
			err := scan(a.db, kDay, s, (today-7)*86400, (today+1)*86400, func(ts int64, k key, v int64) {
				if u, _ := k.split(); ts == today*86400 {
					cur[u] += float64(v)
				} else {
					avg[u] += float64(v) / 7
				}
			})
			if err != nil {
				return nil, err
			}
		}
		r := &insights{Statuses: map[string]int{}, Counts: map[string]int{}}
		for id, u := range d.users {
			if u.Deleted {
				continue
			}
			r.Statuses[u.Status]++
			mk := func(x, y float64, t int64) insight { return insight{id, u.Username, u.Status, x, y, t} }
			week := avg[id]*7 + cur[id]
			if cur[id] > 2<<30 && cur[id] > 3*avg[id] {
				r.Spikes = append(r.Spikes, mk(cur[id], avg[id], 0))
			}
			r.Lifetime = append(r.Lifetime, mk(u.Traffic.Lifetime, 0, unix(u.CreatedAt)))
			if c := unix(u.CreatedAt); c > now-7*86400 {
				r.New = append(r.New, mk(week, 0, c))
			}
			if u.Status != "ACTIVE" {
				continue
			}
			if u.Limit > 0 && u.Traffic.Used >= .8*u.Limit {
				left := int64(-1)
				if avg[id] > 0 {
					left = int64(max(0, u.Limit-u.Traffic.Used) / avg[id])
				}
				r.Limits = append(r.Limits, mk(u.Traffic.Used, u.Limit, left))
			}
			if on := unix(u.Traffic.OnlineAt); on == 0 && u.Traffic.FirstAt == nil {
				r.Counts["never"]++
			} else if on < now-7*86400 {
				r.Sleeping = append(r.Sleeping, mk(u.Traffic.Lifetime, 0, on))
			}
			if e := unix(u.ExpireAt); e > now && e < now+3*86400 {
				r.Expiring = append(r.Expiring, mk(week, 0, e))
			}
		}
		top := func(name string, l *[]insight, less func(x, y insight) bool) {
			r.Counts[name] = len(*l)
			sort.Slice(*l, func(i, j int) bool { return less((*l)[i], (*l)[j]) })
			*l = append([]insight{}, (*l)[:min(len(*l), 50)]...)
		}
		byA := func(x, y insight) bool { return x.A > y.A }
		top("spikes", &r.Spikes, byA)
		top("limits", &r.Limits, func(x, y insight) bool { return x.A/x.B > y.A/y.B })
		top("sleeping", &r.Sleeping, byA)
		top("expiring", &r.Expiring, func(x, y insight) bool { return x.T < y.T })
		top("new", &r.New, byA)
		top("lifetime", &r.Lifetime, byA)
		return r, nil
	})
}

// ---------- one user, one node ----------

type part struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Cc     string  `json:"cc"`
	Bytes  float64 `json:"b"`
	LTE    bool    `json:"lte"`
	Approx bool    `json:"approx"`
}

type userCard struct {
	User   *User   `json:"user"`
	Window window  `json:"window"`
	Bytes  float64 `json:"b"`
	LTE    float64 `json:"lte"`
	Approx bool    `json:"lteApprox"`
	Rank   int     `json:"rank"`
	Of     int     `json:"of"`
	Nodes  []part  `json:"nodes"`
	Hosts  []part  `json:"hosts"`
	Series []point `json:"series"`
	Days   []point `json:"days"`
	Speed  float64 `json:"speed"` // bytes per second right now
}

func (a *App) userCard(id int64, rng string) (*userCard, error) {
	s, err := a.summary(rng)
	if err != nil {
		return nil, err
	}
	d := a.snapshot()
	u := d.users[id]
	if u == nil {
		u = &User{ID: id, Username: d.userName(id), Deleted: true}
	}
	c := &userCard{User: u, Window: s.Window, Of: len(s.Users), Nodes: []part{}, Hosts: []part{}}
	c.Rank = 1 + slices.IndexFunc(s.Users, func(r userRow) bool { return r.ID == id })
	lteOf := map[int64]float64{}
	for n := range d.nodeName {
		lteOf[n] = d.split(id, n).lte
	}
	_, _, now := a.liveRows()
	for _, r := range now {
		if r.user == id {
			c.Speed += r.b
		}
	}
	byNode := map[int64]float64{}
	spans, err := a.spans(s.Window)
	if err != nil {
		return nil, err
	}
	for _, p := range spans {
		err = scan(a.db, p.kind, id%shards, p.from, p.to, func(_ int64, k key, v int64) {
			if u, n := k.split(); u == id {
				byNode[n] += float64(v)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	for _, b := range byNode {
		c.Bytes += b
	}
	c.Nodes, c.Hosts, c.LTE, c.Approx = d.parts(id, byNode)
	if c.Series, err = a.series(s.Window, id, 0, lteOf); err != nil {
		return nil, err
	}
	c.Days, err = a.series(a.window("30d"), id, 0, lteOf)
	return c, err
}

// parts splits the traffic of one user into nodes, hosts and the bypass share.
func (d *Dir) parts(user int64, byNode map[int64]float64) (nodes, list []part, lte float64, approx bool) {
	nodes, list = []part{}, []part{}
	hosts := map[int]*part{}
	for n, b := range byNode {
		sh, ref := d.split(user, n), d.nodeName[n]
		lte += b * sh.lte
		approx = approx || !sh.lteExact
		nodes = append(nodes, part{ID: n, Name: ref.Name, Cc: ref.Cc, Bytes: b, LTE: sh.lte == 1})
		for _, p := range sh.parts {
			h := hosts[p.host]
			if h == nil {
				h = &part{ID: int64(p.host), Name: d.Hosts[p.host].Remark, LTE: d.Hosts[p.host].lte()}
				hosts[p.host] = h
			}
			h.Bytes += b * p.weight
			h.Approx = h.Approx || len(sh.parts) > 1
		}
	}
	for _, h := range hosts {
		if h.Bytes > 0 {
			list = append(list, *h)
		}
	}
	byBytes := func(x, y part) int { return cmp.Compare(y.Bytes, x.Bytes) }
	slices.SortFunc(nodes, byBytes)
	slices.SortFunc(list, byBytes)
	return
}

type nodeCard struct {
	Node   *nodeRow `json:"node"`
	Window window   `json:"window"`
	Users  []part   `json:"users"`
	Hosts  []part   `json:"hosts"`
	Series []point  `json:"series"`
	In     []named  `json:"inbounds"`
	Out    []named  `json:"outbounds"`
}

func (a *App) nodeCard(id int64, rng string) (*nodeCard, error) {
	s, err := a.summary(rng)
	if err != nil {
		return nil, err
	}
	d := a.snapshot()
	c := &nodeCard{Window: s.Window, Users: []part{}, Hosts: []part{}, In: []named{}, Out: []named{}}
	i := slices.IndexFunc(s.Nodes, func(n nodeRow) bool { return n.ID == id })
	if i < 0 {
		return nil, fmt.Errorf("нет такой ноды")
	}
	c.Node = &s.Nodes[i]
	rows, err := a.rows(s.Window, false)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.node == id {
			c.Users = append(c.Users, part{ID: r.user, Name: d.userName(r.user), Bytes: r.b})
		}
	}
	slices.SortFunc(c.Users, func(x, y part) int { return cmp.Compare(y.Bytes, x.Bytes) })
	c.Users = c.Users[:min(len(c.Users), 100)]
	for _, x := range d.cand[id] {
		c.Hosts = append(c.Hosts, part{Name: d.Hosts[x.host].Remark, LTE: d.Hosts[x.host].lte()})
	}
	for _, m := range d.Metrics {
		if m.NodeUUID != c.Node.UUID {
			continue
		}
		for _, x := range m.In {
			c.In = append(c.In, named{Name: x.Tag, Bytes: parseBytes(x.Up) + parseBytes(x.Down)})
		}
		for _, x := range m.Out {
			c.Out = append(c.Out, named{Name: x.Tag, Bytes: parseBytes(x.Up) + parseBytes(x.Down)})
		}
	}
	c.Series, err = a.series(s.Window, 0, id, s.lteOf)
	return c, err
}
