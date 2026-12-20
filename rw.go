package main

// Remnawave API client: only the fields the panel needs. Secrets (vlessUuid, passwords,
// subscription links) are never decoded, so they cannot end up in our database.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type User struct {
	ID        int64      `json:"id"`
	Username  string     `json:"username"`
	Status    string     `json:"status"`
	Limit     float64    `json:"trafficLimitBytes"`
	Strategy  string     `json:"trafficLimitStrategy"`
	ExpireAt  *time.Time `json:"expireAt"`
	Telegram  *int64     `json:"telegramId"`
	Email     string     `json:"email"`
	Descr     string     `json:"description"`
	Tag       string     `json:"tag"`
	HwidLimit *int       `json:"hwidDeviceLimit"`
	CreatedAt *time.Time `json:"createdAt"`
	Squads    []struct {
		UUID string `json:"uuid"`
		Name string `json:"name"`
	} `json:"activeInternalSquads"`
	Traffic struct {
		Used     float64    `json:"usedTrafficBytes"`
		Lifetime float64    `json:"lifetimeUsedTrafficBytes"`
		OnlineAt *time.Time `json:"onlineAt"`
		FirstAt  *time.Time `json:"firstConnectedAt"`
		LastNode string     `json:"lastConnectedNodeUuid"`
	} `json:"userTraffic"`
	Deleted bool `json:"deleted,omitempty"` // ours: no longer present in Remnawave
}

type Inbound struct {
	UUID     string  `json:"uuid"`
	Tag      string  `json:"tag"`
	Type     string  `json:"type"`
	Network  string  `json:"network"`
	Security string  `json:"security"`
	Port     float64 `json:"port"`
}

type Node struct {
	UUID         string     `json:"uuid"`
	Name         string     `json:"name"`
	Address      string     `json:"address"`
	IsConnected  bool       `json:"isConnected"`
	IsDisabled   bool       `json:"isDisabled"`
	StatusMsg    string     `json:"lastStatusMessage"`
	StatusChange *time.Time `json:"lastStatusChange"`
	LimitBytes   float64    `json:"trafficLimitBytes"`
	UsedBytes    float64    `json:"trafficUsedBytes"`
	ResetDay     int        `json:"trafficResetDay"`
	Country      string     `json:"countryCode"`
	Multiplier   float64    `json:"consumptionMultiplier"`
	Tags         []string   `json:"tags"`
	IPs          []struct {
		IP string `json:"ip"`
	} `json:"ips"`
	Profile struct {
		Inbounds []Inbound `json:"activeInbounds"`
	} `json:"configProfile"`
	Provider *struct {
		Name string `json:"name"`
	} `json:"provider"`
	System *struct {
		Info struct {
			CPUs        float64 `json:"cpus"`
			CPUModel    string  `json:"cpuModel"`
			MemoryTotal float64 `json:"memoryTotal"`
		} `json:"info"`
		Stats struct {
			MemoryUsed float64   `json:"memoryUsed"`
			Uptime     float64   `json:"uptime"`
			LoadAvg    []float64 `json:"loadAvg"`
			Interface  *struct {
				RxSec float64 `json:"rxBytesPerSec"`
				TxSec float64 `json:"txBytesPerSec"`
				Rx    float64 `json:"rxTotal"`
				Tx    float64 `json:"txTotal"`
			} `json:"interface"`
		} `json:"stats"`
	} `json:"system"`
	Versions *struct {
		Xray string `json:"xray"`
		Node string `json:"node"`
	} `json:"versions"`
	XrayUptime  float64 `json:"xrayUptime"`
	UsersOnline int     `json:"usersOnline"`
}

type Host struct {
	UUID       string   `json:"uuid"`
	Remark     string   `json:"remark"`
	Address    string   `json:"address"`
	Port       int      `json:"port"`
	IsDisabled bool     `json:"isDisabled"`
	IsHidden   bool     `json:"isHidden"`
	Tags       []string `json:"tags"`
	Tag        string   `json:"tag"` // older panels had a single tag
	Inbound    struct {
		UUID string `json:"configProfileInboundUuid"`
	} `json:"inbound"`
	Nodes  []string `json:"nodes"`
	Squads *struct {
		Mode   string   `json:"mode"`
		Squads []string `json:"squads"`
	} `json:"internalSquads"`
	OnNodes []string `json:"onNodes,omitempty"` // ours: nodes resolved from the address
}

type Squad struct {
	UUID     string    `json:"uuid"`
	Name     string    `json:"name"`
	Inbounds []Inbound `json:"inbounds"`
	Info     struct {
		Members int `json:"membersCount"`
	} `json:"info"`
}

type Metric struct {
	NodeUUID string `json:"nodeUuid"`
	In       []struct {
		Tag  string `json:"tag"`
		Up   string `json:"upload"`
		Down string `json:"download"`
	} `json:"inboundsStats"`
	Out []struct {
		Tag  string `json:"tag"`
		Up   string `json:"upload"`
		Down string `json:"download"`
	} `json:"outboundsStats"`
}

type nodeUsage struct {
	Nodes []struct {
		UUID  string `json:"uuid"`
		Users []struct {
			ID    int64   `json:"id"`
			Total float64 `json:"totalBytes"`
		} `json:"users"`
	} `json:"nodes"`
}

// Remote is the connection to one Remnawave panel. Header is an optional extra "Name: value"
// for installs hidden behind a reverse-proxy cookie or API key.
type Remote struct{ URL, Token, Header string }

var httpc = &http.Client{Timeout: 90 * time.Second}

var errNotConfigured = errors.New("панель Remnawave не подключена")

func (r Remote) raw(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	if r.URL == "" || r.Token == "" {
		return nil, errNotConfigured
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.URL+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.HasPrefix(r.URL, "http://") { // direct connection: Remnawave insists on proxy headers
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
	}
	if k, v, ok := strings.Cut(r.Header, ":"); ok {
		req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	resp, err := httpc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	path, _, _ = strings.Cut(path, "?")
	switch {
	case resp.StatusCode == 401:
		return nil, fmt.Errorf("%s: 401, токен не подходит", path)
	case resp.StatusCode == 403:
		return nil, fmt.Errorf("%s: 403, у токена нет прав (scope) на этот запрос", path)
	case resp.StatusCode/100 != 2:
		var e struct{ Message string }
		json.Unmarshal(b, &e)
		return nil, fmt.Errorf("%s: HTTP %d %s", path, resp.StatusCode, e.Message)
	}
	var env struct {
		Response json.RawMessage `json:"response"`
	}
	if json.Unmarshal(b, &env) != nil || env.Response == nil {
		return nil, fmt.Errorf("%s: в ответе не JSON Remnawave (проверь адрес, возможно нужен доп. заголовок)", path)
	}
	return env.Response, nil
}

func call[T any](ctx context.Context, r Remote, method, path string, body any) (T, error) {
	var v T
	raw, err := r.raw(ctx, method, path, body)
	if err == nil {
		if err = json.Unmarshal(raw, &v); err != nil {
			err = fmt.Errorf("%s: неожиданный формат ответа: %w", path, err)
		}
	}
	return v, err
}

func (r Remote) users(ctx context.Context) ([]*User, error) {
	var all []*User
	cursor := ""
	for {
		p := "/api/users/stream?size=1000"
		if cursor != "" {
			p += "&cursor=" + url.QueryEscape(cursor)
		}
		v, err := call[struct {
			Users      []*User `json:"users"`
			NextCursor any     `json:"nextCursor"`
			HasMore    bool    `json:"hasMore"`
		}](ctx, r, "GET", p, nil)
		if err != nil {
			return nil, err
		}
		all = append(all, v.Users...)
		next := ""
		switch c := v.NextCursor.(type) {
		case string:
			next = c
		case float64:
			next = fmt.Sprintf("%.0f", c)
		}
		if !v.HasMore || next == "" || next == cursor {
			return all, nil
		}
		cursor = next
	}
}

// usage returns raw bytes per node and user for one UTC day.
func (r Remote) usage(ctx context.Context, day int64, nodes []string) (nodeUsage, error) {
	d := time.Unix(day*86400, 0).UTC().Format(time.DateOnly)
	return call[nodeUsage](ctx, r, "POST", "/api/bandwidth-stats/nodes/usage?start="+d+"&end="+d, map[string]any{"nodesUuids": nodes})
}
