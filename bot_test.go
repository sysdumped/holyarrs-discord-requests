package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

// fakeHolyArrs answers the routes the bot uses.
type fakeHolyArrs struct {
	mu         sync.Mutex
	linkedTo   int64
	asks       []map[string]any
	askUser    []string
	askStatus  int
	askBody    map[string]any
	movieTID   int64 // title_id the movie lookup reports
	movieAsk   *askBrief
	searchDown bool  // the metadata server is slow: lookups answer 503
	pending    int   // artist lookups answered "pending" before the result
	artistTID  int64 // title_id the artist lookup reports
}

func (f *fakeHolyArrs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer tok" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	js := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/api/v1/titles/lookup" && f.searchDown:
		js(503, map[string]any{"error": "The metadata server is slow right now. This comes back on its own."})
	case r.URL.Path == "/api/v1/titles/lookup":
		js(200, map[string]any{"movies": []any{
			map[string]any{"name": "Heat", "year": 1995, "overview": "A heist.", "ids": map[string]string{"tmdb": "949"},
				"poster": "https://image.tmdb.org/p.jpg", "title_id": f.movieTID, "ask": f.movieAsk},
			map[string]any{"name": "No id", "ids": map[string]string{}},
		}})
	case r.URL.Path == "/api/v1/shows/lookup":
		js(200, map[string]any{"shows": []any{
			map[string]any{"name": "The Wire", "year": 2002, "ids": map[string]string{"tvdb": "79126", "tmdb": "1438"}},
		}})
	case r.URL.Path == "/api/v1/artists/lookup":
		if f.pending > 0 {
			f.pending--
			js(200, map[string]any{"artists": []any{}, "pending": true})
			return
		}
		a := map[string]any{"mbid": "aaaaaaaa-0000-0000-0000-000000000001", "name": "Watain", "disambiguation": "Swedish black metal",
			"image": "/api/v1/music/art/x", "title_id": f.artistTID}
		if q.Get("albums") == "true" {
			a["ask_albums"] = []any{
				map[string]any{"mbid": "bbbbbbbb-0000-0000-0000-000000000001", "name": "Lawless Darkness", "type": "Album", "release_date": "2010-06-07"},
				map[string]any{"mbid": "bbbbbbbb-0000-0000-0000-000000000002", "name": "Kept One", "type": "Album", "kept": true},
			}
		}
		js(200, map[string]any{"artists": []any{a}})
	case r.URL.Path == "/api/v1/asks" && r.Method == "POST":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.asks = append(f.asks, in)
		f.askUser = append(f.askUser, r.Header.Get("X-Holyarrs-For-User"))
		if f.askStatus != 0 {
			js(f.askStatus, f.askBody)
			return
		}
		js(201, map[string]any{"ask": map[string]any{"id": 7, "state": "approved", "state_label": "Approved"}, "joined": false, "already": false})
	case r.URL.Path == "/api/v1/plugin-hooks/links":
		var links []any
		if f.linkedTo > 0 {
			links = append(links, map[string]any{"user_id": f.linkedTo, "external": "Discord bot"})
		}
		js(200, map[string]any{"links": links})
	case r.URL.Path == "/api/v1/plugin-hooks/link":
		js(200, map[string]any{"code": "ABC-123", "expires": time.Now().Add(10 * time.Minute)})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// fakeDiscord records what the bot answers.
type fakeDiscord struct {
	mu        sync.Mutex
	responses []*discordgo.InteractionResponse
	edits     []*discordgo.WebhookEdit
	sent      []*discordgo.MessageSend
	sentTo    []string
}

func (d *fakeDiscord) InteractionRespond(_ *discordgo.Interaction, r *discordgo.InteractionResponse, _ ...discordgo.RequestOption) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.responses = append(d.responses, r)
	return nil
}

func (d *fakeDiscord) InteractionResponseEdit(_ *discordgo.Interaction, e *discordgo.WebhookEdit, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.edits = append(d.edits, e)
	return &discordgo.Message{}, nil
}

func (d *fakeDiscord) ChannelMessageSendComplex(ch string, m *discordgo.MessageSend, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, m)
	d.sentTo = append(d.sentTo, ch)
	return &discordgo.Message{}, nil
}

func (d *fakeDiscord) last(t *testing.T) *discordgo.WebhookEdit {
	t.Helper()
	if len(d.edits) == 0 {
		t.Fatal("no answer")
	}
	return d.edits[len(d.edits)-1]
}

func newTestBot(t *testing.T, f *fakeHolyArrs, cfg config) (*bot, *fakeDiscord) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	st, _ := openStore(filepath.Join(t.TempDir(), "requests.json"))
	if cfg.Language == "" {
		cfg.Language = "en"
	}
	b := newBot(cfg, newHolyArrs(srv.URL, "tok"), st, log.New(io.Discard, "", 0))
	return b, &fakeDiscord{}
}

func command(name, value string, user, channel string, roles ...string) *discordgo.Interaction {
	data := discordgo.ApplicationCommandInteractionData{Name: name}
	if value != "" {
		data.Options = []*discordgo.ApplicationCommandInteractionDataOption{{Name: "title", Type: discordgo.ApplicationCommandOptionString, Value: value}}
	}
	return &discordgo.Interaction{Type: discordgo.InteractionApplicationCommand, Data: data, ChannelID: channel,
		Member: &discordgo.Member{User: &discordgo.User{ID: user}, Roles: roles}}
}

func pick(customID, value, user, channel string) *discordgo.Interaction {
	data := discordgo.MessageComponentInteractionData{CustomID: customID}
	if value != "" {
		data.Values = []string{value}
	}
	return &discordgo.Interaction{Type: discordgo.InteractionMessageComponent, Data: data, ChannelID: channel,
		Member: &discordgo.Member{User: &discordgo.User{ID: user}}}
}

func menuOf(t *testing.T, e *discordgo.WebhookEdit) discordgo.SelectMenu {
	t.Helper()
	comps := *e.Components
	if len(comps) == 0 {
		t.Fatalf("no menu in %q", *e.Content)
	}
	return comps[0].(discordgo.ActionsRow).Components[0].(discordgo.SelectMenu)
}

func TestMovieSearchPickAndRequest(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4}
	b, d := newTestBot(t, f, config{})
	b.handle(d, command("movie", "heat", "u1", "c1"))
	if d.responses[0].Data.Flags&discordgo.MessageFlagsEphemeral == 0 {
		t.Error("the search answer is not private")
	}
	m := menuOf(t, d.last(t))
	if len(m.Options) != 1 || m.Options[0].Value != "tmdb:949" || m.Options[0].Label != "Heat (1995)" {
		t.Fatalf("menu %+v", m.Options)
	}

	b.handle(d, pick("pick:movie", "tmdb:949", "u1", "c1"))
	e := d.last(t)
	btn := (*e.Components)[0].(discordgo.ActionsRow).Components[0].(discordgo.Button)
	if btn.CustomID != "ask:movie:tmdb:949" || btn.Disabled || (*e.Embeds)[0].Thumbnail == nil {
		t.Fatalf("card %+v %+v", btn, (*e.Embeds)[0])
	}

	b.handle(d, pick("ask:movie:tmdb:949", "", "u1", "c1"))
	if !strings.Contains(*d.last(t).Content, "Requested **Heat (1995)**: Approved") {
		t.Fatalf("answer %q", *d.last(t).Content)
	}
	if len(f.asks) != 1 || f.asks[0]["id"] != "tmdb:949" || f.asks[0]["kind"] != "movie" || f.askUser[0] != "4" {
		t.Fatalf("ask %v as %v", f.asks, f.askUser)
	}
	if mine := b.st.mine("u1", 10); len(mine) != 1 || mine[0].AskID != 7 || mine[0].Channel != "c1" {
		t.Fatalf("tracked %+v", mine)
	}
}

func TestShowRefPrefersTMDB(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4}
	b, d := newTestBot(t, f, config{})
	b.handle(d, command("show", "wire", "u1", "c1"))
	if m := menuOf(t, d.last(t)); m.Options[0].Value != "tmdb:1438" {
		t.Fatalf("show ref %q", m.Options[0].Value)
	}
}

func TestButtonOffWhenInLibraryOrAsked(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4, movieTID: 12}
	b, d := newTestBot(t, f, config{})
	b.handle(d, pick("pick:movie", "tmdb:949", "u1", "c1"))
	if len(*d.last(t).Components) != 0 {
		t.Error("a title in the library can be requested")
	}
	f.movieTID, f.movieAsk = 0, &askBrief{ID: 3, State: "asked", StateLabel: "Waiting for approval"}
	b.handle(d, pick("pick:movie", "tmdb:949", "u1", "c1"))
	e := d.last(t)
	if len(*e.Components) != 0 || !strings.Contains((*e.Embeds)[0].Fields[0].Value, "Waiting for approval") {
		t.Errorf("an asked title: %+v %q", *e.Components, (*e.Embeds)[0].Fields[0].Value)
	}
}

func TestRequestErrors(t *testing.T) {
	cases := []struct {
		status int
		body   map[string]any
		want   string
	}{
		{409, map[string]any{"error": "already in the library", "title_id": 3}, "Already in the library"},
		{429, map[string]any{"error": "limit", "retry_at": "2026-12-12T10:00:00Z"}, "<t:1797069600:f>"},
		{403, map[string]any{"error": "this acts for a person: send X-Holyarrs-For-User for someone who linked this plugin"}, "not linked"},
		{403, map[string]any{"error": "that person may not do this"}, "refused the request: that person may not do this"},
	}
	for _, c := range cases {
		f := &fakeHolyArrs{linkedTo: 4, askStatus: c.status, askBody: c.body}
		b, d := newTestBot(t, f, config{})
		b.handle(d, pick("ask:movie:tmdb:949", "", "u1", "c1"))
		if got := *d.last(t).Content; !strings.Contains(got, c.want) {
			t.Errorf("%d: %q does not say %q", c.status, got, c.want)
		}
		if len(b.st.mine("u1", 10)) != 0 {
			t.Errorf("%d: a refused request was kept", c.status)
		}
	}
}

func TestNotLinkedSaysHowToLink(t *testing.T) {
	f := &fakeHolyArrs{}
	b, d := newTestBot(t, f, config{})
	b.handle(d, pick("ask:movie:tmdb:949", "", "u1", "c1"))
	if !strings.Contains(*d.last(t).Content, "/link") || len(f.asks) != 0 {
		t.Fatalf("%q, asks %v", *d.last(t).Content, f.asks)
	}
	// Only server managers get the code.
	i := command("link", "", "u1", "c1")
	b.handle(d, i)
	if !strings.Contains(*d.last(t).Content, "Only server managers") {
		t.Fatalf("%q", *d.last(t).Content)
	}
	i.Member.Permissions = discordgo.PermissionManageGuild
	b.handle(d, i)
	if !strings.Contains(*d.last(t).Content, "ABC-123") {
		t.Fatalf("%q", *d.last(t).Content)
	}
}

func TestChannelAndRole(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4}
	b, d := newTestBot(t, f, config{Channel: "c9", Role: "r1"})
	b.handle(d, command("movie", "heat", "u1", "c1", "r1"))
	if r := d.responses[0]; !strings.Contains(r.Data.Content, "<#c9>") || r.Data.Flags&discordgo.MessageFlagsEphemeral == 0 {
		t.Fatalf("other channel: %+v", r.Data)
	}
	b.handle(d, command("movie", "heat", "u1", "c9"))
	if r := d.responses[1]; !strings.Contains(r.Data.Content, "<@&r1>") {
		t.Fatalf("no role: %+v", r.Data)
	}
	b.handle(d, command("movie", "heat", "u1", "c9", "r1"))
	if len(d.edits) != 1 {
		t.Fatal("an allowed search got no results")
	}
}

func TestMusicAlbumRequest(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4, pending: 1}
	b, d := newTestBot(t, f, config{})
	b.h.client.Timeout = 10 * time.Second
	began := time.Now()
	b.handle(d, command("music", "watain", "u1", "c1"))
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("one pending answer took %s; the next answer was not read as final", took)
	}
	m := menuOf(t, d.last(t))
	ref := "mbid:aaaaaaaa-0000-0000-0000-000000000001"
	if len(m.Options) != 1 || m.Options[0].Value != ref || !strings.Contains(m.Options[0].Description, "Swedish") {
		t.Fatalf("artists %+v", m.Options)
	}
	b.handle(d, pick("pick:artist", ref, "u1", "c1"))
	e := d.last(t)
	m = menuOf(t, e)
	if m.CustomID != "album:"+ref || len(m.Options) != 2 || m.Options[0].Value != "all" || m.Options[1].Label != "Lawless Darkness (2010)" {
		t.Fatalf("albums %+v", m.Options)
	}
	if (*e.Embeds)[0].Thumbnail != nil {
		t.Error("a local picture link was given to Discord")
	}
	b.handle(d, pick("album:"+ref, "bbbbbbbb-0000-0000-0000-000000000001", "u1", "c1"))
	if len(f.asks) != 1 || f.asks[0]["kind"] != "artist" || f.asks[0]["id"] != ref {
		t.Fatalf("ask %v", f.asks)
	}
	if al, _ := f.asks[0]["albums"].([]any); len(al) != 1 || al[0] != "bbbbbbbb-0000-0000-0000-000000000001" {
		t.Fatalf("albums asked %v", f.asks[0]["albums"])
	}
	b.handle(d, pick("album:"+ref, "all", "u1", "c1"))
	if _, has := f.asks[1]["albums"]; has {
		t.Fatalf("the whole artist was asked with albums: %v", f.asks[1])
	}
}

func TestAvailableAlert(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4}
	b, d := newTestBot(t, f, config{Notify: true})
	b.handle(d, pick("ask:movie:tmdb:949", "", "u1", "c1"))
	// Another title is available: nothing to say, but the title id is learned.
	f.movieTID = 12
	b.onAvailable(context.Background(), d, 99)
	if len(d.sent) != 0 {
		t.Fatal("told about another title")
	}
	b.onAvailable(context.Background(), d, 12)
	if len(d.sent) != 1 || d.sentTo[0] != "c1" || !strings.Contains(d.sent[0].Content, "<@u1> **Heat (1995)** is now available") {
		t.Fatalf("alert %+v to %v", d.sent, d.sentTo)
	}
	if u := d.sent[0].AllowedMentions.Users; len(u) != 1 || u[0] != "u1" {
		t.Errorf("mentions %v", u)
	}
	b.onAvailable(context.Background(), d, 12)
	if len(d.sent) != 1 {
		t.Error("told twice")
	}
	b.handle(d, command("requests", "", "u1", "c1"))
	if !strings.Contains(*d.last(t).Content, "Heat (1995)**: available") {
		t.Fatalf("%q", *d.last(t).Content)
	}
}

func TestAlertsGoToTheSetChannel(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4, movieTID: 0}
	b, d := newTestBot(t, f, config{Notify: true, Channel: "c9"})
	b.handle(d, pick("ask:movie:tmdb:949", "", "u1", "c9"))
	f.movieTID = 12
	b.onAvailable(context.Background(), d, 12)
	if len(d.sentTo) != 1 || d.sentTo[0] != "c9" {
		t.Fatalf("sent to %v", d.sentTo)
	}
}

func TestItalianCommands(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4}
	b, d := newTestBot(t, f, config{Language: "it"})
	var names []string
	for _, c := range b.commands() {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "film,serie,musica,richieste,collega" {
		t.Fatalf("commands %v", names)
	}
	b.handle(d, command("film", "heat", "u1", "c1"))
	if !strings.Contains(*d.last(t).Content, "Risultati per **heat**") {
		t.Fatalf("%q", *d.last(t).Content)
	}
}

func TestCommandsAreValidForDiscord(t *testing.T) {
	for _, lang := range []string{"en", "it"} {
		b := &bot{t: tr(lang)}
		for _, c := range b.commands() {
			if len(c.Name) > 32 || strings.ToLower(c.Name) != c.Name || len(c.Description) > 100 || c.Description == "" {
				t.Errorf("%s: bad command %q (%q)", lang, c.Name, c.Description)
			}
			for _, o := range c.Options {
				if len(o.Name) > 32 || strings.ToLower(o.Name) != o.Name || len(o.Description) > 100 {
					t.Errorf("%s: bad option %q", lang, o.Name)
				}
			}
		}
	}
	for k := range texts["en"] {
		if _, ok := texts["it"][k]; !ok {
			t.Errorf("no Italian for %s", k)
		}
	}
}

func TestEventsHook(t *testing.T) {
	sent := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/plugin-hooks/events" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if sent {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		sent = true
		json.NewEncoder(w).Encode(map[string]any{"id": "j1", "op": "event", "payload": map[string]any{"topic": "event", "kind": "ask_available", "title_id": 12}})
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan event, 1)
	e := newEvents(srv.URL, "tok", log.New(io.Discard, "", 0))
	go e.run(ctx, func(ev event) { got <- ev })
	select {
	case ev := <-got:
		if ev.Kind != "ask_available" || ev.TitleID != 12 {
			t.Fatalf("%+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
}

func TestConfig(t *testing.T) {
	env := map[string]string{
		"HOLYARRS_PLUGIN_SETTING_DISCORD_TOKEN": "x",
		"HOLYARRS_PLUGIN_SETTING_CHANNEL_ID":    "#general",
		"HOLYARRS_PLUGIN_SETTING_ROLE_ID":       "123",
		"HOLYARRS_PLUGIN_SETTING_NOTIFY":        "false",
		"HOLYARRS_PLUGIN_SETTING_LANGUAGE":      "it",
	}
	c, problems := loadConfig(func(k string) string { return env[k] })
	if c.Channel != "" || c.Role != "123" || c.Notify || c.Language != "it" || len(problems) != 1 {
		t.Fatalf("%+v %v", c, problems)
	}
}

func TestDiscordIDs(t *testing.T) {
	for in, want := range map[string]string{
		"123456789012345678":      "123456789012345678",
		" <#123456789012345678> ": "123456789012345678",
		"<@&222>":                 "222",
		"https://discord.com/channels/111111111111111111/222222222222222222":  "222222222222222222",
		"https://discord.com/channels/111111111111111111/222222222222222222/": "222222222222222222",
		"#requests": "",
		"general":   "",
	} {
		if got := discordID(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

type fakeCommands struct {
	global       []*discordgo.ApplicationCommand
	globalWrites int
	byGuild      map[string][]*discordgo.ApplicationCommand
	overwritten  []string
}

func (f *fakeCommands) ApplicationCommands(_, g string, _ ...discordgo.RequestOption) ([]*discordgo.ApplicationCommand, error) {
	if g == "" {
		return f.global, nil
	}
	return f.byGuild[g], nil
}

func (f *fakeCommands) ApplicationCommandBulkOverwrite(_, g string, cmds []*discordgo.ApplicationCommand, _ ...discordgo.RequestOption) ([]*discordgo.ApplicationCommand, error) {
	if g == "" {
		f.global = cmds
		f.globalWrites++
		return cmds, nil
	}
	if len(cmds) != 0 {
		panic("a server's commands may only be cleared")
	}
	f.overwritten = append(f.overwritten, g)
	f.byGuild[g] = nil
	return nil, nil
}

func TestClearsOldServerCommands(t *testing.T) {
	b, _ := newTestBot(t, &fakeHolyArrs{}, config{})
	f := &fakeCommands{byGuild: map[string][]*discordgo.ApplicationCommand{
		"g1": {{Name: "request"}, {Name: "ping"}},
		"g2": nil,
	}}
	b.clearServerCommands(f, "app", []string{"g1", "g2"})
	if len(f.overwritten) != 1 || f.overwritten[0] != "g1" {
		t.Fatalf("cleared %v", f.overwritten)
	}
	b.clearServerCommands(f, "app", []string{"g1", "g2"})
	if len(f.overwritten) != 1 {
		t.Fatal("a server with no old commands was written to")
	}
}

func TestDebugLoggerHidesToken(t *testing.T) {
	var out strings.Builder
	lg := debugLogger(log.New(&out, "", 0), "MTI.secret.token")
	lg(0, 0, "Identify Packet: %#v", map[string]string{"token": "MTI.secret.token"})
	lg(0, 0, "%s", strings.Repeat("x", 2000))
	if strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), "[token]") || !strings.Contains(out.String(), "[cut]") {
		t.Fatalf("%q", out.String())
	}
}

func TestCommandsWrittenOnlyWhenChanged(t *testing.T) {
	b, _ := newTestBot(t, &fakeHolyArrs{}, config{})
	f := &fakeCommands{byGuild: map[string][]*discordgo.ApplicationCommand{}}
	for i := 0; i < 3; i++ {
		if err := b.setCommands(f, "app"); err != nil {
			t.Fatal(err)
		}
	}
	if f.globalWrites != 1 {
		t.Fatalf("written %d times", f.globalWrites)
	}
	b.t = "it"
	b.setCommands(f, "app")
	if f.globalWrites != 2 || f.global[0].Name != "film" {
		t.Fatalf("a language change was not written: %d %s", f.globalWrites, f.global[0].Name)
	}
}

func TestSearchDownSaysTryLater(t *testing.T) {
	b, d := newTestBot(t, &fakeHolyArrs{linkedTo: 4, searchDown: true}, config{Language: "it"})
	b.handle(d, command("film", "heat", "u1", "c1"))
	if got := *d.last(t).Content; !strings.Contains(got, "Riprova tra qualche minuto") {
		t.Fatalf("%q", got)
	}
}

func TestStalled(t *testing.T) {
	now := time.Now()
	if stalled(true, now.Add(-50*time.Second), now) || stalled(false, now.Add(-5*time.Minute), now) || stalled(true, time.Time{}, now) {
		t.Error("a live, closed or new connection counted as stalled")
	}
	if !stalled(true, now.Add(-2*time.Minute), now) {
		t.Error("two minutes without an answer did not count as stalled")
	}
}

func TestInLibraryOffersNothing(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4, artistTID: 30}
	b, d := newTestBot(t, f, config{})
	ref := "mbid:aaaaaaaa-0000-0000-0000-000000000001"
	b.handle(d, pick("pick:artist", ref, "u1", "c1"))
	e := d.last(t)
	if len(*e.Components) != 0 || !strings.Contains((*e.Embeds)[0].Fields[0].Value, "Already in the library") {
		t.Fatalf("an artist in the library offered a menu: %+v %q", *e.Components, (*e.Embeds)[0].Fields[0].Value)
	}
	// An old menu can't ask for it either: neither everything nor one album.
	for _, v := range []string{"all", "bbbbbbbb-0000-0000-0000-000000000001"} {
		b.handle(d, pick("album:"+ref, v, "u1", "c1"))
		if !strings.Contains(*d.last(t).Content, "is already in the library") {
			t.Fatalf("%s: %q", v, *d.last(t).Content)
		}
	}
	f.movieTID = 12
	b.handle(d, pick("pick:movie", "tmdb:949", "u1", "c1"))
	if len(*d.last(t).Components) != 0 {
		t.Fatal("a movie in the library offered a button")
	}
	b.handle(d, pick("ask:movie:tmdb:949", "", "u1", "c1"))
	if len(f.asks) != 0 || !strings.Contains(*d.last(t).Content, "Heat (1995)** is already in the library") {
		t.Fatalf("asked %v: %q", f.asks, *d.last(t).Content)
	}
}

func TestInLibraryWinsOverOpenRequest(t *testing.T) {
	f := &fakeHolyArrs{linkedTo: 4, movieTID: 12, movieAsk: &askBrief{ID: 3, State: "approved", StateLabel: "Approved"}}
	b, d := newTestBot(t, f, config{})
	b.handle(d, pick("pick:movie", "tmdb:949", "u1", "c1"))
	if v := (*d.last(t).Embeds)[0].Fields[0].Value; v != "Already in the library." {
		t.Fatalf("%q", v)
	}
}
