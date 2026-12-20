package main

// Telegram: backups and daily reports, each in its own forum topic.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	tgBase = "https://api.telegram.org"
	tgPart = int64(45 << 20) // bots may send files up to 50 MB
	tgHTTP = &http.Client{Timeout: 10 * time.Minute}
)

var tgTopics = []struct{ key, name string }{
	{"day", "Сводка дня"}, {"long", "Долгие сессии"}, {"cost", "Дорогие сессии"}, {"backup", "Бекапы"},
}

// tg calls a bot method. The token is part of the address, so errors must never carry the address.
func tg[T any](ctx context.Context, token, method string, fields map[string]string, name string, file *io.SectionReader) (T, error) {
	type reply struct {
		Ok          bool   `json:"ok"`
		Result      T      `json:"result"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	var none T
	var head bytes.Buffer
	form := multipart.NewWriter(&head)
	for k, v := range fields {
		form.WriteField(k, v)
	}
	if file != nil {
		form.CreateFormFile("document", name)
	}
	cut := head.Len()
	form.Close()
	for try := 0; ; try++ {
		var body io.Reader = bytes.NewReader(head.Bytes())
		size := int64(head.Len())
		if file != nil {
			file.Seek(0, io.SeekStart)
			body = io.MultiReader(bytes.NewReader(head.Bytes()[:cut]), file, bytes.NewReader(head.Bytes()[cut:]))
			size += file.Size()
		}
		req, err := http.NewRequestWithContext(ctx, "POST", tgBase+"/bot"+token+"/"+method, body)
		if err != nil {
			return none, errors.New("неверный токен бота")
		}
		req.ContentLength = size
		req.Header.Set("Content-Type", form.FormDataContentType())
		resp, err := tgHTTP.Do(req)
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			return none, fmt.Errorf("Telegram не отвечает: %w", err)
		}
		var out reply
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out)
		resp.Body.Close()
		if err != nil {
			return none, errors.New("Telegram ответил непонятно")
		}
		if out.Ok {
			return out.Result, nil
		}
		if n := out.Parameters.RetryAfter; n > 0 && n <= 60 && try < 3 {
			select {
			case <-ctx.Done():
				return none, ctx.Err()
			case <-time.After(time.Duration(n) * time.Second):
				continue
			}
		}
		return none, errors.New(tgError(out.Description))
	}
}

func tgError(s string) string {
	for k, v := range map[string]string{
		"Unauthorized":      "токен бота не подходит",
		"Not Found":         "токен бота не подходит",
		"chat not found":    "чат не найден: добавь бота в группу и проверь ID",
		"not enough rights": "боту не хватает прав: сделай его админом с правом управлять темами",
		"kicked":            "бота удалили из группы",
		"not a member":      "бота нет в этой группе",
		"thread not found":  "тему удалили: сохрани настройки Telegram ещё раз, я создам новую",
	} {
		if strings.Contains(s, k) {
			return v
		}
	}
	return s
}

func (a *App) topics() map[string]string {
	m := map[string]string{}
	json.Unmarshal([]byte(a.get("tg_topics")), &m)
	return m
}

// post sends a message or a file to a topic, quietly: it happens at night.
func (a *App) post(ctx context.Context, topic, method string, f map[string]string, name string, file *io.SectionReader) error {
	f["chat_id"], f["disable_notification"] = a.get("tg_chat"), "true"
	topics := a.topics()
	if t := topics[topic]; t != "" {
		f["message_thread_id"] = t
	}
	_, err := tg[json.RawMessage](ctx, a.get("tg_token"), method, f, name, file)
	if err != nil && strings.HasPrefix(err.Error(), "тему удалили") {
		delete(topics, topic)
		b, _ := json.Marshal(topics)
		set(a.db, "tg_topics", string(b))
	}
	return err
}

func (a *App) say(ctx context.Context, topic, text string) error {
	return a.post(ctx, topic, "sendMessage", map[string]string{"text": text, "parse_mode": "HTML", "link_preview_options": `{"is_disabled":true}`}, "", nil)
}

// sendFile sends a file to the backup topic, in parts when it is too big for a bot.
func (a *App) sendFile(ctx context.Context, path, name, caption string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	parts := max(1, (info.Size()+tgPart-1)/tgPart)
	for i := range parts {
		n, text := name, caption
		if parts > 1 {
			n, text = fmt.Sprintf("%s.%03d", name, i+1), fmt.Sprintf("%s, часть %d из %d", caption, i+1, parts)
		}
		chunk := io.NewSectionReader(in, i*tgPart, min(tgPart, info.Size()-i*tgPart))
		if err := a.post(ctx, "backup", "sendDocument", map[string]string{"caption": text}, n, chunk); err != nil {
			return err
		}
	}
	return nil
}

type tgChat struct {
	ID      int64  `json:"id"`
	Type    string `json:"type"`
	Title   string `json:"title"`
	IsForum bool   `json:"is_forum"`
}

// findChat looks for the group the bot was added to last, so that nobody has to hunt for its ID.
func findChat(ctx context.Context, token string) (string, error) {
	type event struct {
		Chat tgChat `json:"chat"`
	}
	list, err := tg[[]struct {
		Message *event `json:"message"`
		Member  *event `json:"my_chat_member"`
	}](ctx, token, "getUpdates", map[string]string{"allowed_updates": `["message","my_chat_member"]`}, "", nil)
	if err != nil {
		return "", err
	}
	for _, u := range slices.Backward(list) {
		for _, e := range []*event{u.Member, u.Message} {
			if e != nil && strings.HasSuffix(e.Chat.Type, "group") {
				return strconv.FormatInt(e.Chat.ID, 10), nil
			}
		}
	}
	return "", errors.New("не вижу группу: добавь бота в группу, напиши там /start и попробуй ещё раз, или впиши ID группы")
}

// connectTelegram checks the bot and the chat, and makes the topics that are not there yet.
func (a *App) connectTelegram(ctx context.Context, token, chat string) (note string, err error) {
	if chat == "" {
		if chat, err = findChat(ctx, token); err != nil {
			return "", err
		}
	}
	c, err := tg[tgChat](ctx, token, "getChat", map[string]string{"chat_id": chat}, "", nil)
	if err != nil {
		return "", err
	}
	id, topics := strconv.FormatInt(c.ID, 10), map[string]string{}
	if c.IsForum {
		if a.get("tg_chat") == id {
			topics = a.topics()
		}
		for _, t := range tgTopics {
			if topics[t.key] != "" {
				continue
			}
			r, err := tg[struct {
				ID int64 `json:"message_thread_id"`
			}](ctx, token, "createForumTopic", map[string]string{"chat_id": id, "name": t.name}, "", nil)
			if err != nil {
				return "", err
			}
			topics[t.key] = strconv.FormatInt(r.ID, 10)
		}
		note = "Готово: темы созданы в группе «" + c.Title + "»"
	} else {
		note = "Подключено, но в этом чате темы выключены, поэтому всё придёт в общий чат. Включи темы в настройках группы и сохрани ещё раз"
	}
	b, _ := json.Marshal(topics)
	for k, v := range map[string]string{"tg_token": token, "tg_chat": id, "tg_topics": string(b), "tg_title": c.Title, "tg_retry": "0"} {
		if err := set(a.db, k, v); err != nil {
			return "", err
		}
	}
	return note, a.say(ctx, "day", "RTP подключён. Каждую ночь сюда придут сводка дня, топы сессий и бекап.")
}

func (a *App) saveTelegram(w http.ResponseWriter, r *http.Request) {
	if !a.loggedIn(r) {
		fail(w, 401, "Нужен вход")
		return
	}
	var in struct {
		Token, Chat string
		Off         bool
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		fail(w, 400, "Неверный запрос")
		return
	}
	if in.Off {
		if _, err := a.db.Exec("DELETE FROM kv WHERE substr(k,1,3)='tg_'"); err != nil {
			fail(w, 500, err.Error())
			return
		}
		writeJSON(w, r, map[string]string{"note": "Telegram отключён"})
		return
	}
	token, chat := strings.TrimSpace(in.Token), strings.TrimSpace(in.Chat)
	if token == "" {
		token = a.get("tg_token")
	}
	bad := strings.ContainsFunc(token, func(c rune) bool {
		return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == ':' || c == '_' || c == '-')
	})
	if bad || !strings.Contains(token, ":") {
		fail(w, 400, "Нужен токен бота от @BotFather")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	note, err := a.connectTelegram(ctx, token, chat)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	writeJSON(w, r, map[string]string{"note": note})
}

// sendNow is the button in the settings: the reports so far today and a full backup.
func (a *App) sendNow(w http.ResponseWriter, r *http.Request) {
	if !a.loggedIn(r) {
		fail(w, 401, "Нужен вход")
		return
	}
	if a.get("tg_token") == "" {
		fail(w, 400, "Сначала подключи Telegram")
		return
	}
	if !a.jobMu.TryLock() {
		fail(w, 409, "Уже отправляю, подожди минуту")
		return
	}
	go func() {
		defer a.jobMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		path, today := filepath.Join(dataDir, "full.db.gz"), time.Now().Unix()/86400
		defer os.Remove(path)
		err := a.sendReports(ctx, today)
		if err == nil {
			err = a.writeBackup(ctx, path, 0)
		}
		if err == nil {
			err = a.sendFile(ctx, path, "rtp-full-"+dayName(today)+".db.gz", "Полный бекап")
		}
		if err != nil {
			a.jobFailed("Telegram", err)
			return
		}
		set(a.db, "job_err", "")
	}()
	writeJSON(w, r, map[string]string{"note": "Отправляю отчёты и полный бекап, это займёт пару минут"})
}

func (a *App) jobFailed(what string, err error) {
	log.Print(what, ": ", err)
	set(a.db, "job_err", what+": "+err.Error())
}

func (a *App) telegramStatus() map[string]any {
	last := ""
	if d := a.getInt("tg_day"); d > 0 {
		last = dayName(d)
	}
	return map[string]any{"on": a.get("tg_token") != "", "chat": a.get("tg_chat"), "title": a.get("tg_title"), "topics": len(a.topics()), "last": last}
}

func (a *App) sendDay(ctx context.Context, day int64, file string) error {
	if a.getInt("tg_reports") < day {
		if err := a.sendReports(ctx, day); err != nil {
			return err
		}
		set(a.db, "tg_reports", fmt.Sprint(day))
	}
	return a.sendFile(ctx, file, filepath.Base(file), "Бекап за "+dayName(day))
}

func (a *App) sendReports(ctx context.Context, day int64) error {
	sum, err := a.dayReport(day)
	if err != nil {
		return err
	}
	w := window{From: day * 86400, To: (day + 1) * 86400}
	long, err := a.topSessionsIn(w, "long")
	if err != nil {
		return err
	}
	cost, err := a.topSessionsIn(w, "cost")
	if err != nil {
		return err
	}
	for _, m := range []struct{ topic, text string }{
		{"day", sum},
		{"long", sessionReport("Самые долгие сессии за "+dayName(day), long.Rows, true)},
		{"cost", sessionReport("Самые дорогие сессии за "+dayName(day), cost.Rows, false)},
	} {
		if err := a.say(ctx, m.topic, m.text); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) dayReport(day int64) (string, error) {
	whole := func(day int64) window {
		return window{From: day * 86400, To: (day + 1) * 86400, Daily: true, Step: 86400, frac: 1}
	}
	rows, err := a.rows(whole(day), false)
	if err != nil {
		return "", err
	}
	before, err := a.rows(whole(day-1), false)
	if err != nil {
		return "", err
	}
	d := a.snapshot()
	split := d.splitter()
	total, lte, prev, users, nodes := 0.0, 0.0, 0.0, map[int64]float64{}, map[int64]float64{}
	for _, r := range rows {
		total += r.b
		lte += r.b * split(r.user, r.node).lte
		users[r.user] += r.b
		nodes[r.node] += r.b
	}
	for _, r := range before {
		prev += r.b
	}
	var s strings.Builder
	fmt.Fprintf(&s, "<b>Сводка за %s</b> (сутки UTC)\n\nТрафик: <b>%s</b>", dayName(day), sizeText(total))
	if prev > 0 && day < time.Now().Unix()/86400 {
		fmt.Fprintf(&s, " (%+.0f%% к прошлому дню)", (total-prev)/prev*100)
	}
	fmt.Fprintf(&s, "\nОбходы (LTE): <b>%s</b>, %.0f%%\nКачали: <b>%d</b> юзеров\n\n<b>Топ юзеров</b>\n", sizeText(lte), lte/max(total, 1)*100, len(users))
	for i, u := range topOf(users, 10) {
		fmt.Fprintf(&s, "%d. %s: %s\n", i+1, html.EscapeString(d.userName(u)), sizeText(users[u]))
	}
	s.WriteString("\n<b>Топ нод</b>\n")
	for i, n := range topOf(nodes, 5) {
		fmt.Fprintf(&s, "%d. %s: %s\n", i+1, html.EscapeString(d.nodeName[n].Name), sizeText(nodes[n]))
	}
	return s.String(), nil
}

func sessionReport(title string, rows []sessionRow, long bool) string {
	var s strings.Builder
	fmt.Fprintf(&s, "<b>%s</b>\n\n", title)
	if len(rows) == 0 {
		s.WriteString("Таких не было")
	}
	for i, r := range rows[:min(len(rows), 15)] {
		first, second := spanText(r.End-r.Start), sizeText(float64(r.Bytes))
		if !long {
			first, second = second, first
		}
		fmt.Fprintf(&s, "%d. %s: <b>%s</b>, %s, в среднем %s", i+1, html.EscapeString(r.Name), first, second, rateText(r.Avg))
		if r.SteadySecs >= 1800 {
			fmt.Fprintf(&s, ", ровно %s держал %s", rateText(r.SteadyRate), spanText(r.SteadySecs))
		}
		s.WriteString("\n")
	}
	return s.String()
}

func topOf(m map[int64]float64, n int) []int64 {
	keys := make([]int64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y int64) int { return cmp.Or(cmp.Compare(m[y], m[x]), cmp.Compare(x, y)) })
	return keys[:min(len(keys), n)]
}

// short prints a number with 3 digits or so: 1023, 98,4, 1,27.
func short(v float64) string {
	p := 0
	if v < 10 {
		p = 2
	} else if v < 100 {
		p = 1
	}
	return strings.Replace(strconv.FormatFloat(v, 'f', p, 64), ".", ",", 1)
}

func sizeText(b float64) string {
	i := 0
	for ; b >= 1024 && i < 5; i++ {
		b /= 1024
	}
	return short(b) + " " + []string{"Б", "КБ", "МБ", "ГБ", "ТБ", "ПБ"}[i]
}

func rateText(b float64) string {
	if b *= 8 / 1e6; b >= 1000 {
		return short(b/1000) + " Гбит/с"
	}
	return short(b) + " Мбит/с"
}

func spanText(s int64) string {
	if s >= 172800 {
		return fmt.Sprintf("%d дн %d ч", s/86400, s%86400/3600)
	}
	if s < 3600 {
		return fmt.Sprintf("%d мин", s/60)
	}
	return fmt.Sprintf("%d ч %d мин", s/3600, s%3600/60)
}
