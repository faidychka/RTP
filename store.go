package main

// Traffic storage. A big panel has 30k users and 60 nodes, which is hundreds of thousands of
// numbers per read. As SQL rows that is slow and takes 15 GB in 90 days, so each moment is kept
// as a few packed blobs instead: about 7 bytes per number, summed in Go.

import (
	"database/sql"
	"encoding/binary"
	"slices"
	"strconv"
)

const (
	kSlot  = iota // growth in 5 minutes
	kHour         // growth in an hour
	kDay          // total of a UTC day, as Remnawave reports it
	kBlock        // 30 finished days together, so that a year does not mean 365 packs
	kLive         // growth between the last two polls, so that a restart does not lose the speed

	blockSecs = 30 * 86400

	shards = 32 // one user always sits in one shard, so a user card reads 1/32 of the data
)

// key is user<<16 | node: sorted keys sit close together, which is what makes the packs small.
type key int64

func mkKey(user, node int64) key  { return key(user<<16 | node) }
func (k key) split() (u, n int64) { return int64(k >> 16), int64(k & 0xffff) }

type pack map[key]int64

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func decode(b []byte, f func(k key, v int64)) {
	k := uint64(0)
	for len(b) > 0 {
		d, n := binary.Uvarint(b)
		if n <= 0 {
			return
		}
		v, m := binary.Uvarint(b[n:])
		if m <= 0 {
			return
		}
		b = b[n+m:]
		k += d
		f(key(k), int64(v))
	}
}

// scan walks one shard over [from, to) in time order.
func scan(q querier, kind int, shard, from, to int64, f func(ts int64, k key, v int64)) error {
	rows, err := q.Query("SELECT ts,data FROM packs WHERE kind=? AND shard=? AND ts>=? AND ts<? ORDER BY ts", kind, shard, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ts int64
		var b sql.RawBytes
		if err := rows.Scan(&ts, &b); err != nil {
			return err
		}
		decode(b, func(k key, v int64) { f(ts, k, v) })
	}
	return rows.Err()
}

func loadPack(q querier, kind int, ts int64) (pack, error) {
	p := pack{}
	for s := range int64(shards) {
		if err := scan(q, kind, s, ts, ts+1, func(_ int64, k key, v int64) { p[k] = v }); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// savePack replaces a moment and its totals per node (node 0: everything), which charts read.
func savePack(tx *sql.Tx, kind int, ts int64, p pack) error {
	keys := make([]key, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out [shards][]byte
	var last [shards]key
	type total struct{ bytes, users int64 }
	totals, prev := map[int64]*total{0: {}}, int64(-1)
	for _, k := range keys {
		u, n := k.split()
		v, s := p[k], u%shards
		out[s] = binary.AppendUvarint(binary.AppendUvarint(out[s], uint64(k-last[s])), uint64(v))
		last[s] = k
		if totals[n] == nil {
			totals[n] = &total{}
		}
		totals[n].bytes += v
		totals[n].users++
		totals[0].bytes += v
		if u != prev {
			totals[0].users++
			prev = u
		}
	}
	for s, b := range out {
		if len(b) == 0 {
			continue
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO packs VALUES(?,?,?,?)", kind, s, ts, b); err != nil {
			return err
		}
	}
	for n, t := range totals {
		if _, err := tx.Exec("INSERT OR REPLACE INTO totals VALUES(?,?,?,?,?)", kind, ts, n, t.bytes, t.users); err != nil {
			return err
		}
	}
	return nil
}

func addPack(tx *sql.Tx, kind int, ts int64, d pack) error {
	p, err := loadPack(tx, kind, ts)
	if err != nil {
		return err
	}
	for k, v := range d {
		p[k] += v
	}
	return savePack(tx, kind, ts, p)
}

// buildBlocks sums every finished 30 days once. Days in the days table never change again.
func (a *App) buildBlocks() error {
	var due []int64
	err := a.each("SELECT day/30*30*86400 b FROM days GROUP BY b HAVING COUNT(*)=30 AND b NOT IN(SELECT ts FROM totals WHERE kind=? AND node=0)", []any{kBlock}, func(scan func(...any) error) error {
		var b int64
		err := scan(&b)
		due = append(due, b)
		return err
	})
	for _, b := range due {
		if err == nil {
			err = a.tx(func(tx *sql.Tx) error {
				sum := pack{}
				for s := range int64(shards) {
					if err := scan(tx, kDay, s, b, b+blockSecs, func(_ int64, k key, v int64) { sum[k] += v }); err != nil {
						return err
					}
				}
				return savePack(tx, kBlock, b, sum)
			})
		}
	}
	return err
}

func (a *App) saveSpeed(tx *sql.Tx, v speed) error {
	for _, t := range []string{"packs", "totals"} {
		if _, err := tx.Exec("DELETE FROM "+t+" WHERE kind=?", kLive); err != nil {
			return err
		}
	}
	if err := set(tx, "speed_from", strconv.FormatInt(v.from, 10)); err != nil {
		return err
	}
	return savePack(tx, kLive, v.to, v.grown)
}

func (a *App) loadSpeed() (err error) {
	v := speed{from: a.getInt("speed_from")}
	if a.db.QueryRow("SELECT ts FROM totals WHERE kind=? AND node=0", kLive).Scan(&v.to) != nil || v.from == 0 {
		return nil
	}
	if v.grown, err = loadPack(a.db, kLive, v.to); err == nil {
		a.speed = v
	}
	return err
}
