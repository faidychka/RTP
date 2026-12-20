package main

// The collector. Remnawave only keeps traffic per user, node and UTC day, so every 2 minutes we
// read today's totals and store the growth since the previous read. That is what makes
// "speed now", "top for the last hour" and "what time of day do people use it" possible.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	step = 300 // seconds per usage bucket
	// Every node flushes its counters to Remnawave once in 2 minutes, most of them on even minutes.
	// Reading in the same rhythm, half a minute off, catches exactly one flush each time.
	pollEvery    = 120
	pollPhase    = 30
	hourlyDays   = 90        // how long hours are kept per user; days are kept forever
	fineKeepSecs = 26 * 3600 // the 24h range compares itself with the day before
)

const schema = `
CREATE TABLE IF NOT EXISTS kv(k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS nodes(id INTEGER PRIMARY KEY, uuid TEXT UNIQUE NOT NULL, name TEXT NOT NULL, cc TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users(id INTEGER PRIMARY KEY, json TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS packs(kind INTEGER, shard INTEGER, ts INTEGER, data BLOB NOT NULL, PRIMARY KEY(kind,shard,ts));
CREATE TABLE IF NOT EXISTS totals(kind INTEGER, ts INTEGER, node INTEGER, bytes INTEGER NOT NULL, users INTEGER NOT NULL, PRIMARY KEY(kind,ts,node)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS online(ts INTEGER, node INTEGER, n INTEGER NOT NULL, PRIMARY KEY(ts,node)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS days(day INTEGER PRIMARY KEY);`

type App struct {
	db      *sql.DB
	poll    sync.Mutex // one poll at a time
	wmu     sync.Mutex // one writer at a time
	fillMu  sync.Mutex
	mu      sync.RWMutex // guards everything below
	dir     *Dir
	lastErr string
	warn    string
	filled  int // history days already loaded
	gen     int // bumped on every write, keys the result cache
	cache   map[string]any
	dns     map[string][]string
	dnsAt   time.Time
	usersAt time.Time // last full read of the user list, guarded by poll
	speed   speed
	watch   watcher
	sess    tracker    // guarded by poll
	open    []session  // a copy of the open sessions for readers
	jobMu   sync.Mutex // one backup at a time
}

// speed is the growth between the last two polls.
type speed struct {
	from, to int64
	grown    pack
}

func openApp(path string) (*App, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=journal_size_limit(67108864)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	if _, err = db.Exec(schema + sessionSchema); err != nil {
		return nil, err
	}
	a := &App{db: db, cache: map[string]any{}, dns: map[string][]string{}}
	if err := a.loadSpeed(); err != nil {
		return nil, err
	}
	return a, a.loadDir()
}

func (a *App) get(k string) string {
	var v string
	a.db.QueryRow("SELECT v FROM kv WHERE k=?", k).Scan(&v)
	return v
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func set(x execer, k, v string) error {
	_, err := x.Exec("INSERT INTO kv VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v", k, v)
	return err
}

func (a *App) getInt(k string) int64 { n, _ := strconv.ParseInt(a.get(k), 10, 64); return n }

func (a *App) remote() Remote {
	return Remote{a.get("rw_url"), a.get("rw_token"), a.get("rw_header")}
}

// tx runs f in a write transaction and invalidates cached results.
func (a *App) tx(f func(*sql.Tx) error) error {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	if err = f(tx); err != nil {
		tx.Rollback()
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.mu.Lock()
	a.gen++
	a.cache = map[string]any{}
	a.mu.Unlock()
	return nil
}

func (a *App) run(ctx context.Context) {
	for {
		a.pollNow(ctx, time.Now())
		next := time.Now().Add(-pollPhase * time.Second).Truncate(pollEvery * time.Second).Add((pollEvery + pollPhase) * time.Second)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
	}
}

func (a *App) pollNow(ctx context.Context, now time.Time) error {
	a.poll.Lock()
	defer a.poll.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err := a.pollOnce(ctx, now)
	a.mu.Lock()
	a.lastErr = ""
	if err != nil {
		a.lastErr = err.Error()
	}
	a.mu.Unlock()
	if err != nil {
		if err != errNotConfigured {
			log.Print("poll: ", err)
		}
		return err
	}
	go func() {
		a.backfill()
		a.nightly()
		a.summary("24h") // warm the cache for the first visitor
	}()
	return nil
}

func (a *App) pollOnce(ctx context.Context, now time.Time) error {
	r := a.remote()
	nodes, err := call[[]Node](ctx, r, "GET", "/api/nodes", nil)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		return fmt.Errorf("в панели нет ни одной ноды")
	}
	hosts, err := call[[]Host](ctx, r, "GET", "/api/hosts", nil)
	if err != nil {
		return err
	}
	// These two only sharpen the host split, so a missing scope is a warning and not a failure.
	var warns []string
	squads, err := call[struct {
		S []Squad `json:"internalSquads"`
	}](ctx, r, "GET", "/api/internal-squads", nil)
	if err != nil {
		warns = append(warns, err.Error())
	}
	metrics, err := call[struct {
		N []Metric `json:"nodes"`
	}](ctx, r, "GET", "/api/system/nodes/metrics", nil)
	if err != nil {
		warns = append(warns, err.Error())
	}
	a.resolveHosts(ctx, hosts, nodes)

	uuids := make([]string, len(nodes))
	online := 0
	for i, n := range nodes {
		uuids[i] = n.UUID
		online += n.UsersOnline
	}
	last, t := a.getInt("last_poll"), now.Unix()
	today := t / 86400
	days := []int64{today}
	if last > 0 && last < today*86400+900 { // late flushes of yesterday land right after midnight
		days = []int64{today - 1, today}
	}
	got := map[int64]nodeUsage{}
	for _, d := range days {
		if got[d], err = r.usage(ctx, d, uuids); err != nil {
			return err
		}
	}

	var users []*User // a long list that changes slowly: every third poll is enough
	fresh := time.Since(a.usersAt) > 5*time.Minute
	if fresh {
		if users, err = r.users(ctx); err != nil {
			return err
		}
	}

	grown := pack{}
	// A short gap (a restart) catches the flushes of some nodes only, a long one says nothing about now.
	measured := last > 0 && t-last > pollEvery-15 && t-last <= 900
	err = a.tx(func(tx *sql.Tx) error {
		ids := map[string]int64{}
		for _, n := range nodes {
			var id int64
			if err := tx.QueryRow("INSERT INTO nodes(uuid,name,cc) VALUES(?,?,?) ON CONFLICT(uuid) DO UPDATE SET name=excluded.name,cc=excluded.cc RETURNING id", n.UUID, n.Name, n.Country).Scan(&id); err != nil {
				return err
			}
			ids[n.UUID] = id
			if _, err := tx.Exec("INSERT OR REPLACE INTO online VALUES(?,?,?)", t/step*step, id, n.UsersOnline); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO online VALUES(?,0,?)", t/step*step, online); err != nil {
			return err
		}
		up, err := tx.Prepare("INSERT INTO users VALUES(?,?) ON CONFLICT(id) DO UPDATE SET json=excluded.json WHERE json<>excluded.json")
		if err != nil {
			return err
		}
		defer up.Close()
		here := map[int64]bool{}
		for _, u := range users {
			here[u.ID] = true
			b, _ := json.Marshal(u)
			if _, err := up.Exec(u.ID, string(b)); err != nil {
				return err
			}
		}
		for id, u := range a.snapshot().users {
			if fresh && !here[id] && !u.Deleted {
				if _, err := tx.Exec("UPDATE users SET json=json_set(json,'$.deleted',json('true')) WHERE id=?", id); err != nil {
					return err
				}
			}
		}
		for _, d := range days {
			g, err := storeDay(tx, d, got[d], ids, last, t)
			if err != nil {
				return err
			}
			for k, v := range g {
				grown[k] += v
			}
		}
		j, _ := json.Marshal(Dir{Nodes: nodes, Hosts: hosts, Squads: squads.S, Metrics: metrics.N})
		if err := set(tx, "dir", string(j)); err != nil {
			return err
		}
		if a.get("first_poll") == "" {
			set(tx, "first_poll", strconv.FormatInt(t, 10))
		}
		if measured {
			if err := a.saveSpeed(tx, speed{last, t, grown}); err != nil {
				return err
			}
		}
		set(tx, "data_to", strconv.FormatInt(t/step*step, 10))
		return set(tx, "last_poll", strconv.FormatInt(t, 10))
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.warn = strings.Join(warns, "; ")
	if measured {
		a.speed = speed{last, t, grown}
	}
	a.mu.Unlock()
	if fresh {
		a.usersAt = time.Now()
	}
	if last > 0 {
		if err := a.track(last, t, grown); err != nil {
			log.Print("sessions: ", err)
		}
	}
	if t/3600 != last/3600 {
		a.compact(t)
	}
	return a.loadDir()
}

type slot struct{ ts, secs int64 }

// buckets lists the 5-minute slots under the interval [lo, hi) and how much of it each one covers.
func buckets(lo, hi int64) []slot {
	var out []slot
	for b := lo / step * step; b < hi; b += step {
		out = append(out, slot{b, min(hi, b+step) - max(lo, b)})
	}
	return out
}

// storeDay saves absolute totals of a day. When the previous poll is recent enough, the growth
// since then is returned and also goes to the 5-minute and hourly packs, spread evenly over the gap.
func storeDay(tx *sql.Tx, day int64, u nodeUsage, ids map[string]int64, last, now int64) (pack, error) {
	all, err := loadPack(tx, kDay, day*86400)
	if err != nil {
		return nil, err
	}
	grown := pack{}
	for _, n := range u.Nodes {
		nid, ok := ids[n.UUID]
		if !ok {
			continue
		}
		for _, x := range n.Users {
			k, total := mkKey(x.ID, nid), int64(x.Total)
			if total <= 0 || total == all[k] {
				continue
			}
			if total > all[k] {
				grown[k] = total - all[k]
			}
			all[k] = total
		}
	}
	if err := savePack(tx, kDay, day*86400, all); err != nil {
		return nil, err
	}
	if last <= 0 || now-last > 86400 || len(grown) == 0 {
		return nil, nil
	}
	lo, hi := max(last, day*86400), min(now, (day+1)*86400)
	if lo >= hi { // a late flush of a day that was already over
		lo, hi = (day+1)*86400-step, (day+1)*86400
	}
	hours, past := map[int64]pack{}, int64(0)
	for _, s := range buckets(lo, hi) {
		part, h := pack{}, s.ts/3600*3600
		if hours[h] == nil {
			hours[h] = pack{}
		}
		for k, d := range grown {
			if v := d*(past+s.secs)/(hi-lo) - d*past/(hi-lo); v > 0 {
				part[k] = v
				hours[h][k] += v
			}
		}
		past += s.secs
		if err := addPack(tx, kSlot, s.ts, part); err != nil {
			return nil, err
		}
	}
	for h, p := range hours {
		if err := addPack(tx, kHour, h, p); err != nil {
			return nil, err
		}
	}
	return grown, nil
}

// compact drops what is past retention.
func (a *App) compact(now int64) {
	err := a.tx(func(tx *sql.Tx) error {
		for kind, keep := range map[int]int64{kSlot: fineKeepSecs, kHour: hourlyDays * 86400} {
			if _, err := tx.Exec("DELETE FROM packs WHERE kind=? AND ts<?", kind, now-keep); err != nil {
				return err
			}
		}
		// Hourly totals per node stay: they are small and feed the time-of-day page.
		if _, err := tx.Exec("DELETE FROM totals WHERE kind=? AND ts<?", kSlot, now-fineKeepSecs); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM online WHERE ts<? AND node>0", now-hourlyDays*86400)
		return err
	})
	if err != nil {
		log.Print("compact: ", err)
	}
}

// began is the first UTC day worth asking for: when this Remnawave was installed.
func (a *App) began() int64 {
	if d := a.getInt("began"); d > 0 {
		return d
	}
	return time.Now().Unix()/86400 - hourlyDays
}

var historyPause = time.Second

func (a *App) findBegan() {
	if a.get("began") != "" {
		return
	}
	first := time.Now()
	v, err := call[struct{ InitDate *time.Time }](context.Background(), a.remote(), "GET", "/api/system/stats/recap", nil)
	if err == nil && v.InitDate != nil && v.InitDate.Before(first) {
		first = *v.InitDate
	}
	for _, u := range a.snapshot().users { // also covers a token without rights to the line above
		if u.CreatedAt != nil && u.CreatedAt.Before(first) {
			first = *u.CreatedAt
		}
	}
	today := time.Now().Unix() / 86400
	set(a.db, "began", strconv.FormatInt(min(max(first.Unix()/86400, today-5*365), today-1), 10))
}

// backfill loads finished days that were never read in full: all of them on the first run, and
// whatever was missed while the collector was down later on.
func (a *App) backfill() {
	if !a.fillMu.TryLock() {
		return
	}
	defer a.fillMu.Unlock()
	a.findBegan()
	defer func() {
		if err := a.buildBlocks(); err != nil {
			log.Print("blocks: ", err)
		}
	}()
	r, now := a.remote(), time.Now().Unix()
	ids, uuids := map[string]int64{}, []string{}
	rows, err := a.db.Query("SELECT id,uuid FROM nodes")
	if err != nil {
		return
	}
	a.mu.RLock()
	live := map[string]bool{}
	for _, n := range a.dir.Nodes {
		live[n.UUID] = true
	}
	a.mu.RUnlock()
	for rows.Next() {
		var id int64
		var u string
		rows.Scan(&id, &u)
		ids[u] = id
		if live[u] {
			uuids = append(uuids, u)
		}
	}
	rows.Close()
	yesterday := (now-1800)/86400 - 1
	for d, began := yesterday, a.began(); d >= began; d-- {
		var n int
		a.db.QueryRow("SELECT COUNT(*) FROM days WHERE day=?", d).Scan(&n)
		if n == 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			u, err := r.usage(ctx, d, uuids)
			cancel()
			if err == nil {
				err = a.tx(func(tx *sql.Tx) error {
					if _, err := storeDay(tx, d, u, ids, 0, 0); err != nil {
						return err
					}
					_, err := tx.Exec("INSERT OR IGNORE INTO days VALUES(?)", d)
					return err
				})
			}
			if err != nil {
				log.Print("history: ", err) // the next poll retries from the same day
				return
			}
			time.Sleep(historyPause) // be gentle with the panel's database
		}
		a.mu.Lock()
		a.filled = int(yesterday - d + 1)
		a.mu.Unlock()
	}
}

// resolveHosts finds which nodes a host points to by comparing IP addresses. The result is
// cached for an hour; hosts behind a relay or CDN simply match nothing.
func (a *App) resolveHosts(ctx context.Context, hosts []Host, nodes []Node) {
	if time.Since(a.dnsAt) > time.Hour {
		a.dns, a.dnsAt = map[string][]string{}, time.Now()
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	lookup := func(name string) {
		mu.Lock()
		_, ok := a.dns[name]
		mu.Unlock()
		if ok || name == "" || strings.Contains(name, "*") {
			return
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			ips, _ := net.DefaultResolver.LookupHost(c, name)
			mu.Lock()
			a.dns[name] = ips
			mu.Unlock()
		})
	}
	names := func(h Host) []string {
		return strings.FieldsFunc(h.Address, func(r rune) bool { return r == ',' || r == ' ' })
	}
	for _, n := range nodes {
		lookup(n.Address)
	}
	for _, h := range hosts {
		for _, s := range names(h) {
			lookup(s)
		}
	}
	wg.Wait()
	owner := map[string][]string{}
	for _, n := range nodes {
		seen := map[string]bool{}
		for _, ip := range a.dns[n.Address] {
			seen[ip] = true
		}
		for _, ip := range n.IPs {
			seen[ip.IP] = true
		}
		for ip := range seen {
			owner[ip] = append(owner[ip], n.UUID)
		}
	}
	for i := range hosts {
		for _, s := range names(hosts[i]) {
			for _, ip := range a.dns[s] {
				hosts[i].OnNodes = append(hosts[i].OnNodes, owner[ip]...)
			}
		}
	}
}
