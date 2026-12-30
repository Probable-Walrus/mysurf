package serverpack

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"surflauncher/internal/settings"
	"surflauncher/internal/vdf"
)

func load(t *testing.T) *Pack {
	t.Helper()
	p, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// If this fails, run: go run ./tools/build-serverpack
func TestPackWasBuiltFromTheseSources(t *testing.T) {
	now, err := HashSources("../../../server", "../../tools/build-serverpack")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(now, load(t).Manifest.Sources) {
		t.Error("server/ has changed since the pack was built")
	}
}

func TestPackIsComplete(t *testing.T) {
	p := load(t)
	const sm = "addons/sourcemod/"
	want := []string{"cfg/surf_launcher_base.cfg", "addons/metamod/stripper.vdf", "addons/stripper/bin/stripper_mm.dll", "addons/stripper/bin/stripper.core.dll",
		"addons/stripper/bin/stripper.2.css.dll", "addons/stripper/global_filters.cfg", "addons/stripper/maps/surf_void.cfg", "addons/tickrate_x86-32.dll", "addons/tickrate_x86-32.vdf",
		sm + "extensions/eventqueuefixfix.ext.dll", sm + "extensions/eventqueuefixfix.autoload", sm + "gamedata/eventfix.games.txt", sm + "gamedata/eventfix2.games.txt",
		sm + "gamedata/momsurffix2.games.txt", sm + "gamedata/rngfix.games.txt", sm + "gamedata/shavit.games.txt", sm + "configs/shavit-styles.cfg", sm + "configs/shavit-zones.cfg", sm + "translations/shavit-core.phrases.txt"}
	for _, n := range []string{"localsurf", "eventqueuefix", "momsurffix2", "rngfix", "shavit-core", "shavit-zones", "shavit-wr", "shavit-rankings", "shavit-stats", "shavit-misc",
		"shavit-checkpoints", "shavit-replay-recorder", "shavit-replay-playback", "localsurf_hud", "localsurf_wr", "localsurf_runs"} {
		want = append(want, sm+"plugins/"+n+".smx")
	}
	for _, n := range want {
		if b, ok := p.Files[n]; !ok || len(b) == 0 && !strings.HasSuffix(n, ".autoload") {
			t.Errorf("missing: %s", n)
		}
	}
	for n := range p.Files {
		if strings.Contains(n, "_test") || strings.HasSuffix(n, ".so") || strings.HasSuffix(n, ".sp") || strings.Contains(n, "x64") || strings.Contains(n, "mapchooser.smx") {
			t.Errorf("should not be in the app: %s", n)
		}
	}
	if len(p.Manifest.Install) != 2 {
		t.Errorf("to download: %+v", p.Manifest.Install)
	}
	for _, s := range append(p.Manifest.Install, p.Manifest.Bundled...) {
		if s.Version == "" || s.License == "" || !strings.HasPrefix(s.URL, "https://") || len(s.SHA256) != 64 {
			t.Errorf("not pinned: %+v", s)
		}
	}
}

func TestSettingsMatchThePlugin(t *testing.T) {
	p := load(t)
	var ours string
	for _, b := range p.Sources {
		ours += string(b)
	}
	for _, line := range strings.Split(settings.Recommended().ServerConfig(), "\n") {
		name, _, _ := strings.Cut(line, " ")
		if strings.HasPrefix(name, "localsurf_") && !strings.Contains(ours, `"`+name+`"`) {
			t.Errorf("none of our plugins has a setting %s", name)
		}
	}
	if !strings.Contains(ours, "surf_launcher.cfg") {
		t.Error("localsurf doesn't run the settings file")
	}
	base := string(p.Files["cfg/surf_launcher_base.cfg"])
	for _, bad := range []string{"sv_maxvelocity", "rcon_password", "sv_lan", "sv_airaccelerate"} {
		if regexp.MustCompile(`(?m)^` + bad).MatchString(base) {
			t.Errorf("%s doesn't belong in the base config", bad)
		}
	}
}

func TestMergeMapFixes(t *testing.T) {
	got := string(MergeMapFixes([]byte(`"Map fixes"
{
	"surf_a" { "one" "1" "two" "" }
}`), []byte(`"Map fixes"
{
	"surf_a" { "two" "2" "sv_maxvelocity" "10000" }
	"surf_b" { "sv_autobunnyhopping" "1" }
	"surf_c" { "sv_maxvelocity" "10000" }
}`)))
	want := `"Map fixes"
{
	"surf_a"
	{
		"one" "1"
		"two" "2"
	}
	"surf_b"
	{
		"localsurf_bhop_limit" "0"
	}
}
`
	if got != want {
		t.Errorf("got:\n%s", got)
	}
}

func TestOnlyTheNormalStyle(t *testing.T) {
	p := load(t)
	styles := vdf.Parse(string(p.Files["addons/sourcemod/configs/shavit-styles.cfg"])).Kids[0]
	var names []string
	for _, s := range styles.Kids {
		names = append(names, s.Text("name"))
	}
	if !reflect.DeepEqual(names, []string{"Normal"}) {
		t.Errorf("styles: %v", names)
	}
}
