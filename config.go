package main

import (
	"strings"
)

type config struct {
	Token    string // the Discord bot token
	Channel  string // where commands work and alerts go; "" for anywhere
	Role     string // the Discord role that may make requests; "" for everyone
	Notify   bool   // post when a request becomes available
	Language string // en or it
	Debug    bool   // log the Discord connection in detail
}

// loadConfig reads the settings; problems are logged, the plugin still runs.
func loadConfig(getenv func(string) string) (config, []string) {
	get := func(key string) string { return strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_" + key)) }
	c := config{
		Token:    get("DISCORD_TOKEN"),
		Channel:  discordID(get("CHANNEL_ID")),
		Role:     discordID(get("ROLE_ID")),
		Notify:   get("NOTIFY") != "false",
		Language: strings.ToLower(get("LANGUAGE")),
		Debug:    get("DEBUG") == "true",
	}
	var problems []string
	if c.Token == "" {
		problems = append(problems, "setting discord_token is empty: add your bot's token from the Discord Developer Portal")
	}
	if get("CHANNEL_ID") != "" && c.Channel == "" {
		problems = append(problems, "setting channel_id must be a Discord channel id, or a link to the channel; commands work in every channel")
	}
	if get("ROLE_ID") != "" && c.Role == "" {
		problems = append(problems, "setting role_id must be a Discord role id; everyone may make requests")
	}
	if c.Language != "it" {
		c.Language = "en"
	}
	return c, problems
}

// discordID reads a Discord id (a snowflake) from what people copy: the id
// itself, a mention such as <#id> or <@&id>, or a link to a channel, whose
// last part is the channel. Anything else gives "".
func discordID(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		s = strings.TrimRight(s, "/")
		s = s[strings.LastIndex(s, "/")+1:]
	}
	s = strings.TrimSuffix(strings.TrimLeft(s, "<#@&!"), ">")
	if s == "" || len(s) > 25 || strings.Trim(s, "0123456789") != "" {
		return ""
	}
	return s
}
