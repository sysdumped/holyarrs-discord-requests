// Command holyarrs-discord-requests is a HolyArrs plugin: a Discord bot that
// searches HolyArrs for movies, shows and music, makes requests for the one
// HolyArrs account that linked the plugin, and posts in Discord when a
// request is available.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"
)

// version is set at build time with -ldflags "-X main.version=1.0.0".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	l := log.New(os.Stderr, "", 0)

	cfg, problems := loadConfig(os.Getenv)
	for _, p := range problems {
		l.Print(p)
	}
	target, token := os.Getenv("HOLYARRS_PLUGIN_TARGET"), os.Getenv("HOLYARRS_PLUGIN_TOKEN")
	os.Unsetenv("HOLYARRS_PLUGIN_TOKEN")
	os.Unsetenv("HOLYARRS_PLUGIN_SETTING_DISCORD_TOKEN")
	if target == "" || token == "" || cfg.Token == "" {
		// Nothing to do without them; wait to be stopped rather than exit,
		// which would turn the plugin off.
		if target == "" || token == "" {
			l.Print("HOLYARRS_PLUGIN_TARGET or HOLYARRS_PLUGIN_TOKEN is not set; HolyArrs 1.3.2 or newer is needed")
		}
		<-ctx.Done()
		return
	}
	data := os.Getenv("HOLYARRS_PLUGIN_DATA")
	if data == "" {
		data = "."
	}
	st, err := openStore(filepath.Join(data, "requests.json"))
	if err != nil {
		l.Printf("saved requests could not be read, starting empty: %v", err)
	}

	b := newBot(cfg, newHolyArrs(target, token), st, l)
	s, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		l.Printf("discord: %v", err)
		<-ctx.Done()
		return
	}
	if cfg.Debug {
		s.LogLevel = discordgo.LogDebug
		discordgo.Logger = debugLogger(l, cfg.Token)
	}
	// Slash commands need no privileged intent; guilds alone keep the
	// gateway quiet.
	s.Identify.Intents = discordgo.IntentsGuilds
	s.AddHandler(func(s *discordgo.Session, r *discordgo.Ready) {
		l.Printf("discord: connected as %s", r.User.Username)
		if err := b.setCommands(s, r.User.ID); err != nil {
			l.Printf("discord: the commands could not be set up: %v", err)
			return
		}
		var guilds []string
		for _, g := range r.Guilds {
			guilds = append(guilds, g.ID)
		}
		b.clearServerCommands(s, r.User.ID, guilds)
	})
	s.AddHandler(func(s *discordgo.Session, ic *discordgo.InteractionCreate) {
		go b.handle(s, ic.Interaction)
	})

	l.Printf("holyarrs-discord-requests %s started", version)
	go b.link.watch(ctx)
	go newEvents(target, token, l).run(ctx, func(ev event) {
		if ev.Topic == "event" && ev.Kind == "ask_available" && ev.TitleID > 0 {
			b.onAvailable(ctx, s, ev.TitleID)
		}
	})
	// discordgo reconnects on its own once the first connection is up; the
	// first one is retried here until Discord answers.
	connect(ctx, s, l)
	go watchdog(ctx, s, l)
	<-ctx.Done()
	s.Close()
	if err := st.save(); err != nil {
		l.Printf("state could not be saved: %v", err)
	}
	l.Print("stopped")
}

// connect opens the gateway, trying again until Discord answers.
func connect(ctx context.Context, s *discordgo.Session, l *log.Logger) {
	wait := 5 * time.Second
	for ctx.Err() == nil {
		err := s.Open()
		if err == nil || errors.Is(err, discordgo.ErrWSAlreadyOpen) {
			return
		}
		l.Printf("discord: could not connect: %v; trying again in %s", err, wait)
		if !sleep(ctx, wait) {
			return
		}
		wait = min(2*wait, 5*time.Minute)
	}
}

// watchdog reconnects when Discord stops answering heartbeats. discordgo
// waits about four minutes before it does; the bot hears no command then.
func watchdog(ctx context.Context, s *discordgo.Session, l *log.Logger) {
	for sleep(ctx, 15*time.Second) {
		s.RLock()
		last, ready := s.LastHeartbeatAck, s.DataReady
		s.RUnlock()
		if !stalled(ready, last, time.Now()) {
			continue
		}
		l.Printf("discord: no answer from Discord for %s; reconnecting", time.Since(last).Round(time.Second))
		_ = s.Close()
		connect(ctx, s, l)
	}
}

// stallAfter is how long without a heartbeat answer counts as stalled:
// a little over two heartbeat intervals (41.25 seconds each).
const stallAfter = 100 * time.Second

func stalled(ready bool, lastAck, now time.Time) bool {
	return ready && !lastAck.IsZero() && now.Sub(lastAck) > stallAfter
}

// debugLogger writes discordgo's own lines to the plugin's log, with the bot
// token taken out (discordgo logs its sign-in packet at debug level) and
// long lines cut, since some hold a whole Discord event.
func debugLogger(l *log.Logger, token string) func(level, caller int, format string, a ...any) {
	return func(level, caller int, format string, a ...any) {
		msg := fmt.Sprintf(format, a...)
		if token != "" {
			msg = strings.ReplaceAll(msg, token, "[token]")
		}
		msg = strings.Join(strings.Fields(msg), " ")
		if r := []rune(msg); len(r) > 400 {
			msg = string(r[:400]) + " [cut]"
		}
		l.Printf("discord debug: %s", msg)
	}
}
