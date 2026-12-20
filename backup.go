package main

// Backups. A backup is an ordinary SQLite file with the same tables, gzipped, without the panel's
// secrets: API token, login hash and bot token never leave the server. Every finished UTC day makes
// one small file; a full one is made on request.

import (
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const backupKeep = 30 // daily files on this server

var dataDir = "."

func backupDir() string { return filepath.Join(dataDir, "backups") }

func dayName(day int64) string { return time.Unix(day*86400, 0).UTC().Format(time.DateOnly) }

// writeBackup saves one finished UTC day, or everything for day 0.
func (a *App) writeBackup(ctx context.Context, path string, day int64) error {
	raw := path + ".tmp"
	os.Remove(raw)
	defer os.Remove(raw)
	if err := a.copyTo(ctx, raw, day); err != nil {
		return err
	}
	in, err := os.Open(raw)
	if err != nil {
		return err
	}
	defer in.Close()
	part := path + ".part"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	gz, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
	_, err = io.Copy(gz, in)
	if err = errors.Join(err, gz.Close(), out.Close()); err != nil {
		return err
	}
	return os.Rename(part, path)
}

// attached runs f on one connection that sees the other file as "b".
func (a *App) attached(ctx context.Context, path string, f func(*sql.Conn) error) error {
	c, err := a.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, "ATTACH DATABASE ? AS b", path); err != nil {
		return err
	}
	defer c.ExecContext(context.Background(), "DETACH DATABASE b")
	return f(c)
}

func (a *App) copyTo(ctx context.Context, path string, day int64) error {
	lo, hi := int64(0), int64(1)<<40
	if day > 0 {
		lo, hi = day*86400, (day+1)*86400
	}
	return a.attached(ctx, path, func(c *sql.Conn) error {
		var todo []string
		for _, q := range strings.Split(schema+sessionSchema, ";") {
			if q = strings.TrimSpace(q); strings.HasPrefix(q, "CREATE TABLE") {
				todo = append(todo, strings.Replace(q, "IF NOT EXISTS ", "b.", 1))
			}
		}
		todo = append(todo,
			"INSERT INTO b.kv SELECT * FROM main.kv WHERE k IN('first_poll','began')", // nothing secret
			"INSERT INTO b.nodes SELECT * FROM main.nodes",
			"INSERT INTO b.users SELECT * FROM main.users",
			fmt.Sprintf("INSERT INTO b.packs SELECT * FROM main.packs WHERE kind IN(%d,%d) AND ts>=%d AND ts<%d", kHour, kDay, lo, hi),
			fmt.Sprintf("INSERT INTO b.totals SELECT * FROM main.totals WHERE kind IN(%d,%d) AND ts>=%d AND ts<%d", kHour, kDay, lo, hi),
			fmt.Sprintf("INSERT INTO b.online SELECT * FROM main.online WHERE ts>=%d AND ts<%d", lo, hi),
			fmt.Sprintf("INSERT INTO b.days SELECT * FROM main.days WHERE day>=%d AND day<%d", lo/86400, hi/86400),
			fmt.Sprintf("INSERT INTO b.sessions SELECT * FROM main.sessions WHERE end>=%d AND end<%d", lo, hi))
		for _, q := range todo {
			if _, err := c.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
}

// restore merges a backup file into the database; run it with the service stopped.
func (a *App) restore(path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	raw := filepath.Join(dataDir, "restore.tmp")
	defer os.Remove(raw)
	out, err := os.OpenFile(raw, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, gz)
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	ctx := context.Background()
	return a.attached(ctx, raw, func(c *sql.Conn) error {
		var clash int
		err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM main.nodes m JOIN b.nodes n ON (m.id=n.id AND m.uuid<>n.uuid) OR (m.uuid=n.uuid AND m.id<>n.id)").Scan(&clash)
		if err != nil {
			return err
		}
		if clash > 0 {
			return errors.New("этот бекап от другой базы: номера нод не совпадают, восстанавливай в пустую")
		}
		if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			return err
		}
		for _, t := range []string{"kv", "nodes", "users", "packs", "totals", "online", "days", "sessions"} {
			how := "OR REPLACE"
			if t == "kv" || t == "users" || t == "nodes" { // what is already here is newer
				how = "OR IGNORE"
			}
			if _, err := c.ExecContext(ctx, "INSERT "+how+" INTO main."+t+" SELECT * FROM b."+t); err != nil {
				c.ExecContext(ctx, "ROLLBACK")
				return err
			}
		}
		_, err = c.ExecContext(ctx, "COMMIT")
		return err
	})
}

// nightly runs once per finished day: a backup file, then the reports to Telegram. Every step is
// remembered, so a failure is retried from where it stopped.
func (a *App) nightly() {
	if !a.jobMu.TryLock() {
		return
	}
	defer a.jobMu.Unlock()
	day, ready := (time.Now().Unix()-1800)/86400-1, 0
	a.db.QueryRow("SELECT COUNT(*) FROM days WHERE day=?", day).Scan(&ready)
	if ready == 0 {
		return
	}
	file := filepath.Join(backupDir(), "rtp-"+dayName(day)+".db.gz")
	if a.getInt("backup_day") < day {
		if err := a.dailyBackup(file, day); err != nil {
			a.jobFailed("Бекап", err)
			return
		}
	}
	if a.get("tg_token") == "" || a.getInt("tg_day") >= day || time.Now().Unix() < a.getInt("tg_retry") {
		return
	}
	if err := a.sendDay(context.Background(), day, file); err != nil {
		set(a.db, "tg_retry", fmt.Sprint(time.Now().Unix()+900))
		a.jobFailed("Telegram", err)
		return
	}
	set(a.db, "tg_day", fmt.Sprint(day))
	set(a.db, "job_err", "")
}

func (a *App) dailyBackup(file string, day int64) error {
	if err := os.MkdirAll(backupDir(), 0o700); err != nil {
		return err
	}
	if err := a.writeBackup(context.Background(), file, day); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(backupDir(), "rtp-*.db.gz"))
	slices.Sort(old)
	for _, f := range old[:max(0, len(old)-backupKeep)] {
		os.Remove(f)
	}
	return errors.Join(set(a.db, "backup_day", fmt.Sprint(day)), set(a.db, "job_err", ""))
}

func (a *App) backupStatus() map[string]any {
	files, _ := filepath.Glob(filepath.Join(backupDir(), "rtp-*.db.gz"))
	size, last := int64(0), ""
	for _, f := range files {
		if i, err := os.Stat(f); err == nil {
			size += i.Size()
		}
	}
	if d := a.getInt("backup_day"); d > 0 {
		last = dayName(d)
	}
	return map[string]any{"files": len(files), "size": size, "last": last, "error": a.get("job_err")}
}

// download sends a full backup.
func (a *App) download(w http.ResponseWriter, r *http.Request) {
	if !a.loggedIn(r) {
		fail(w, 401, "Нужен вход")
		return
	}
	if !a.jobMu.TryLock() {
		fail(w, 409, "Бекап уже делается, подожди минуту")
		return
	}
	defer a.jobMu.Unlock()
	path := filepath.Join(dataDir, "full.db.gz")
	defer os.Remove(path)
	if err := a.writeBackup(r.Context(), path, 0); err != nil {
		fail(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="rtp-full-`+time.Now().UTC().Format(time.DateOnly)+`.db.gz"`)
	w.Header().Set("Content-Type", "application/gzip")
	http.ServeFile(w, r, path)
}
