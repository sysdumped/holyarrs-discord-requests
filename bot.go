package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// discordAPI is the part of a discordgo.Session the bot uses; tests fake it.
type discordAPI interface {
	InteractionRespond(i *discordgo.Interaction, r *discordgo.InteractionResponse, opts ...discordgo.RequestOption) error
	InteractionResponseEdit(i *discordgo.Interaction, e *discordgo.WebhookEdit, opts ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelMessageSendComplex(channel string, m *discordgo.MessageSend, opts ...discordgo.RequestOption) (*discordgo.Message, error)
}

type bot struct {
	cfg  config
	t    tr
	h    *holyarrs
	st   *store
	link *linker
	log  *log.Logger
	now  func() time.Time
	// wait bounds one interaction's calls to HolyArrs.
	wait time.Duration
}

func newBot(cfg config, h *holyarrs, st *store, l *log.Logger) *bot {
	return &bot{cfg: cfg, t: tr(cfg.Language), h: h, st: st, link: newLinker(h, l), log: l, now: time.Now, wait: 50 * time.Second}
}

// commands are the slash commands, named in the bot's language.
func (b *bot) commands() []*discordgo.ApplicationCommand {
	text := func(name, desc string) *discordgo.ApplicationCommandOption {
		return &discordgo.ApplicationCommandOption{Type: discordgo.ApplicationCommandOptionString, Name: b.t.f(name),
			Description: b.t.f(desc), Required: true, MaxLength: 100}
	}
	manage := int64(discordgo.PermissionManageGuild)
	noDM := false
	return []*discordgo.ApplicationCommand{
		{Name: b.t.f("cmd.movie"), Description: b.t.f("cmd.movie.desc"), DMPermission: &noDM,
			Options: []*discordgo.ApplicationCommandOption{text("opt.title", "opt.title.desc")}},
		{Name: b.t.f("cmd.show"), Description: b.t.f("cmd.show.desc"), DMPermission: &noDM,
			Options: []*discordgo.ApplicationCommandOption{text("opt.title", "opt.title.desc")}},
		{Name: b.t.f("cmd.music"), Description: b.t.f("cmd.music.desc"), DMPermission: &noDM,
			Options: []*discordgo.ApplicationCommandOption{text("opt.artist", "opt.artist.desc")}},
		{Name: b.t.f("cmd.requests"), Description: b.t.f("cmd.requests.desc"), DMPermission: &noDM},
		{Name: b.t.f("cmd.link"), Description: b.t.f("cmd.link.desc"), DMPermission: &noDM, DefaultMemberPermissions: &manage},
	}
}

// commandKind turns a command name back into what it does.
func (b *bot) commandKind(name string) string {
	for _, k := range []string{"movie", "show", "music", "requests", "link"} {
		if b.t.f("cmd."+k) == name {
			return k
		}
	}
	return ""
}

func userOf(i *discordgo.Interaction) string {
	if i.Member != nil && i.Member.User != nil {
		return i.Member.User.ID
	}
	if i.User != nil {
		return i.User.ID
	}
	return ""
}

// allowed says why this person may not use the bot here, or "".
func (b *bot) allowed(i *discordgo.Interaction) string {
	if b.cfg.Channel != "" && i.ChannelID != b.cfg.Channel {
		return b.t.f("wrong_channel", b.cfg.Channel)
	}
	if b.cfg.Role != "" && (i.Member == nil || !slices.Contains(i.Member.Roles, b.cfg.Role)) {
		return b.t.f("no_role", b.cfg.Role)
	}
	return ""
}

// handle answers one interaction. Every answer is first deferred, since
// HolyArrs may take longer than the 3 seconds Discord waits.
func (b *bot) handle(api discordAPI, i *discordgo.Interaction) {
	ctx, cancel := context.WithTimeout(context.Background(), b.wait)
	defer cancel()
	switch i.Type {
	case discordgo.InteractionApplicationCommand:
		b.log.Printf("discord: command /%s", i.ApplicationCommandData().Name)
		b.command(ctx, api, i)
	case discordgo.InteractionMessageComponent:
		id, _, _ := strings.Cut(i.MessageComponentData().CustomID, ":")
		b.log.Printf("discord: %s choice", id)
		b.component(ctx, api, i)
	}
}

func (b *bot) respond(api discordAPI, i *discordgo.Interaction, kind discordgo.InteractionResponseType, content string) bool {
	r := &discordgo.InteractionResponse{Type: kind}
	if kind != discordgo.InteractionResponseDeferredMessageUpdate {
		r.Data = &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral, Content: content}
	}
	if err := api.InteractionRespond(i, r); err != nil {
		b.log.Printf("discord: an answer could not be sent: %v", err)
		return false
	}
	return true
}

// edit replaces the deferred answer.
func (b *bot) edit(api discordAPI, i *discordgo.Interaction, content string, embeds []*discordgo.MessageEmbed, comps []discordgo.MessageComponent) {
	if embeds == nil {
		embeds = []*discordgo.MessageEmbed{}
	}
	if comps == nil {
		comps = []discordgo.MessageComponent{}
	}
	if _, err := api.InteractionResponseEdit(i, &discordgo.WebhookEdit{Content: &content, Embeds: &embeds, Components: &comps}); err != nil {
		b.log.Printf("discord: an answer could not be changed: %v", err)
	}
}

func (b *bot) fail(api discordAPI, i *discordgo.Interaction, err error) {
	b.log.Printf("discord: %v", err)
	var ae *apiError
	if errors.As(err, &ae) && (ae.Status == http.StatusServiceUnavailable || ae.Status == http.StatusBadGateway || ae.Status == http.StatusGatewayTimeout) {
		// The metadata server HolyArrs searches is slow or down; it comes back.
		b.edit(api, i, b.t.f("busy"), nil, nil)
		return
	}
	b.edit(api, i, b.t.f("error", err.Error()), nil, nil)
}

func (b *bot) command(ctx context.Context, api discordAPI, i *discordgo.Interaction) {
	data := i.ApplicationCommandData()
	kind := b.commandKind(data.Name)
	if kind == "" {
		return
	}
	if why := b.allowed(i); why != "" && kind != "link" {
		b.respond(api, i, discordgo.InteractionResponseChannelMessageWithSource, why)
		return
	}
	if !b.respond(api, i, discordgo.InteractionResponseDeferredChannelMessageWithSource, "") {
		return
	}
	term := ""
	if len(data.Options) > 0 {
		term = strings.TrimSpace(data.Options[0].StringValue())
	}
	switch kind {
	case "movie", "show":
		b.search(ctx, api, i, kind, term)
	case "music":
		b.searchArtists(ctx, api, i, term)
	case "requests":
		b.mine(ctx, api, i)
	case "link":
		b.linkInfo(ctx, api, i)
	}
}

// shorten cuts s to n characters, as Discord's fields allow.
func shorten(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func label(name string, year int) string {
	if year > 0 {
		return fmt.Sprintf("%s (%d)", name, year)
	}
	return name
}

// state says in a few words where a title stands.
func (b *bot) state(f found) string {
	switch {
	case f.Ask != nil:
		return b.t.f("asked", cmpOr(f.Ask.StateLabel, f.Ask.State))
	case f.TitleID > 0 && f.Kind == "artist":
		return b.t.f("artist_in_library")
	case f.TitleID > 0:
		return b.t.f("in_library")
	case f.NeverAdd:
		return b.t.f("never_add")
	}
	return b.t.f("not_asked")
}

func (b *bot) search(ctx context.Context, api discordAPI, i *discordgo.Interaction, kind, term string) {
	var fs []found
	var err error
	if kind == "movie" {
		fs, err = b.h.lookupMovies(ctx, term)
	} else {
		fs, err = b.h.lookupShows(ctx, term)
	}
	if err != nil {
		b.fail(api, i, err)
		return
	}
	if len(fs) == 0 {
		b.edit(api, i, b.t.f("nothing", term), nil, nil)
		return
	}
	var opts []discordgo.SelectMenuOption
	for _, f := range fs {
		if len(opts) == 25 {
			break
		}
		opts = append(opts, discordgo.SelectMenuOption{Label: shorten(label(f.Name, f.Year), 100), Value: f.Ref,
			Description: shorten(b.state(f), 100)})
	}
	menu := discordgo.SelectMenu{CustomID: "pick:" + kind, Options: opts}
	b.edit(api, i, b.t.f("pick", shorten(term, 100)), nil, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{menu}}})
}

func (b *bot) searchArtists(ctx context.Context, api discordAPI, i *discordgo.Interaction, term string) {
	as, err := b.h.lookupArtists(ctx, term, false)
	if err != nil {
		b.fail(api, i, err)
		return
	}
	if len(as) == 0 {
		b.edit(api, i, b.t.f("nothing", term), nil, nil)
		return
	}
	var opts []discordgo.SelectMenuOption
	for _, a := range as {
		if len(opts) == 25 {
			break
		}
		desc := b.state(a.found)
		if a.Disambiguation != "" {
			desc = a.Disambiguation + " · " + desc
		}
		opts = append(opts, discordgo.SelectMenuOption{Label: shorten(a.Name, 100), Value: a.Ref, Description: shorten(desc, 100)})
	}
	menu := discordgo.SelectMenu{CustomID: "pick:artist", Options: opts}
	b.edit(api, i, b.t.f("pick_artist", shorten(term, 100)), nil, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{menu}}})
}

// card shows one title with its state.
func (b *bot) card(f found) *discordgo.MessageEmbed {
	e := &discordgo.MessageEmbed{Title: shorten(label(f.Name, f.Year), 256), Description: shorten(f.Overview, 400),
		Fields: []*discordgo.MessageEmbedField{{Value: b.state(f)}}}
	e.Fields[0].Name = "HolyArrs"
	if strings.HasPrefix(f.Poster, "https://") {
		e.Thumbnail = &discordgo.MessageEmbedThumbnail{URL: f.Poster}
	}
	return e
}

func (b *bot) component(ctx context.Context, api discordAPI, i *discordgo.Interaction) {
	data := i.MessageComponentData()
	if why := b.allowed(i); why != "" {
		b.respond(api, i, discordgo.InteractionResponseChannelMessageWithSource, why)
		return
	}
	if !b.respond(api, i, discordgo.InteractionResponseDeferredMessageUpdate, "") {
		return
	}
	value := ""
	if len(data.Values) > 0 {
		value = data.Values[0]
	}
	switch id := data.CustomID; {
	case id == "pick:movie" || id == "pick:show":
		b.showTitle(ctx, api, i, strings.TrimPrefix(id, "pick:"), value)
	case id == "pick:artist":
		b.showArtist(ctx, api, i, value)
	case strings.HasPrefix(id, "album:"):
		ref := strings.TrimPrefix(id, "album:")
		var albums []string
		if value != "all" {
			albums = []string{value}
		}
		b.request(ctx, api, i, "artist", ref, albums)
	case strings.HasPrefix(id, "ask:"):
		kind, ref, _ := strings.Cut(strings.TrimPrefix(id, "ask:"), ":")
		b.request(ctx, api, i, kind, ref, nil)
	}
}

func (b *bot) showTitle(ctx context.Context, api discordAPI, i *discordgo.Interaction, kind, ref string) {
	f, err := b.h.lookup(ctx, kind, ref)
	if err != nil {
		b.fail(api, i, err)
		return
	}
	if f == nil {
		b.edit(api, i, b.t.f("nothing", ref), nil, nil)
		return
	}
	btn := discordgo.Button{Label: b.t.f("request"), Style: discordgo.PrimaryButton, CustomID: "ask:" + kind + ":" + f.Ref,
		Disabled: f.Ask != nil || f.TitleID > 0 || f.NeverAdd}
	b.edit(api, i, "", []*discordgo.MessageEmbed{b.card(*f)}, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{btn}}})
}

func (b *bot) showArtist(ctx context.Context, api discordAPI, i *discordgo.Interaction, ref string) {
	as, err := b.h.lookupArtists(ctx, ref, true)
	if err != nil {
		b.fail(api, i, err)
		return
	}
	var a *artistFound
	for k := range as {
		if as[k].Ref == ref {
			a = &as[k]
		}
	}
	if a == nil {
		b.edit(api, i, b.t.f("nothing", ref), nil, nil)
		return
	}
	e := b.card(a.found)
	if a.Disambiguation != "" {
		e.Description = shorten(a.Disambiguation, 400)
	}
	if a.Ask != nil || a.NeverAdd {
		b.edit(api, i, "", []*discordgo.MessageEmbed{e}, nil)
		return
	}
	// An artist already in the library is asked for album by album: asking
	// for the whole artist would ask again for every album it holds.
	inLibrary := a.TitleID > 0
	var opts []discordgo.SelectMenuOption
	if !inLibrary {
		opts = append(opts, discordgo.SelectMenuOption{Label: b.t.f("whole_artist"), Value: "all"})
	}
	for _, al := range a.Albums {
		if len(opts) == 25 {
			break
		}
		if al.Kept || al.MBID == "" {
			continue
		}
		name := al.Name
		if len(al.ReleaseDate) >= 4 {
			name += " (" + al.ReleaseDate[:4] + ")"
		}
		opts = append(opts, discordgo.SelectMenuOption{Label: shorten(name, 100), Value: al.MBID, Description: shorten(al.Type, 100)})
	}
	if len(opts) == 0 {
		b.edit(api, i, b.t.f("all_in_library"), []*discordgo.MessageEmbed{e}, nil)
		return
	}
	prompt := b.t.f("pick_album")
	if inLibrary {
		prompt = b.t.f("pick_missing_album")
	}
	menu := discordgo.SelectMenu{CustomID: "album:" + a.Ref, Options: opts}
	b.edit(api, i, prompt, []*discordgo.MessageEmbed{e}, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{menu}}})
}

// request asks HolyArrs for a title, as the linked person, and keeps who
// asked on Discord so they can be told when it is available.
func (b *bot) request(ctx context.Context, api discordAPI, i *discordgo.Interaction, kind, ref string, albums []string) {
	user := b.link.current(ctx)
	if user == 0 {
		b.edit(api, i, b.t.f("not_linked"), nil, nil)
		return
	}
	name := ref
	if f, err := b.h.lookup(ctx, kind, ref); err == nil && f != nil {
		name = label(f.Name, f.Year)
		if kind == "artist" && len(albums) == 0 && f.TitleID > 0 {
			// The artist came into the library after the menu was shown.
			b.edit(api, i, b.t.f("pick_missing_album"), nil, nil)
			return
		}
	}
	res, err := b.h.ask(ctx, user, kind, ref, albums)
	if err != nil {
		b.edit(api, i, b.askError(err), nil, nil)
		return
	}
	state := cmpOr(res.Ask.StateLabel, res.Ask.State)
	t := tracked{AskID: res.Ask.ID, Kind: kind, Ref: ref, Name: name, Albums: albums, User: userOf(i), Channel: i.ChannelID, At: b.now()}
	if res.Ask.TitleID != nil {
		t.TitleID = *res.Ask.TitleID
	}
	b.st.add(t, b.now())
	if err := b.st.save(); err != nil {
		b.log.Printf("state could not be saved: %v", err)
	}
	b.log.Printf("request %d made from Discord: %s %s", res.Ask.ID, kind, ref)
	msg := b.t.f("done", name, state)
	switch {
	case res.Already:
		msg = b.t.f("already", name, state)
	case res.Joined:
		msg = b.t.f("joined", name, state)
	}
	b.edit(api, i, msg, nil, nil)
}

// askError says in plain words why HolyArrs refused a request.
func (b *bot) askError(err error) string {
	var ae *apiError
	if !errors.As(err, &ae) {
		return b.t.f("error", err.Error())
	}
	switch ae.Status {
	case http.StatusConflict:
		return b.t.f("in_library")
	case http.StatusTooManyRequests:
		when := "?"
		if s, ok := ae.Body["retry_at"].(string); ok {
			if at, err := time.Parse(time.RFC3339, s); err == nil {
				when = fmt.Sprintf("<t:%d:f>", at.Unix())
			}
		}
		return b.t.f("limit", when)
	case http.StatusForbidden:
		if strings.Contains(ae.Msg, PluginForUserHint) {
			b.link.forget()
			return b.t.f("not_linked")
		}
	}
	return b.t.f("refused", cmpOr(ae.Msg, strconv.Itoa(ae.Status)))
}

// PluginForUserHint is in HolyArrs' answer when the person named is not
// (or no longer) linked.
const PluginForUserHint = "linked this plugin"

func (b *bot) mine(ctx context.Context, api discordAPI, i *discordgo.Interaction) {
	list := b.st.mine(userOf(i), 10)
	if len(list) == 0 {
		b.edit(api, i, b.t.f("none_yet"), nil, nil)
		return
	}
	lines := []string{b.t.f("mine")}
	for _, t := range list {
		state := b.t.f("state_waiting")
		switch f, err := b.h.lookup(ctx, t.Kind, t.Ref); {
		case t.Notified:
			state = b.t.f("state_done")
		case err != nil || f == nil:
		case f.Ask != nil:
			state = cmpOr(f.Ask.StateLabel, f.Ask.State)
		case f.TitleID > 0:
			state = b.t.f("state_library")
		default:
			state = b.t.f("state_closed")
		}
		lines = append(lines, fmt.Sprintf("• **%s**: %s", t.Name, state))
	}
	b.edit(api, i, strings.Join(lines, "\n"), nil, nil)
}

func (b *bot) linkInfo(ctx context.Context, api discordAPI, i *discordgo.Interaction) {
	if i.Member == nil || i.Member.Permissions&discordgo.PermissionManageGuild == 0 {
		b.edit(api, i, b.t.f("no_permissions"), nil, nil)
		return
	}
	if user := b.link.current(ctx); user > 0 {
		b.edit(api, i, b.t.f("linked", user), nil, nil)
		return
	}
	code, exp, err := b.link.code(ctx)
	if err != nil {
		b.fail(api, i, err)
		return
	}
	b.edit(api, i, b.t.f("link_code", code, exp.Unix()), nil, nil)
}

// onAvailable is HolyArrs saying a request's title is now in the library
// with its files: everyone who asked for it through the bot is told.
func (b *bot) onAvailable(ctx context.Context, api discordAPI, titleID int64) {
	changed := false
	for _, t := range b.st.waiting() {
		if t.TitleID == 0 {
			if f, err := b.h.lookup(ctx, t.Kind, t.Ref); err == nil && f != nil && f.TitleID > 0 {
				t.TitleID = f.TitleID
				b.st.update(t)
				changed = true
			}
		}
		if t.TitleID != titleID {
			continue
		}
		if b.cfg.Notify {
			channel := cmpOr(b.cfg.Channel, t.Channel)
			_, err := api.ChannelMessageSendComplex(channel, &discordgo.MessageSend{Content: b.t.f("available", t.User, t.Name),
				AllowedMentions: &discordgo.MessageAllowedMentions{Users: []string{t.User}}})
			if err != nil {
				b.log.Printf("discord: the alert for request %d could not be sent: %v", t.AskID, err)
				continue
			}
		}
		t.Notified = true
		b.st.update(t)
		changed = true
	}
	if changed {
		if err := b.st.save(); err != nil {
			b.log.Printf("state could not be saved: %v", err)
		}
	}
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// linker knows who the bot makes requests for: the one person who linked
// the plugin in HolyArrs.
type linker struct {
	h   *holyarrs
	log *log.Logger

	mu      sync.Mutex
	user    int64
	checked time.Time
	codeV   string
	expires time.Time
}

func newLinker(h *holyarrs, l *log.Logger) *linker { return &linker{h: h, log: l} }

// current is the linked person, asking HolyArrs again at most every 10
// seconds while there is none.
func (l *linker) current(ctx context.Context) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.user == 0 && time.Since(l.checked) > 10*time.Second {
		l.checked = time.Now()
		if u, err := l.h.linked(ctx); err == nil {
			if u > 0 {
				l.log.Printf("linked: requests are made as HolyArrs user %d", u)
			}
			l.user = u
		} else {
			l.log.Printf("who linked the plugin could not be read: %v", err)
		}
	}
	return l.user
}

// forget drops the linked person after HolyArrs said they no longer are.
func (l *linker) forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.user, l.checked = 0, time.Time{}
}

// code is a link code still valid for a while, new when needed.
func (l *linker) code(ctx context.Context) (string, time.Time, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.codeV != "" && time.Until(l.expires) > time.Minute {
		return l.codeV, l.expires, nil
	}
	c, exp, err := l.h.linkCode(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	l.codeV, l.expires = c, exp
	return c, exp, nil
}

// watch tells the owner in the log how to link, until someone does.
func (l *linker) watch(ctx context.Context) {
	told := ""
	for {
		if l.current(ctx) == 0 {
			if c, exp, err := l.code(ctx); err == nil && c != told {
				// Minutes from now: the sandbox can't read the time zone files,
				// so a clock time would be in UTC.
				mins := max(int(time.Until(exp).Round(time.Minute).Minutes()), 1)
				l.log.Printf("not linked yet: in HolyArrs, as the account requests should be made for, open My account, Linked plugins and enter code %s (it expires in %d min), or run the link command in Discord", c, mins)
				told = c
			}
		}
		if !sleep(ctx, time.Minute) {
			return
		}
	}
}

// commandAPI is the part of a discordgo.Session that manages commands.
type commandAPI interface {
	ApplicationCommands(appID, guildID string, opts ...discordgo.RequestOption) ([]*discordgo.ApplicationCommand, error)
	ApplicationCommandBulkOverwrite(appID, guildID string, cmds []*discordgo.ApplicationCommand, opts ...discordgo.RequestOption) ([]*discordgo.ApplicationCommand, error)
}

// clearServerCommands removes the commands this Discord application has
// registered for single servers. The bot's own commands are registered for
// every server at once, so these are left by other software that used the
// same application before (Requestrr does this); nobody answers them.
func (b *bot) clearServerCommands(api commandAPI, appID string, guilds []string) {
	for _, g := range guilds {
		old, err := api.ApplicationCommands(appID, g)
		if err != nil {
			b.log.Printf("discord: the commands of server %s could not be read: %v", g, err)
			continue
		}
		if len(old) == 0 {
			continue
		}
		if _, err := api.ApplicationCommandBulkOverwrite(appID, g, []*discordgo.ApplicationCommand{}); err != nil {
			b.log.Printf("discord: the old commands of server %s could not be removed: %v", g, err)
			continue
		}
		var names []string
		for _, c := range old {
			names = append(names, "/"+c.Name)
		}
		b.log.Printf("discord: removed %d commands left in server %s by other software using this application: %s", len(old), g, strings.Join(names, " "))
	}
}

// commandKey sums up what Discord shows of a command list, to tell
// whether it needs writing again.
func commandKey(cmds []*discordgo.ApplicationCommand) string {
	var parts []string
	for _, c := range cmds {
		p := c.Name + "|" + c.Description
		if c.DefaultMemberPermissions != nil {
			p += "|" + strconv.FormatInt(*c.DefaultMemberPermissions, 10)
		}
		for _, o := range c.Options {
			p += "|" + o.Name + ":" + o.Description
		}
		parts = append(parts, p)
	}
	slices.Sort(parts)
	return strings.Join(parts, "\n")
}

// setCommands writes the bot's commands only when Discord has others: a
// write on every start soon meets Discord's rate limit.
func (b *bot) setCommands(api commandAPI, appID string) error {
	want := b.commands()
	if have, err := api.ApplicationCommands(appID, ""); err == nil && commandKey(have) == commandKey(want) {
		return nil
	}
	if _, err := api.ApplicationCommandBulkOverwrite(appID, "", want); err != nil {
		return err
	}
	b.log.Printf("discord: commands set up: /%s /%s /%s /%s /%s", b.t.f("cmd.movie"), b.t.f("cmd.show"), b.t.f("cmd.music"), b.t.f("cmd.requests"), b.t.f("cmd.link"))
	return nil
}
