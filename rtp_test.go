package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fake is a tiny Remnawave: usage(day, node, user) decides the totals it reports.
type fake struct {
	nodes, hosts, squads, users, metrics any
	nUsers                               int
	usage                                func(day int64, node string, user int) float64
	extra                                map[string]any
	live                                 func() // moves the demo
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer T" {
		w.WriteHeader(401)
		return
	}
	var out any
	switch p := r.URL.Path; p {
	case "/api/nodes":
		out = f.nodes
		if f.live != nil {
			f.live()
		}
	case "/api/hosts":
		out = f.hosts
	case "/api/internal-squads":
		out = map[string]any{"internalSquads": f.squads}
	case "/api/system/nodes/metrics":
		out = map[string]any{"nodes": f.metrics}
	case "/api/users/stream":
		out = map[string]any{"users": f.users, "hasMore": false, "nextCursor": nil}
	case "/api/bandwidth-stats/nodes/usage":
		var in struct{ NodesUuids []string }
		json.NewDecoder(r.Body).Decode(&in)
		t, _ := time.Parse(time.DateOnly, r.FormValue("start"))
		list := []any{}
		for _, n := range in.NodesUuids {
			us := []any{}
			for u := 1; u <= f.nUsers; u++ {
				if b := f.usage(t.Unix()/86400, n, u); b >= 1 {
					us = append(us, map[string]any{"id": u, "totalBytes": math.Floor(b)})
				}
			}
			list = append(list, map[string]any{"uuid": n, "users": us})
		}
		out = map[string]any{"nodes": list}
	default:
		for k, v := range f.extra {
			if p == k || strings.HasSuffix(k, "/") && strings.HasPrefix(p, k) {
				out = v
			}
		}
		if out == nil {
			w.WriteHeader(404)
			return
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"response": out})
}

type m = map[string]any

func fnode(uuid string, inbounds ...string) m {
	in := []m{}
	for _, i := range inbounds {
		in = append(in, m{"uuid": i, "tag": i})
	}
	return m{"uuid": uuid, "name": uuid, "countryCode": "DE", "isConnected": true, "usersOnline": 3, "configProfile": m{"activeInbounds": in}}
}

func fhost(name, inbound string, tags ...string) m {
	return m{"uuid": name, "remark": name, "tags": tags, "inbound": m{"configProfileInboundUuid": inbound}}
}

func start(t *testing.T, f *fake, dir string) *App {
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	a, err := openApp(filepath.Join(dir, "rtp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.fillMu.Lock(); a.db.Close() })
	set(a.db, "rw_url", srv.URL)
	set(a.db, "rw_token", "T")
	return a
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// sum adds up stored growth of a kind over [from, to); node 0 means all.
func (a *App) sum(t *testing.T, kind int, from, to, node int64) (v float64) {
	t.Helper()
	for s := range int64(shards) {
		err := scan(a.db, kind, s, from, to, func(_ int64, k key, b int64) {
			if _, n := k.split(); b < 0 {
				t.Error("negative growth")
			} else if node == 0 || n == node {
				v += float64(b)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return
}

func TestCollectorAndSplit(t *testing.T) {
	// n1 carries a normal and a bypass inbound (3:1 by load), n2 a single normal one.
	total := map[string]float64{}
	f := &fake{nUsers: 2,
		nodes:   []m{fnode("n1", "a", "b"), fnode("n2", "c")},
		hosts:   []m{fhost("main", "a"), fhost("bypass", "b", "lte-ru"), fhost("second", "c")},
		squads:  []m{{"uuid": "full", "inbounds": []m{{"uuid": "a"}, {"uuid": "b"}, {"uuid": "c"}}}, {"uuid": "lteonly", "inbounds": []m{{"uuid": "b"}}}},
		metrics: []m{{"nodeUuid": "n1", "inboundsStats": []m{{"tag": "a", "upload": "1 GiB", "download": "2 GiB"}, {"tag": "b", "upload": "0", "download": "1073741824"}}}},
		users: []m{
			{"id": 1, "username": "ann", "status": "ACTIVE", "vlessUuid": "SECRET", "activeInternalSquads": []m{{"uuid": "full", "name": "Full"}}},
			{"id": 2, "username": "bob", "status": "ACTIVE", "activeInternalSquads": []m{{"uuid": "lteonly", "name": "L"}}}},
		usage: func(day int64, n string, u int) float64 { return total[fmt.Sprint(day, n, u)] },
	}
	a := start(t, f, t.TempDir())
	a.fillMu.Lock() // no history in this test
	day := time.Now().Unix()/86400 - 2
	at := func(d int64, hhmm int64) time.Time { return time.Unix(d*86400+(hhmm/100*60+hhmm%100)*60, 0) }
	put := func(d int64, n string, u int, b float64) { total[fmt.Sprint(d, n, u)] = b }
	poll := func(tm time.Time) {
		t.Helper()
		if err := a.pollNow(context.Background(), tm); err != nil {
			t.Fatal(err)
		}
	}

	put(day, "n1", 1, 1e6)
	poll(at(day, 2300))
	near(t, "the first poll is only a baseline", a.sum(t, kSlot, 0, 1<<40, 0), 0)

	put(day, "n1", 1, 1e6+4000)
	put(day, "n1", 2, 500)
	put(day, "n2", 1, 1000)
	poll(at(day, 2305))
	near(t, "growth lands in one slot", a.sum(t, kSlot, at(day, 2300).Unix()/300*300, at(day, 2305).Unix()/300*300, 0), 5500)

	s, err := a.summary("1h")
	if err != nil {
		t.Fatal(err)
	}
	near(t, "total", s.Total, 5500)
	near(t, "bypass: a quarter of ann on n1 plus all of bob", s.LTE, 1500)
	if s.LTEExact || !s.Users[0].LTEApprox || s.Users[1].LTEApprox {
		t.Error("ann is an estimate, bob is exact")
	}
	for _, h := range s.Hosts {
		near(t, h.Remark, h.Bytes, map[string]float64{"main": 3000, "bypass": 1500, "second": 1000}[h.Remark])
	}
	sum := 0.0
	for _, p := range s.Series {
		sum += p.Bytes
	}
	near(t, "series adds up", sum, s.Total)
	now, err := a.summary(live)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "speed over the last 5 minutes", now.Total*300, 5500)
	near(t, "speed of ann", now.Users[0].Bytes*300, 5000)
	a.speed = speed{} // as after a restart
	if err := a.loadSpeed(); err != nil || a.speed.to-a.speed.from != 300 || len(a.speed.grown) != 3 {
		t.Error("the speed survives a restart", a.speed, err)
	}
	day24, err := a.summary("24h")
	if err != nil {
		t.Fatal(err)
	}
	sum = 0
	for _, p := range day24.Series {
		sum += p.Bytes
	}
	near(t, "hourly series adds up", sum, day24.Total)
	if last := day24.Series[len(day24.Series)-1]; last.Users != 2 {
		t.Error("two users in the last hour, got", last.Users)
	}

	// A gap over midnight: yesterday's tail and the new day both count and are spread out.
	put(day, "n2", 1, 1000+600)
	put(day+1, "n2", 1, 1200)
	poll(at(day+1, 10))
	near(t, "tail of yesterday", a.sum(t, kSlot, day*86400+23*3600+300, (day+1)*86400, 2), 600)
	near(t, "new day", a.sum(t, kSlot, (day+1)*86400, 1<<40, 0), 1200)

	// Counters that went backwards must not produce negative traffic.
	put(day+1, "n2", 1, 100)
	poll(at(day+1, 15))
	before := a.sum(t, kSlot, 0, 1<<40, 0)
	near(t, "hours hold the same traffic", a.sum(t, kHour, 0, 1<<40, 0), before)
	a.compact(at(day+4, 0).Unix())
	near(t, "old slots are gone", a.sum(t, kSlot, 0, 1<<40, 0), 0)
	near(t, "hours stay", a.sum(t, kHour, 0, 1<<40, 0), before)

	var secret int
	a.db.QueryRow("SELECT COUNT(*) FROM users WHERE json LIKE '%SECRET%'").Scan(&secret)
	if secret != 0 {
		t.Error("user secrets were stored")
	}
	var hours float64
	a.db.QueryRow("SELECT SUM(bytes) FROM totals WHERE kind=1 AND node=0").Scan(&hours)
	near(t, "hourly totals match", hours, before)
	p, err := a.patterns(7, 0, 0, time.UTC)
	if err != nil || p.Hours == 0 {
		t.Error("patterns", p, err)
	}
	a.fillMu.Unlock()
}

func TestHistory(t *testing.T) {
	historyPause = 0
	f := &fake{nUsers: 1, nodes: []m{fnode("n1", "a")}, hosts: []m{fhost("main", "a")}, squads: []m{}, metrics: []m{},
		users: []m{{"id": 1, "username": "ann"}},
		usage: func(int64, string, int) float64 { return 100 },
		extra: m{"/api/system/stats/recap": m{"initDate": time.Now().Add(-100 * 24 * time.Hour)}}}
	a := start(t, f, t.TempDir())
	a.fillMu.Lock()
	if err := a.pollNow(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	a.fillMu.Unlock()
	a.backfill()
	for rng, days := range map[string]float64{"30d": 30, "90d": 90, "365d": 101, "all": 101} {
		s, err := a.summary(rng)
		if err != nil {
			t.Fatal(err)
		}
		if !s.Window.Daily || s.Total < days*100-100 || s.Total > days*100 { // just after midnight yesterday may still be pending
			t.Errorf("%s = %v", rng, s.Total)
		}
		sum := 0.0
		for _, p := range s.Series {
			sum += p.Bytes
		}
		near(t, rng+" chart adds up", sum, s.Total)
		near(t, rng+" bypass", s.LTE, 0)
		u, err := a.userCard(1, rng)
		if err != nil {
			t.Fatal(err)
		}
		near(t, rng+" user card", u.Bytes, s.Total)
		if (s.Prev > 0) != (days == 30) {
			t.Errorf("%s: compare only with a full period before, got %v", rng, s.Prev)
		}
	}
	var blocks int
	a.db.QueryRow("SELECT COUNT(*) FROM totals WHERE kind=? AND node=0", kBlock).Scan(&blocks)
	if blocks < 2 {
		t.Error("finished 30-day blocks", blocks)
	}
}

func TestParseBytes(t *testing.T) {
	for in, want := range map[string]float64{"123": 123, "1.5 GiB": 1.5 * (1 << 30), "2 MB": 2e6, "10 B": 10, "": 0, "1,024": 1024} {
		near(t, in, parseBytes(in), want)
	}
}

func TestAuth(t *testing.T) {
	a := start(t, &fake{}, t.TempDir())
	h := a.routes()
	do := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != "" {
			r.Header.Set("Cookie", "rtp="+cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	exp := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	if do("POST", "/api/login", `{"Password":""}`, "").Code != 401 || do("GET", "/api/status", "", a.sign(exp)).Code != 401 {
		t.Error("without a password set nobody gets in")
	}
	set(a.db, "pass", hash("token"))
	if do("POST", "/api/login", `{"Password":"nope"}`, "").Code != 401 {
		t.Error("wrong password")
	}
	w := do("POST", "/api/login", `{"Password":"token"}`, "")
	if w.Code != 204 {
		t.Fatal("login", w.Code)
	}
	c := w.Result().Cookies()[0].Value
	if do("GET", "/api/status", "", c).Code != 200 {
		t.Error("the session works")
	}
	for _, bad := range []string{"", exp, exp + ".00", "1" + c} {
		for _, p := range []string{"/api/status", "/api/summary", "/api/system", "/api/users/1"} {
			if do("GET", p, "", bad).Code != 401 {
				t.Error("forged session", bad, p)
			}
		}
	}
	if do("POST", "/api/settings", `{}`, "").Code != 401 {
		t.Error("settings need a session")
	}
	if w := do("POST", "/api/settings", `{"URL":"https://evil.example"}`, c); w.Code != 400 {
		t.Error("the saved token must not go to a new address", w.Code)
	}
	set(a.db, "pass", hash("other"))
	if do("GET", "/api/status", "", c).Code != 401 {
		t.Error("a new password ends old sessions")
	}
}

// TestDemo serves the panel with made-up data: DEMO=1 go test -run TestDemo -timeout 0
// Login token: demo.
func TestDemo(t *testing.T) {
	if os.Getenv("DEMO") == "" {
		t.Skip("set DEMO=1")
	}
	dataDir = t.TempDir()
	gb := float64(1 << 30)
	names := []string{"alex", "nord_wind", "mira", "kot", "stepan_v", "lisa", "sonya", "dimon", "rustam", "gleb", "olya_k", "maks"}
	clock := time.Now().Add(-9 * 24 * time.Hour)
	var moving atomic.Bool
	cc := []string{"DE", "NL", "FI", "PL", "SE", "RU"}
	var nodes, hosts, users, metrics []m
	all := []m{}
	for i, c := range cc {
		n := fnode(fmt.Sprintf("node-%d", i), "vless-"+c, "lte-"+c)
		n["name"], n["countryCode"], n["usersOnline"] = []string{"Frankfurt 1", "Amsterdam 1", "Helsinki 1", "Warsaw 1", "Stockholm 1", "Moscow Bridge"}[i], c, 14+i*5
		n["isConnected"] = i != 4
		n["provider"] = m{"name": []string{"Hetzner", "Aeza", "Hetzner", "OVH", "Aeza", "Yandex"}[i]}
		n["system"] = m{"info": m{"cpus": 2, "memoryTotal": 4 * gb}, "stats": m{"memoryUsed": (1 + float64(i)/3) * gb, "uptime": 864000, "loadAvg": []float64{.3 + float64(i)/4, .2, .1}, "interface": m{"rxBytesPerSec": 8e6 * float64(i+1), "txBytesPerSec": 7e6 * float64(i+1)}}}
		n["versions"] = m{"xray": "26.11.1", "node": "3.2.0"}
		if i == 5 {
			n["configProfile"] = m{"activeInbounds": []m{{"uuid": "lte-RU", "tag": "lte-RU"}}}
		} else {
			hosts = append(hosts, fhost(n["name"].(string), "vless-"+c))
			all = append(all, m{"uuid": "vless-" + c})
		}
		if i == 5 || i < 2 {
			hosts = append(hosts, fhost("🇷🇺 Обход 🛜 "+n["name"].(string), "lte-"+c, "LTE"))
			all = append(all, m{"uuid": "lte-" + c})
		}
		nodes = append(nodes, n)
		metrics = append(metrics, m{"nodeUuid": n["uuid"], "inboundsStats": []m{{"tag": "vless-" + c, "upload": "40 GiB", "download": "900 GiB"}, {"tag": "lte-" + c, "upload": "9 GiB", "download": "210 GiB"}}, "outboundsStats": []m{{"tag": "DIRECT", "upload": "40 GiB", "download": "1.1 TiB"}}})
	}
	const n = 240
	rnd := rand.New(rand.NewPCG(1, 2))
	heavy := make([]float64, n+1)
	for i := 1; i <= n; i++ {
		heavy[i] = math.Exp(rnd.NormFloat64()*1.5) * gb
		u := m{"id": i, "username": fmt.Sprintf("%s_%d", names[i%len(names)], i), "status": "ACTIVE", "telegramId": 5000000 + i,
			"trafficLimitBytes": 0, "expireAt": time.Now().Add(time.Duration(i*7) * time.Hour), "createdAt": time.Now().Add(-time.Duration(i*9) * time.Hour),
			"activeInternalSquads": []m{{"uuid": "full", "name": "Full"}}, "userTraffic": m{"usedTrafficBytes": heavy[i] * 12, "lifetimeUsedTrafficBytes": heavy[i] * 60, "onlineAt": time.Now().Add(-time.Duration(i*i) * time.Minute), "firstConnectedAt": time.Now()}}
		if i%3 == 0 {
			u["trafficLimitBytes"], u["tag"] = heavy[i]*13, "TRIAL"
		}
		if i%17 == 0 {
			u["status"] = "EXPIRED"
		}
		users = append(users, u)
	}
	users[4]["username"] = `<img src=x onerror=alert(1)>`
	hour := []float64{4, 2, 1, 1, 1, 1, 2, 3, 4, 5, 5, 6, 6, 6, 7, 7, 8, 9, 10, 11, 11, 10, 8, 6}
	f := &fake{nUsers: n, nodes: nodes, hosts: hosts, users: users, metrics: metrics, squads: []m{{"uuid": "full", "name": "Full", "inbounds": all}}}
	f.usage = func(day int64, node string, u int) float64 {
		k := int(node[5] - '0')
		if (u+k)%3 == 0 || k == 5 && u%4 != 0 {
			return 0
		}
		x := rand.New(rand.NewPCG(uint64(day), uint64(u*10+k))).Float64()
		amount, part, sum := heavy[u]*x*(1+.4*float64(day%7)/6)*[]float64{3, 2, 1.2, .8, .5, 1}[k], 0.0, 0.0
		at := clock.Unix()
		if moving.Load() {
			at = (time.Now().Unix()-int64(k*17))/120*120 + int64(k*17)
		}
		into := min(float64(at-day*86400)/3600, 24)
		for h, w := range hour {
			sum += w
			part += w * min(max(into-float64(h), 0), 1)
		}
		return amount * part / sum
	}
	subs := []m{}
	for h := range 24 {
		subs = append(subs, m{"dateTime": time.Now().Add(time.Duration(h-24) * time.Hour), "requestCount": hour[h] * 40})
	}
	f.extra = map[string]any{
		"/api/system/metadata":                    m{"version": "3.4.11"},
		"/api/system/stats":                       m{"cpu": m{"cores": 4}, "memory": m{"total": 8 * gb, "used": 3 * gb}, "uptime": 900000, "onlineStats": m{"lastDay": 180, "lastWeek": 215, "neverOnline": 9, "onlineNow": 64}, "users": m{"totalUsers": n, "statusCounts": m{"ACTIVE": 226, "EXPIRED": 14}}, "nodes": m{"totalOnline": 64, "totalBytesLifetime": "91234567890123"}},
		"/api/system/stats/bandwidth":             m{"bandwidthLastTwoDays": m{"current": "1.6 TiB", "previous": "1.5 TiB", "difference": "0.1 TiB"}, "bandwidthCurrentYear": m{"current": "300 TiB", "previous": "0", "difference": "300 TiB"}},
		"/api/system/stats/digest":                m{"users": m{"createdCount": 4, "expiredCount": 2}, "traffic": m{"totalBytes": "1800000000000", "byUsersCreatedInRangeBytes": "9000000000"}, "hwidDevices": m{"createdCount": 6}},
		"/api/system/stats/recap":                 m{"thisMonth": m{"users": 80, "traffic": "41234567890123"}, "total": m{"users": 240, "nodes": 6, "traffic": "91234567890123", "nodesRam": "25769803776", "nodesCpuCores": 12, "distinctCountries": 6}, "version": "3.4.11", "initDate": "2025-03-01T00:00:00Z"},
		"/api/system/stats/http":                  m{"total": 12, "routes": []m{{"method": "GET", "route": "/api/sub/:shortUuid", "count": 12}}},
		"/api/system/health":                      m{"runtimeMetrics": []m{{"rss": 3e8, "eventLoopP99Ms": 12.4, "uptime": 90000, "instanceType": "api"}}},
		"/api/infra-billing/nodes":                m{"billingNodes": []m{{"name": "fra-1", "provider": m{"name": "Hetzner"}, "nextBillingAt": time.Now()}}, "stats": m{"currentMonthPayments": 12.5, "totalSpent": 140}},
		"/api/node-plugins/torrent-blocker/stats": m{"unexpected": true},
		"/api/hwid/devices/stats":                 m{"byPlatform": []m{{"platform": "iOS", "count": 120, "byApp": []m{{"app": "Happ", "count": 90}, {"app": "Streisand", "count": 30}}}, {"platform": "Android", "count": 95, "byApp": []m{{"app": "Happ", "count": 95}}}, {"platform": "Windows", "count": 40, "byApp": []m{}}}, "stats": m{"totalUniqueDevices": 250, "totalHwidDevices": 255, "averageHwidDevicesPerUser": 1.4}},
		"/api/hwid/devices/top-users":             m{"users": []m{{"id": 3, "username": "kot_3", "devicesCount": 7}, {"id": 8, "username": "rustam_8", "devicesCount": 5}}, "total": 2},
		"/api/subscription-request-history/stats": m{"byParsedApp": []m{{"app": "Happ", "count": 900}, {"app": "v2rayTun", "count": 310}}, "hourlyRequestStats": subs},
		"/api/hwid/devices/1":                     m{"total": 1, "devices": []m{{"hwid": "x", "platform": "iOS", "osVersion": "19.1", "deviceModel": "iPhone 15", "userAgent": "Happ/3.2", "requestIp": "203.0.113.5", "updatedAt": time.Now()}}},
		"/api/connections/by-user/":               m{"jobId": "j", "isCompleted": true, "result": m{"success": true, "nodes": []m{{"nodeName": "Frankfurt 1", "countryCode": "DE", "ips": []m{{"ip": "203.0.113.5", "lastSeen": "2026-12-20T10:00:00Z"}}}}}},
	}
	historyPause = 0
	a := start(t, f, t.TempDir())
	static = os.DirFS("static") // edits show up on reload
	set(a.db, "pass", hash("demo"))
	a.fillMu.Lock()
	for ; clock.Before(time.Now().Add(-2 * time.Minute)); clock = clock.Add(10 * time.Minute) {
		if err := a.pollNow(context.Background(), clock); err != nil {
			t.Fatal(err)
		}
	}
	a.fillMu.Unlock()
	clock = time.Now().Add(-2 * time.Minute)
	a.pollNow(context.Background(), clock)
	clock = time.Now()
	a.pollNow(context.Background(), clock)
	moving.Store(true)
	var mu sync.Mutex
	f.live = func() {
		mu.Lock()
		defer mu.Unlock()
		next := make([]m, len(nodes))
		for i, n := range nodes {
			c := maps.Clone(n)
			c["system"] = m{"info": m{"cpus": 2, "memoryTotal": 4 * gb}, "stats": m{"memoryUsed": gb, "uptime": 864000, "loadAvg": []float64{.3, .2, .1}, "interface": m{"rxBytesPerSec": 8e6 * float64(i+1) * (.8 + rand.Float64()/2), "txBytesPerSec": 7e6 * float64(i+1) * (.8 + rand.Float64()/2)}}}
			next[i] = c
		}
		f.nodes = next
	}
	go a.run(context.Background())
	go a.runPulse()
	t.Log("http://127.0.0.1:8090, token: demo")
	t.Fatal(http.ListenAndServe("127.0.0.1:8090", a.routes()))
}

// Traffic read every 2 minutes must land evenly in 5-minute slots, without losing a byte.
func TestSlots(t *testing.T) {
	a := start(t, &fake{}, t.TempDir())
	from := time.Now().Unix()/86400*86400 - 86400
	u := func(b float64) (n nodeUsage) {
		json.Unmarshal(fmt.Appendf(nil, `{"nodes":[{"uuid":"n","users":[{"id":7,"totalBytes":%f}]}]}`, b), &n)
		return
	}
	for i := int64(0); i <= 30; i++ {
		last := from + i*120 - 120 + 30
		if i == 0 {
			last = 0
		}
		err := a.tx(func(tx *sql.Tx) error {
			_, err := storeDay(tx, from/86400, u(float64(i*1200+1)), map[string]int64{"n": 3}, last, from+i*120+30)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	near(t, "nothing is lost", a.sum(t, kSlot, 0, 1<<40, 3), 36000)
	for s := from + 300; s < from+3600; s += 300 {
		near(t, "slot", a.sum(t, kSlot, s, s+300, 3), 3000)
	}
}

// Users of a node get a new speed as soon as it flushes, whatever the moment of the read.
func TestLive(t *testing.T) {
	ids, day := map[string]int64{"n": 1}, time.Now().Unix()/86400*86400
	u := func(total float64) (n nodeUsage) {
		json.Unmarshal(fmt.Appendf(nil, `{"nodes":[{"uuid":"n","users":[{"id":5,"totalBytes":%f},{"id":6,"totalBytes":50}]}]}`, total), &n)
		return
	}
	var w watcher
	w.begin(pack{mkKey(5, 1): 1000, mkKey(6, 1): 50}, day+30, speed{day, day + 30, pack{mkKey(5, 1): 300}})
	speed := func() float64 { f := w.flows[1]; return float64(f.users[5]) / float64(f.secs) }
	near(t, "from the poll", speed()*30, 300)
	if w.merge(u(1000), ids, day+40) || !w.due(1, day+50) {
		t.Error("nothing new yet: keep asking")
	}
	if !w.merge(u(13000), ids, day+100) {
		t.Error("a flush")
	}
	near(t, "bytes per second", speed(), 100)
	if !w.due(1, day+110) || w.due(1, day+150) || !w.due(1, day+215) {
		t.Error("ask once more, rest, then ask when the next flush is near")
	}
	w.merge(u(25000), ids, day+110)
	near(t, "the rest of the same flush adds up", speed(), 200)
	w.merge(u(25000+24000), ids, day+340)
	near(t, "two flushes in one read", speed(), 100)
	w.merge(u(49000), ids, day+340+211)
	near(t, "silence", speed(), 0)
	if _, ok := w.flows[1].users[6]; ok {
		t.Error("idle users are not shown")
	}
}

func TestSessions(t *testing.T) {
	const mbit = 1e6 / 8
	tr := tracker{Open: map[int64]*session{}}
	var done []session
	at := int64(1_000_000)
	poll := func(rate float64) {
		p := pack{}
		if rate > 0 {
			p[mkKey(1, 7)] = int64(rate * 120)
		}
		done = append(done, tr.step(at, at+120, p)...)
		at += 120
	}
	for range 60 { // two hours at about 200 Mbit/s
		poll(200 * mbit)
	}
	for range 3 { // a short pause stays inside the session
		poll(0)
	}
	for range 5 {
		poll(10 * mbit)
	}
	if len(done) != 0 || len(tr.Open) != 1 {
		t.Fatal("still one open session", done, tr.Open)
	}
	for range 6 {
		poll(0)
	}
	if len(done) != 1 || len(tr.Open) != 0 {
		t.Fatal("the session ends after the gap", done, tr.Open)
	}
	s := done[0]
	if s.Start != 1_000_000 || s.End-s.Start != 68*120 || s.Node != 7 || s.SteadySecs != 7200 {
		t.Errorf("%+v", s)
	}
	near(t, "steady", s.SteadyRate, 200*mbit)
	near(t, "bytes", float64(s.Bytes), 200*mbit*7200+10*mbit*600)
	poll(.001 * mbit) // background noise is not a session
	if len(tr.Open) != 0 {
		t.Error("noise opened a session")
	}
}

func TestBackupAndTelegram(t *testing.T) {
	var mu sync.Mutex
	var log []string
	topics, files := 0, map[string]int{}
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseMultipartForm(1 << 20)
		mu.Lock()
		defer mu.Unlock()
		method := filepath.Base(r.URL.Path)
		var out any = true
		switch method {
		case "getUpdates":
			out = []m{{"my_chat_member": m{"chat": m{"id": -100, "type": "supergroup"}}}}
		case "getChat":
			out = m{"id": -100, "type": "supergroup", "title": "Группа", "is_forum": true}
		case "createForumTopic":
			topics++
			out = m{"message_thread_id": topics}
		case "sendMessage":
			log = append(log, r.FormValue("message_thread_id")+" "+r.FormValue("text"))
		case "sendDocument":
			_, h, err := r.FormFile("document")
			if err != nil {
				t.Error(err)
				break
			}
			files[r.FormValue("message_thread_id")+" "+h.Filename] = int(h.Size)
		}
		json.NewEncoder(w).Encode(m{"ok": true, "result": out})
	}))
	defer bot.Close()
	old, oldPart, oldDir := tgBase, tgPart, dataDir
	defer func() { tgBase, tgPart, dataDir = old, oldPart, oldDir }()
	tgBase, dataDir = bot.URL, t.TempDir()

	f := &fake{nUsers: 2, nodes: []m{fnode("n1", "main")}, hosts: []m{fhost("main", "main")}, squads: []m{},
		users: []m{{"id": 1, "username": "a<b", "status": "ACTIVE"}, {"id": 2, "username": "two", "status": "ACTIVE"}},
		usage: func(day int64, node string, user int) float64 { return float64(user) * 1e9 }}
	a := start(t, f, t.TempDir())
	if err := a.pollNow(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	a.backfill()
	day := (time.Now().Unix()-1800)/86400 - 1
	if err := a.saveSessions([]session{{User: 1, Start: day*86400 + 100, End: day*86400 + 7300, Bytes: 5 << 30, Node: 1, SteadySecs: 7200, SteadyRate: 2.5e7}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.connectTelegram(context.Background(), "1:secretbot", ""); err != nil {
		t.Fatal(err)
	}
	a.nightly()
	a.nightly() // the second run must not send anything again
	if e := a.get("job_err"); e != "" {
		t.Fatal(e)
	}
	mu.Lock()
	if topics != 4 || len(log) != 4 || len(files) != 1 || files["4 rtp-"+dayName(day)+".db.gz"] == 0 {
		t.Fatal(topics, log, files)
	}
	if !strings.HasPrefix(log[1], "1 ") || !strings.Contains(log[1], "a&lt;b") || !strings.HasPrefix(log[2], "2 ") || !strings.Contains(log[2], "2 ч 0 мин") || !strings.HasPrefix(log[3], "3 ") || !strings.Contains(log[3], "5,00 ГБ") {
		t.Error(log)
	}
	clear(files)
	mu.Unlock()

	full := filepath.Join(dataDir, "full.db.gz")
	if err := a.writeBackup(context.Background(), full, 0); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(full)
	tgPart = info.Size()/2 + 1
	if err := a.sendFile(context.Background(), full, "x.gz", "Бекап"); err != nil {
		t.Fatal(err)
	}
	if files["4 x.gz.001"]+files["4 x.gz.002"] != int(info.Size()) || len(files) != 2 {
		t.Error("parts", files, info.Size())
	}

	b, err := openApp(filepath.Join(t.TempDir(), "rtp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.db.Close()
	for range 2 { // restoring twice changes nothing
		if err := b.restore(full); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"rw_token", "pass", "tg_token", "sessions"} {
		if b.get(k) != "" {
			t.Error("a secret got into the backup:", k)
		}
	}
	want := a.sum(t, kDay, 0, 1<<40, 0)
	if want == 0 {
		t.Error("no days")
	}
	near(t, "days", b.sum(t, kDay, 0, 1<<40, 0), want)
	if l, _ := b.sessionsBetween(0, 1<<40, 1); len(l) != 1 || l[0].Bytes != 5<<30 {
		t.Error("sessions", l)
	}
}
