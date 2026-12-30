package settings

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type Settings struct {
	Tickrate      int    `json:"tickrate"`
	AirAccelerate int    `json:"airAccelerate"`
	MaxVelocity   int    `json:"maxVelocity"`
	Gravity       int    `json:"gravity"`
	AutoBhop      bool   `json:"autoBhop"`
	BhopLimit     int    `json:"bhopLimit"`
	ReplayBot     bool   `json:"replayBot"`
	WorldRecords  bool   `json:"worldRecords"`
	SaveRuns      bool   `json:"saveRuns"`
	ExtraCommands string `json:"extraCommands"`
}

// After BhopLimit ground hops in a row, speed is set to BhopSpeed. The count starts again after BhopCooldown seconds on the ground.
// These follow the user's experience of KSF; its real values are not published.
const (
	BhopSpeed    = 270
	BhopCooldown = 0.5
)

func Recommended() Settings {
	return Settings{Tickrate: 66, AirAccelerate: 150, MaxVelocity: 3500, Gravity: 800, AutoBhop: true, BhopLimit: 4, ReplayBot: true, WorldRecords: true, SaveRuns: true}
}

type FieldErrors map[string]string

func (e FieldErrors) Error() string {
	var parts []string
	for k, v := range e {
		parts = append(parts, k+": "+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}

func (s Settings) Validate() FieldErrors {
	e := FieldErrors{}
	if s.Tickrate != 66 && s.Tickrate != 100 {
		e["tickrate"] = "Choose 66 or 100."
	}
	for _, r := range []struct {
		field       string
		v, min, max int
	}{
		{"airAccelerate", s.AirAccelerate, 1, 10000},
		{"maxVelocity", s.MaxVelocity, 500, 100000},
		{"gravity", s.Gravity, 1, 5000},
		{"bhopLimit", s.BhopLimit, 0, 100},
	} {
		if r.v < r.min || r.v > r.max {
			e[r.field] = fmt.Sprintf("Use a number from %d to %d.", r.min, r.max)
		}
	}
	if msg := checkExtra(s.ExtraCommands); msg != "" {
		e["extraCommands"] = msg
	}
	return e
}

// Commands that would open the server to others, stop it, load other code, or hide one of these.
// This protects against pasting something harmful by accident. It is not a sandbox: the user owns the PC and the server.
var blocked = map[string]bool{"sv_lan": true, "ip": true, "hostip": true, "hostport": true, "rcon_password": true, "sv_password": true, "rcon": true, "quit": true, "exit": true, "killserver": true,
	"restart": true, "_restart": true, "exec": true, "execifexists": true, "alias": true, "map": true, "changelevel": true, "changelevel2": true, "host_workshop_map": true,
	"sm": true, "meta": true, "sm_cvar": true, "sm_rcon": true, "sm_execcfg": true, "sm_map": true, "toggle": true, "incrementvar": true, "multvar": true}

var hasField = map[string]string{"sv_gravity": "Gravity", "sv_airaccelerate": "Air acceleration", "sv_maxvelocity": "Max velocity", "shavit_replay_bot_enabled": "Replay bot"}

var printable = regexp.MustCompile(`^[\t\x20-\x7e]*$`)

func checkExtra(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 50 {
		return "Use at most 50 lines."
	}
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if len(line) > 250 || !printable.MatchString(line) {
			return "Use plain text, at most 250 characters per line."
		}
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			continue
		}
		// Splitting at every semicolon, even inside quotes, can only refuse too much, never too little.
		for _, cmd := range strings.Split(line, ";") {
			// The game ends a command's name at more than spaces: to it, sv_lan:0 is sv_lan and quit(x is quit.
			name := strings.ToLower(strings.TrimLeft(cmd, " \t\""))
			if i := strings.IndexFunc(name, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' }); i >= 0 {
				name = name[:i]
			}
			if f := hasField[name]; f != "" {
				return fmt.Sprintf("Use the %s setting instead of %s.", f, name)
			}
			if blocked[name] || strings.HasPrefix(name, "plugin_") || strings.HasPrefix(name, "localsurf_") {
				return fmt.Sprintf("%s can't be used here.", name)
			}
		}
	}
	return ""
}

func NeedsRestart(running, wanted Settings) bool { return running.Tickrate != wanted.Tickrate }

// ServerConfig is the file the server runs on every map. Max velocity is not in it: the timer sets that for each map from its
// database, which zones.Import fills, and a line here could come later and undo it. Only call it with settings that passed Validate.
func (s Settings) ServerConfig() string {
	var b strings.Builder
	b.WriteString("// Written by MySurf. Change settings in the app: edits here are lost.\n")
	fmt.Fprintf(&b, "sv_gravity %d\n", s.Gravity)
	// The surf timer sets these two for each player from its styles, so our plugin passes them on.
	fmt.Fprintf(&b, "localsurf_airaccelerate %d\nlocalsurf_autobhop %s\n", s.AirAccelerate, bit(s.AutoBhop))
	fmt.Fprintf(&b, "localsurf_bhop_limit %d\nlocalsurf_bhop_speed %d\nlocalsurf_bhop_cooldown %g\n", s.BhopLimit, BhopSpeed, BhopCooldown)
	fmt.Fprintf(&b, "shavit_replay_bot_enabled %s\nlocalsurf_wr %s\nlocalsurf_runs %s\n", bit(s.ReplayBot), bit(s.WorldRecords), bit(s.SaveRuns))
	for _, line := range strings.Split(s.ExtraCommands, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func (s Settings) LaunchArgs() []string {
	if s.Tickrate == 66 {
		return nil
	}
	return []string{"-tickrate", fmt.Sprint(s.Tickrate)}
}

func bit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
