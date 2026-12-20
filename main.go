package main

import (
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	_ "modernc.org/sqlite"
)

//go:embed static
var embedded embed.FS

var static, _ = fs.Sub(embedded, "static")

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	dir := envOr("DATA_DIR", "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Fatal(err)
	}
	dataDir = dir
	a, err := openApp(filepath.Join(dir, "rtp.db"))
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 {
		if os.Args[1] == "restore" && len(os.Args) > 2 {
			for _, f := range os.Args[2:] {
				if err := a.restore(f); err != nil {
					log.Fatal(f, ": ", err)
				}
				log.Print("restored ", f)
			}
			return
		}
		if os.Args[1] != "password" {
			log.Fatalf("usage: %s [password | restore file.db.gz ...]", os.Args[0])
		}
		// Prints a fresh login token once; only its hash is stored. Old sessions stop working.
		b := make([]byte, 48)
		rand.Read(b)
		tok := base64.RawURLEncoding.EncodeToString(b)
		if err := set(a.db, "pass", hash(tok)); err != nil {
			log.Fatal(err)
		}
		fmt.Println(tok)
		return
	}
	if a.get("pass") == "" {
		log.Print("no login token yet, run: rtp password")
	}
	go a.run(context.Background())
	go a.runPulse()
	addr := envOr("ADDR", "127.0.0.1:8090")
	log.Print("rtp on ", addr)
	srv := &http.Server{Addr: addr, Handler: a.routes(), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// ---------- sessions: a signed expiry, keyed by the password hash ----------

const sessionAge = 30 * 24 * time.Hour

func (a *App) sign(exp string) string {
	m := hmac.New(sha256.New, []byte(a.get("pass")))
	m.Write([]byte(exp))
	return exp + "." + hex.EncodeToString(m.Sum(nil))
}

func (a *App) loggedIn(r *http.Request) bool {
	c, err := r.Cookie("rtp")
	if err != nil || a.get("pass") == "" {
		return false
	}
	exp, _, _ := strings.Cut(c.Value, ".")
	n, _ := strconv.ParseInt(exp, 10, 64)
	return n > time.Now().Unix() && hmac.Equal([]byte(c.Value), []byte(a.sign(exp)))
}

func (a *App) cookie(w http.ResponseWriter, r *http.Request, v string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "rtp", Value: v, Path: "/", MaxAge: age, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"})
}

// ---------- http ----------

func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer gz.Close()
		json.NewEncoder(gz).Encode(v)
		return
	}
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		a.cookie(w, r, "", -1)
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/settings", a.saveSettings)
	mux.HandleFunc("POST /api/telegram", a.saveTelegram)
	mux.HandleFunc("POST /api/telegram/send", a.sendNow)
	mux.HandleFunc("GET /api/backup", a.download)

	api := func(pat string, f func(*http.Request) (any, error)) {
		mux.HandleFunc(pat, func(w http.ResponseWriter, r *http.Request) {
			if !a.loggedIn(r) {
				fail(w, 401, "Нужен вход")
				return
			}
			v, err := f(r)
			if err != nil {
				fail(w, 502, err.Error())
				return
			}
			writeJSON(w, r, v)
		})
	}
	rng := func(r *http.Request) string {
		if _, ok := ranges[r.FormValue("r")]; ok || r.FormValue("r") == live {
			return r.FormValue("r")
		}
		return "24h"
	}
	num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
	id := func(r *http.Request) int64 { return num(r.PathValue("id")) }

	api("GET /api/status", func(r *http.Request) (any, error) { return a.status(), nil })
	api("GET /api/summary", func(r *http.Request) (any, error) { return a.summary(rng(r)) })
	api("GET /api/sessions", func(r *http.Request) (any, error) {
		by := "long"
		if r.FormValue("by") == "cost" {
			by = "cost"
		}
		return a.topSessions(rng(r), by)
	})
	api("GET /api/sessions/{id}/{start}", func(r *http.Request) (any, error) { return a.sessionCard(id(r), num(r.PathValue("start"))) })
	api("GET /api/jobs", func(r *http.Request) (any, error) {
		return map[string]any{"telegram": a.telegramStatus(), "backup": a.backupStatus()}, nil
	})
	api("GET /api/live", func(r *http.Request) (any, error) { return a.liveNet(), nil })
	api("GET /api/insights", func(r *http.Request) (any, error) { return a.insights() })
	api("GET /api/patterns", func(r *http.Request) (any, error) {
		loc, err := time.LoadLocation(r.FormValue("tz"))
		if err != nil {
			loc = time.UTC
		}
		days := min(max(int(num(r.FormValue("days"))), 1), int(time.Now().Unix()/86400-a.began()))
		return a.patterns(days, num(r.FormValue("user")), num(r.FormValue("node")), loc)
	})
	api("GET /api/users/{id}", func(r *http.Request) (any, error) { return a.userCard(id(r), rng(r)) })
	api("GET /api/nodes/{id}", func(r *http.Request) (any, error) { return a.nodeCard(id(r), rng(r)) })
	api("GET /api/users/{id}/extra", func(r *http.Request) (any, error) {
		u := strconv.FormatInt(id(r), 10)
		return a.many(r.Context(), map[string]string{
			"devices": "/api/hwid/devices/" + u,
			"subs":    "/api/users/" + u + "/subscription-request-history",
		}), nil
	})
	api("POST /api/users/{id}/ips", func(r *http.Request) (any, error) { return a.ips(r.Context(), id(r)) })
	api("GET /api/system", func(r *http.Request) (any, error) {
		return cached(a, "system/"+strconv.FormatInt(time.Now().Unix()/60, 10), func() (map[string]any, error) {
			now := time.Now().UTC()
			day := url.Values{"start": {now.Add(-24 * time.Hour).Format(time.RFC3339)}, "end": {now.Format(time.RFC3339)}}
			return a.many(context.Background(), map[string]string{
				"meta": "/api/system/metadata", "stats": "/api/system/stats", "bandwidth": "/api/system/stats/bandwidth",
				"recap": "/api/system/stats/recap", "digest": "/api/system/stats/digest?" + day.Encode(),
				"health": "/api/system/health", "http": "/api/system/stats/http",
				"hwid": "/api/hwid/devices/stats", "hwidTop": "/api/hwid/devices/top-users?size=50",
				"subs": "/api/subscription-request-history/stats", "torrent": "/api/node-plugins/torrent-blocker/stats",
				"billing": "/api/infra-billing/nodes",
			}), nil
		})
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: https://cdn.jsdelivr.net; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Robots-Tag", "noindex")
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/emoji/") { // the pictures never change
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		mux.ServeHTTP(w, r)
	})
}

// login has no rate limit on purpose: the token is 384 random bits and cannot be user-chosen.
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in)
	p := a.get("pass")
	if p == "" || !hmac.Equal([]byte(hash(strings.TrimSpace(in.Password))), []byte(p)) {
		time.Sleep(500 * time.Millisecond)
		fail(w, 401, "Пароль не подходит")
		return
	}
	a.cookie(w, r, a.sign(strconv.FormatInt(time.Now().Add(sessionAge).Unix(), 10)), int(sessionAge.Seconds()))
	w.WriteHeader(204)
}

func (a *App) status() map[string]any {
	d := a.snapshot()
	users, on, up, live, lte := 0, 0, 0, 0, 0
	for _, u := range d.users {
		if !u.Deleted {
			users++
		}
	}
	for _, n := range d.Nodes {
		on += n.UsersOnline
		if !n.IsDisabled {
			live++
			if n.IsConnected {
				up++
			}
		}
	}
	for i := range d.Hosts {
		if d.Hosts[i].lte() {
			lte++
		}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return map[string]any{"configured": a.get("rw_token") != "", "url": a.get("rw_url"), "header": a.get("rw_header") != "",
		"lastPoll": a.getInt("last_poll"), "firstPoll": a.getInt("first_poll"), "historyDays": max(int((time.Now().Unix()-1800)/86400-a.began()), 1), "began": a.began() * 86400,
		"users": users, "online": on, "nodes": live, "nodesUp": up, "hosts": len(d.Hosts), "lteHosts": lte,
		"error": a.lastErr, "warn": a.warn, "filled": a.filled}
}

// many runs several GETs side by side; a failed one becomes {"error": ...} in its place.
func (a *App) many(ctx context.Context, paths map[string]string) map[string]any {
	r, out := a.remote(), map[string]any{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for k, p := range paths {
		wg.Go(func() {
			v, err := r.raw(ctx, "GET", p, nil)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out[k] = map[string]string{"error": err.Error()}
			} else {
				out[k] = v
			}
		})
	}
	wg.Wait()
	return out
}

// ips asks the nodes which addresses the user is connected from right now (an async job).
func (a *App) ips(ctx context.Context, id int64) (any, error) {
	r := a.remote()
	job, err := call[struct{ JobID string }](ctx, r, "POST", fmt.Sprintf("/api/connections/by-user/%d", id), nil)
	if err != nil {
		return nil, err
	}
	for range 20 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
		v, err := call[struct {
			IsCompleted, IsFailed bool
			Result                any
		}](ctx, r, "GET", "/api/connections/by-user/"+url.PathEscape(job.JobID), nil)
		if err != nil {
			return nil, err
		}
		if v.IsFailed {
			return nil, errors.New("ноды не ответили")
		}
		if v.IsCompleted {
			return v.Result, nil
		}
	}
	return nil, errors.New("ноды отвечают слишком долго")
}

func (a *App) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !a.loggedIn(r) {
		fail(w, 401, "Нужен вход")
		return
	}
	var in struct {
		URL, Token, Header string
		ClearHeader, Wipe  bool
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil {
		fail(w, 400, "Неверный запрос")
		return
	}
	u, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		fail(w, 400, "Адрес вида https://panel.example.com")
		return
	}
	old := a.remote()
	n := Remote{u.Scheme + "://" + u.Host, strings.TrimSpace(in.Token), strings.TrimSpace(in.Header)}
	if n.Token == "" {
		if n.URL != old.URL || old.Token == "" { // never send the saved token to a new address
			fail(w, 400, "Введи API-токен для этого адреса")
			return
		}
		n.Token = old.Token
	}
	if n.Header == "" && !in.ClearHeader && n.URL == old.URL {
		n.Header = old.Header
	}
	if strings.ContainsAny(n.Token+n.Header, "\r\n") || n.Header != "" && !strings.Contains(n.Header, ":") {
		fail(w, 400, "Доп. заголовок вида Имя: значение")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := call[[]Node](ctx, n, "GET", "/api/nodes", nil); err != nil {
		fail(w, 400, "Не получилось подключиться: "+err.Error())
		return
	}
	if err := a.connect(n, in.Wipe); err != nil {
		fail(w, 502, err.Error())
		return
	}
	writeJSON(w, r, a.status())
}

// connect stores the connection, optionally drops everything collected, and polls right away.
func (a *App) connect(n Remote, wipe bool) error {
	a.poll.Lock()
	a.fillMu.Lock()
	err := a.tx(func(tx *sql.Tx) error {
		if wipe {
			for _, t := range []string{"nodes", "users", "packs", "totals", "online", "days", "sessions"} {
				if _, err := tx.Exec("DELETE FROM " + t); err != nil {
					return err
				}
			}
			if _, err := tx.Exec("DELETE FROM kv WHERE k IN('dir','last_poll','first_poll','data_to','began','sessions','speed_from')"); err != nil {
				return err
			}
		}
		return errors.Join(set(tx, "rw_url", n.URL), set(tx, "rw_token", n.Token), set(tx, "rw_header", n.Header))
	})
	a.mu.Lock()
	a.filled = 0
	if wipe {
		a.speed, a.open = speed{}, nil
	}
	a.mu.Unlock()
	a.watch.mu.Lock()
	a.watch.nodes, a.watch.pulse = nil, nil
	a.watch.mu.Unlock()
	a.usersAt = time.Time{}
	if wipe {
		a.sess = tracker{}
	}
	a.fillMu.Unlock()
	a.poll.Unlock()
	if err != nil {
		return err
	}
	if err := a.loadDir(); err != nil {
		return err
	}
	return a.pollNow(context.Background(), time.Now())
}
