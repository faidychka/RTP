package main

// Sessions. Remnawave does not report them, so a session here is a stretch of time in which a user
// keeps moving traffic, with pauses of at most 10 minutes. It is followed poll by poll.

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

const (
	sessGap    = 600      // a longer pause ends the session
	sessIdle   = 64 << 10 // less than this in 2 minutes is background noise, not use
	sessLong   = 3600     // finished sessions are kept when they lasted this long
	sessBig    = 1 << 30  // or moved this much
	steadyMin  = 1e6 / 8  // a steady speed below 1 Mbit/s is not interesting
	steadyBand = .3       // steady: within 30% of the average of the stretch
	sessKeep   = 90 * 86400
)

var errNoSession = errors.New("такой сессии нет, возможно она старше 90 дней")

const sessionSchema = `
CREATE TABLE IF NOT EXISTS sessions(user INTEGER, start INTEGER, end INTEGER NOT NULL, bytes INTEGER NOT NULL, peak REAL NOT NULL, node INTEGER NOT NULL, steady_secs INTEGER NOT NULL, steady_rate REAL NOT NULL, PRIMARY KEY(user,start)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS sessions_end ON sessions(end);`

type session struct {
	User       int64   `json:"id"`
	Start      int64   `json:"start"`
	End        int64   `json:"end"`
	Bytes      int64   `json:"b"`
	Peak       float64 `json:"peak"` // bytes per second
	Node       int64   `json:"node"`
	SteadySecs int64   `json:"steadySecs"` // the longest stretch at one speed
	SteadyRate float64 `json:"steadyRate"`

	NodeBytes int64 `json:"nb,omitempty"`
	RunSecs   int64 `json:"rs,omitempty"`
	RunBytes  int64 `json:"rb,omitempty"`
}

// tracker follows open sessions. It is only touched under App.poll; readers use copies.
type tracker struct {
	At    int64
	Open  map[int64]*session
	Carry pack // growth of a poll that came too early to measure a speed
}

// step feeds the growth over (from, to] and returns the sessions that ended.
func (t *tracker) step(from, to int64, grown pack) (done []session) {
	type use struct{ bytes, node, top int64 }
	users := map[int64]*use{}
	for k, b := range grown {
		u, n := k.split()
		x := users[u]
		if x == nil {
			x = &use{}
			users[u] = x
		}
		x.bytes += b
		if b > x.top {
			x.top, x.node = b, n
		}
	}
	secs := max(to-from, 1)
	for u, x := range users {
		if x.bytes*flushSecs < sessIdle*secs {
			continue
		}
		s := t.Open[u]
		if s != nil && from-s.End > sessGap {
			done = append(done, *s)
			s = nil
		}
		if s == nil {
			s = &session{User: u, Start: from, End: from, Node: x.node}
			t.Open[u] = s
		}
		if from > s.End { // a pause breaks the steady stretch
			s.RunSecs, s.RunBytes = 0, 0
		}
		rate := float64(x.bytes) / float64(secs)
		s.End, s.Bytes, s.Peak = to, s.Bytes+x.bytes, max(s.Peak, rate)
		if x.node == s.Node {
			s.NodeBytes += x.top
		} else if s.NodeBytes -= x.top; s.NodeBytes < 0 {
			s.Node, s.NodeBytes = x.node, x.top
		}
		if s.RunSecs > 0 {
			if avg := float64(s.RunBytes) / float64(s.RunSecs); rate < avg*(1-steadyBand) || rate > avg*(1+steadyBand) {
				s.RunSecs, s.RunBytes = 0, 0
			}
		}
		s.RunSecs += secs
		s.RunBytes += x.bytes
		if avg := float64(s.RunBytes) / float64(s.RunSecs); avg >= steadyMin && s.RunSecs >= s.SteadySecs {
			s.SteadySecs, s.SteadyRate = s.RunSecs, avg
		}
	}
	for u, s := range t.Open {
		if to-s.End > sessGap {
			done = append(done, *s)
			delete(t.Open, u)
		}
	}
	t.At = to
	return done
}

// track is called after every poll with the growth since the previous one.
func (a *App) track(last, now int64, grown pack) error {
	if a.sess.Open == nil {
		if err := a.loadSessions(last); err != nil {
			return err
		}
	}
	t := &a.sess
	from := last
	if len(t.Carry) > 0 {
		for k, b := range t.Carry {
			grown[k] += b
		}
		from = min(t.At, last)
	}
	if now-from <= pollEvery-15 {
		t.Carry, t.At = grown, from
		return nil
	}
	t.Carry = nil
	if now-from > sessGap+300 { // the collector was down: nobody knows what happened meanwhile
		grown = nil
	}
	return a.saveSessions(t.step(from, now, grown))
}

// loadSessions continues after a restart. On the very first run it goes through the 5-minute
// growth that is already there, so the page does not start empty.
func (a *App) loadSessions(last int64) error {
	a.sess = tracker{Open: map[int64]*session{}}
	if s := a.get("sessions"); s != "" {
		return json.Unmarshal([]byte(s), &a.sess)
	}
	var slots []int64
	err := a.each("SELECT ts FROM totals WHERE kind=? AND node=0 AND ts<=? ORDER BY ts", []any{kSlot, last - step}, func(scan func(...any) error) error {
		var ts int64
		err := scan(&ts)
		slots = append(slots, ts)
		return err
	})
	if err != nil {
		return err
	}
	for _, ts := range slots {
		p, err := loadPack(a.db, kSlot, ts)
		if err != nil {
			return err
		}
		if err := a.saveSessions(a.sess.step(ts, ts+step, p)); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) saveSessions(done []session) error {
	open, err := json.Marshal(a.sess)
	if err != nil {
		return err
	}
	list := make([]session, 0, len(a.sess.Open))
	for _, s := range a.sess.Open {
		list = append(list, *s)
	}
	err = a.tx(func(tx *sql.Tx) error {
		for _, s := range done {
			if s.End-s.Start < sessLong && s.Bytes < sessBig {
				continue
			}
			if _, err := tx.Exec("INSERT OR REPLACE INTO sessions VALUES(?,?,?,?,?,?,?,?)", s.User, s.Start, s.End, s.Bytes, s.Peak, s.Node, s.SteadySecs, s.SteadyRate); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM sessions WHERE end<?", a.sess.At-sessKeep); err != nil {
			return err
		}
		return set(tx, "sessions", string(open))
	})
	if err == nil {
		a.mu.Lock()
		a.open = list
		a.mu.Unlock()
	}
	return err
}

type sessionRow struct {
	session
	Name     string  `json:"name"`
	Tag      string  `json:"tag"`
	Status   string  `json:"status"`
	NodeName string  `json:"nodeName"`
	Live     bool    `json:"live"`
	Avg      float64 `json:"avg"`   // bytes per second
	Count    int     `json:"count"` // sessions of this user in the period
}

type sessionTop struct {
	Window window       `json:"window"`
	Rows   []sessionRow `json:"rows"`
	Users  int          `json:"users"`
	Open   int          `json:"open"`
	Longer [3]int       `json:"longer"` // users with a session over 3, 6 and 12 hours
}

// sessionRow describes a session; it is live when it was still going at the last poll.
func (d *Dir) sessionRow(s session, lastPoll int64) sessionRow {
	s.NodeBytes, s.RunSecs, s.RunBytes = 0, 0, 0
	r := sessionRow{session: s, Name: d.userName(s.User), NodeName: d.nodeName[s.Node].Name, Live: s.End >= lastPoll-sessGap}
	r.Avg = float64(s.Bytes) / float64(max(s.End-s.Start, 1))
	if u := d.users[s.User]; u != nil {
		r.Tag, r.Status = u.Tag, u.Status
		if u.Deleted {
			r.Status = "DELETED"
		}
	}
	return r
}

// sessionsBetween lists sessions that touch the window; user 0 means everybody.
func (a *App) sessionsBetween(from, to, user int64) ([]session, error) {
	q, args := "SELECT user,start,end,bytes,peak,node,steady_secs,steady_rate FROM sessions WHERE end>? AND start<?", []any{from, to}
	if user != 0 {
		q, args = q+" AND user=?", append(args, user)
	}
	var out []session
	err := a.each(q, args, func(scan func(...any) error) error {
		var s session
		err := scan(&s.User, &s.Start, &s.End, &s.Bytes, &s.Peak, &s.Node, &s.SteadySecs, &s.SteadyRate)
		out = append(out, s)
		return err
	})
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, s := range a.open {
		if (user == 0 || s.User == user) && s.End > from && s.Start < to {
			out = append(out, s)
		}
	}
	return out, err
}

func longer(x, y session) int {
	return cmp.Or(cmp.Compare(y.End-y.Start, x.End-x.Start), cmp.Compare(y.Bytes, x.Bytes), cmp.Compare(x.User, y.User))
}

func bigger(x, y session) int {
	return cmp.Or(cmp.Compare(y.Bytes, x.Bytes), cmp.Compare(x.User, y.User))
}

// topSessions gives the best session of every user, by length or by traffic.
func (a *App) topSessions(rng, by string) (*sessionTop, error) {
	return cached(a, "sess/"+by+"/"+rng, func() (*sessionTop, error) {
		w := a.window(rng)
		w.To = max(w.To, a.getInt("last_poll"))
		return a.topSessionsIn(w, by)
	})
}

func (a *App) topSessionsIn(w window, by string) (*sessionTop, error) {
	list, err := a.sessionsBetween(w.From, w.To, 0)
	if err != nil {
		return nil, err
	}
	order := longer
	if by == "cost" {
		order = bigger
	}
	slices.SortFunc(list, order)
	d, lastPoll := a.snapshot(), a.getInt("last_poll")
	t := &sessionTop{Window: w, Rows: []sessionRow{}}
	at, longest := map[int64]int{}, map[int64]int64{}
	for _, s := range list {
		longest[s.User] = max(longest[s.User], s.End-s.Start)
		if i, ok := at[s.User]; ok {
			if i < len(t.Rows) {
				t.Rows[i].Count++
			}
			continue
		}
		at[s.User] = len(at)
		if len(t.Rows) < 500 {
			r := d.sessionRow(s, lastPoll)
			r.Count = 1
			t.Rows = append(t.Rows, r)
		}
	}
	for _, v := range longest {
		for i, h := range []int64{3, 6, 12} {
			if v >= h*3600 {
				t.Longer[i]++
			}
		}
	}
	t.Users = len(at)
	a.mu.RLock()
	t.Open = len(a.open)
	a.mu.RUnlock()
	return t, nil
}

type sessionCard struct {
	Session sessionRow   `json:"session"`
	Step    int64        `json:"step"`
	Series  []point      `json:"series"`
	Nodes   []part       `json:"nodes"`
	Hosts   []part       `json:"hosts"`
	LTE     float64      `json:"lte"`
	Approx  bool         `json:"lteApprox"`
	Others  []sessionRow `json:"others"`
}

// sessionCard shows the speed inside one session: by 5 minutes while that detail is still kept
// (about a day), by hours afterwards.
func (a *App) sessionCard(user, start int64) (*sessionCard, error) {
	list, err := a.sessionsBetween(0, 1<<40, user)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(s session) bool { return s.Start == start })
	if i < 0 {
		return nil, errNoSession
	}
	d, s, lastPoll := a.snapshot(), list[i], a.getInt("last_poll")
	c := &sessionCard{Session: d.sessionRow(s, lastPoll), Others: []sessionRow{}}
	slices.SortFunc(list, func(x, y session) int { return cmp.Compare(y.Start, x.Start) })
	for _, x := range list[:min(len(list), 15)] {
		if x.Start != start {
			c.Others = append(c.Others, d.sessionRow(x, lastPoll))
		}
	}
	kind, w := kSlot, window{From: s.Start / step * step, To: (s.End + step - 1) / step * step, Step: step}
	if s.Start < time.Now().Unix()-fineKeepSecs+3600 {
		kind, w = kHour, window{From: s.Start / 3600 * 3600, To: (s.End + 3599) / 3600 * 3600, Step: 3600}
	}
	c.Step = w.Step
	lteOf := map[int64]float64{}
	for n := range d.nodeName {
		lteOf[n] = d.split(user, n).lte
	}
	if c.Series, err = a.series(w, user, 0, lteOf); err != nil {
		return nil, err
	}
	byNode, total := map[int64]float64{}, 0.0
	err = scan(a.db, kind, user%shards, w.From, w.To, func(_ int64, k key, v int64) {
		if u, n := k.split(); u == user {
			byNode[n] += float64(v)
			total += float64(v)
		}
	})
	for n := range byNode { // the edges may hold a little traffic from outside the session
		byNode[n] *= float64(s.Bytes) / total
	}
	c.Nodes, c.Hosts, c.LTE, c.Approx = d.parts(user, byNode)
	return c, err
}
