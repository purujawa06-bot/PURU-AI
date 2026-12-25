package app

import "testing"

// Command names end at the first non-word character, so longer words
// sharing a prefix ("/stopwatch") are plain user text for the agent.
func TestIsCommandBoundary(t *testing.T) {
	for _, c := range []string{"/help", "/help@bot", "/clear", "/token", "/stop", "/stop@bot", "/sched", "/sched remove abc", "/stop.", "/skills", "/skills@bot", "/start", "/settings", "/cancel", "/init", "/init@bot", "/mcp", "/mcp@bot", "/mcp list", "/mcp.", "/compact", "/compact@bot"} {
		if !isCommand(c) {
			t.Errorf("isCommand(%q) = false, want true", c)
		}
	}
	for _, c := range []string{"/stopwatch", "/clearance", "/tokenize x", "/helpdesk", "/scheduler", "/mcpx", "/mcpserver", "halo"} {
		if isCommand(c) {
			t.Errorf("isCommand(%q) = true, want false", c)
		}
	}
}

func TestIsUnknownCommand(t *testing.T) {
	for _, c := range []string{"/menusss", "/reset", "/menusss arg", "/menusss@purubot", "/helpdesk", "/stopwatch", "/aid", "/settingss", "/startx", "/mcpx", "/mcpserver"} {
		if !isUnknownCommand(c) {
			t.Errorf("isUnknownCommand(%q) = false, want true", c)
		}
	}
	for _, c := range []string{"/help", "/menu@bot", "/stop.", "/ai", "/ai halo", "/ai@purubot halo", "/mcp", "/mcp list", "/mcp@bot add x y", "/home/user/file.txt", "/usr/bin/env", "halo", "/", ""} {
		if isUnknownCommand(c) {
			t.Errorf("isUnknownCommand(%q) = true, want false", c)
		}
	}
}

func TestCommandTarget(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/menusss@purubot arg", "purubot"},
		{"/menusss@PuruBot", "PuruBot"},
		{"/menusss", ""},
		{"/ai@purubot halo", "purubot"},
		{" /stop@my_bot ", "my_bot"},
	}
	for _, tc := range cases {
		if got := commandTarget(tc.in); got != tc.want {
			t.Errorf("commandTarget(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestShouldAnnounceUnknown(t *testing.T) {
	cases := []struct {
		text string
		bot  string
		want bool
	}{
		{"/menusss", "purubot", true},
		{"/menusss@purubot", "purubot", true},
		{"/menusss@PuruBot", "purubot", true},
		{"/menusss@otherbot", "purubot", false},
		{"/menusss@otherbot", "", false},
		{"/menusss", "", true},
		{"/menusss@purubot", "@PuruBot", true},
	}
	for _, tc := range cases {
		if got := shouldAnnounceUnknown(tc.text, tc.bot); got != tc.want {
			t.Errorf("shouldAnnounceUnknown(%q,%q) = %v, want %v", tc.text, tc.bot, got, tc.want)
		}
	}
}
