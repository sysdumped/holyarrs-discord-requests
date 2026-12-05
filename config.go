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
}

// loadConfig reads the settings; problems are logged, the plugin still runs.
func loadConfig(getenv func(string) string) (config, []string) {
	get := func(key string) string { return strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_" + key)) }
	c := config{
		Token:    get("DISCORD_TOKEN"),
		Channel:  digitsOnly(get("CHANNEL_ID")),
		Role:     digitsOnly(get("ROLE_ID")),
		Notify:   get("NOTIFY") != "false",
		Language: strings.ToLower(get("LANGUAGE")),
	}
	var problems []string
	if c.Token == "" {
		problems = append(problems, "setting discord_token is empty: add your bot's token from the Discord Developer Portal")
	}
	if get("CHANNEL_ID") != "" && c.Channel == "" {
		problems = append(problems, "setting channel_id must be a Discord channel id (digits only); commands work in every channel")
	}
	if get("ROLE_ID") != "" && c.Role == "" {
		problems = append(problems, "setting role_id must be a Discord role id (digits only); everyone may make requests")
	}
	if c.Language != "it" {
		c.Language = "en"
	}
	return c, problems
}

// digitsOnly is s when it is a Discord id (a snowflake), else "".
func digitsOnly(s string) string {
	if s == "" || len(s) > 25 || strings.Trim(s, "0123456789") != "" {
		return ""
	}
	return s
}
