package contracttest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/catalog"
	"surflauncher/internal/settings"
)

type Start struct {
	FirstRun     bool
	NoGame       bool
	FailDownload bool
	Watch        bool
	Slow         bool
}

type Env struct {
	Backend            contract.Backend
	Catalog            *catalog.Catalog
	Installed, Missing string
	GoodGame, BadGame  string
	NewServer          string
	OldServer          string
	MapFile            string
	MapFileName        string
}

type Client struct {
	t     *testing.T
	URL   string
	Token string
}

func (c *Client) Do(method, path, body string, header map[string]string) (int, []byte) {
	c.t.Helper()
	r, err := http.NewRequest(method, c.URL+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	r.Header.Set("X-Surf-Token", c.Token)
	r.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		if k == "Host" {
			r.Host = v
		} else if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (c *Client) State() (s contract.State) {
	c.t.Helper()
	code, b := c.Do("GET", "/api/state", "", nil)
	if code != 200 || json.Unmarshal(b, &s) != nil {
		c.t.Fatalf("state: %d %s", code, b)
	}
	return s
}

func (c *Client) Post(path string, body any) (s contract.State) {
	c.t.Helper()
	j, _ := json.Marshal(body)
	code, b := c.Do("POST", path, string(j), nil)
	if code != 200 || json.Unmarshal(b, &s) != nil {
		c.t.Fatalf("%s: %d %s", path, code, b)
	}
	return s
}

func (c *Client) Refused(status int, path string, body any) contract.Error {
	c.t.Helper()
	j, _ := json.Marshal(body)
	code, b := c.Do("POST", path, string(j), nil)
	var e contract.Error
	if code != status || json.Unmarshal(b, &e) != nil || e.Message == "" {
		c.t.Errorf("%s %s: want %d and a message, got %d %s", path, j, status, code, b)
	}
	return e
}

func (c *Client) Wait(what string, ok func(contract.State) bool) contract.State {
	c.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if s := c.State(); ok(s) {
			return s
		}
	}
	c.t.Fatalf("never reached: %s. State: %+v", what, c.State())
	return contract.State{}
}

type M = map[string]any

func running(m string) func(contract.State) bool {
	return func(s contract.State) bool { return s.Job == nil && s.Server != nil && s.Server.Map == m }
}

func Run(t *testing.T, fresh func(*testing.T, Start) Env) {
	open := func(t *testing.T, st Start) (*Client, Env) {
		t.Helper()
		env := fresh(t, st)
		page := fstest.MapFS{"index.html": {Data: []byte("token={{token}};")}, "app.js": {Data: []byte("//")}}
		srv := httptest.NewServer(contract.Handler(env.Backend, env.Catalog, contract.Options{Page: page}))
		t.Cleanup(srv.Close)
		c := &Client{t: t, URL: srv.URL}
		_, b := c.Do("GET", "/", "", nil)
		c.Token = regexp.MustCompile(`token=(\w{20,});`).FindStringSubmatch(string(b))[1]
		return c, env
	}
	test := func(name string, st Start, f func(*testing.T, *Client, Env)) {
		t.Run(name, func(t *testing.T) { t.Parallel(); c, env := open(t, st); f(t, c, env) })
	}

	test("starts idle with no missing lists", Start{}, func(t *testing.T, c *Client, env Env) {
		s := c.State()
		if !s.Setup.Done || s.Server != nil || s.Job != nil || s.Run == "" || s.Settings != settings.Recommended() || s.Recommended != settings.Recommended() || s.RestartNeeded {
			t.Errorf("%+v", s)
		}
		_, raw := c.Do("GET", "/api/state", "", nil)
		for _, k := range []string{"favorites", "recent", "completed", "best", "records", "newRuns", "installed", "parts", "available"} {
			if strings.Contains(string(raw), `"`+k+`":null`) {
				t.Errorf("%s is null; the page needs an empty list", k)
			}
		}
		if s.Installed[env.Installed] <= 0 || s.Installed[env.Missing] != 0 {
			t.Errorf("installed maps: %v", s.Installed)
		}
	})

	test("map list", Start{}, func(t *testing.T, c *Client, env Env) {
		_, b := c.Do("GET", "/api/maps", "", nil)
		var maps []catalog.Map
		if err := json.Unmarshal(b, &maps); err != nil || len(maps) != len(env.Catalog.Maps()) {
			t.Errorf("%d maps, %v", len(maps), err)
		}
	})

	test("launch an installed map, rejoin, stop", Start{}, func(t *testing.T, c *Client, env Env) {
		if s := c.Post("/api/launch", M{"map": env.Installed}); s.Job == nil || s.Job.Map != env.Installed || s.Job.Step == contract.StepDownload || s.Job.Changing {
			t.Errorf("should go straight to starting the server: %+v", s.Job)
		}
		s := c.Wait("running", running(env.Installed))
		if s.Server.Tick != 66 || !strings.HasPrefix(s.Server.Connect, "connect ") || len(s.Recent) == 0 || s.Recent[0] != env.Installed {
			t.Errorf("%+v %v", s.Server, s.Recent)
		}
		c.Post("/api/launch", M{"map": env.Installed})
		c.Wait("rejoined", running(env.Installed))
		c.Post("/api/stop", nil)
		c.Wait("stopped", func(s contract.State) bool { return s.Server == nil && s.Job == nil })
	})

	test("launch downloads first, with progress on the live connection", Start{Watch: true}, func(t *testing.T, c *Client, env Env) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		r, _ := http.NewRequestWithContext(ctx, "GET", c.URL+"/api/events", nil)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
			t.Error(ct)
		}
		var last contract.State
		var sawJob bool
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		for first := true; sc.Scan(); {
			line, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var s contract.State
			if err := json.Unmarshal([]byte(line), &s); err != nil {
				t.Fatal(err)
			}
			if !first && s.Seq < last.Seq {
				t.Error("events went backwards")
			}
			if first {
				first = false
				go c.Do("POST", "/api/launch", `{"map":"`+env.Missing+`"}`, nil)
			}
			if j := s.Job; j != nil {
				sawJob = true
				if j.Got > j.Total {
					t.Errorf("got %d of %d", j.Got, j.Total)
				}
			}
			if last = s; running(env.Missing)(s) {
				break
			}
		}
		if !sawJob || !running(env.Missing)(last) || last.Installed[env.Missing] <= 0 {
			t.Errorf("progress seen: %v, end: %+v", sawJob, last)
		}
	})

	test("switch map while running", Start{}, func(t *testing.T, c *Client, env Env) {
		c.Post("/api/launch", M{"map": env.Installed})
		c.Wait("running", running(env.Installed))
		if s := c.Post("/api/launch", M{"map": env.Missing}); s.Job == nil || !s.Job.Changing || s.Server == nil {
			t.Errorf("the server should keep running during the switch: %+v %+v", s.Job, s.Server)
		}
		c.Wait("on the new map", running(env.Missing))
	})

	test("cancel, and one launch at a time", Start{Slow: true}, func(t *testing.T, c *Client, env Env) {
		c.Post("/api/launch", M{"map": env.Missing})
		c.Refused(http.StatusConflict, "/api/launch", M{"map": env.Installed})
		if s := c.Post("/api/cancel", nil); s.Job != nil || s.Server != nil || s.Installed[env.Missing] != 0 {
			t.Errorf("%+v", s)
		}
		c.Post("/api/cancel", nil) // pressing twice is harmless
	})

	test("stop during a launch ends it", Start{Slow: true}, func(t *testing.T, c *Client, env Env) {
		c.Post("/api/launch", M{"map": env.Installed})
		c.Post("/api/stop", nil)
		time.Sleep(30 * time.Millisecond)
		if s := c.State(); s.Job != nil || s.Server != nil {
			t.Errorf("%+v %+v", s.Job, s.Server)
		}
	})

	test("failed download: message, retry, dismiss", Start{FailDownload: true}, func(t *testing.T, c *Client, env Env) {
		failed := func(s contract.State) bool { return s.Job != nil && s.Job.Error != "" }
		c.Post("/api/launch", M{"map": env.Missing})
		if s := c.Wait("failed", failed); s.Job.Map != env.Missing || s.Server != nil {
			t.Errorf("%+v", s.Job)
		}
		c.Post("/api/launch", M{"map": env.Missing})
		c.Wait("retry works", running(env.Missing))
		if s := c.Post("/api/dismiss", nil); s.Job != nil {
			t.Error("dismiss with nothing to dismiss should do nothing")
		}
	})

	test("settings: save, refuse, restart", Start{}, func(t *testing.T, c *Client, env Env) {
		want := settings.Recommended()
		want.Gravity = 600
		if s := c.Post("/api/settings", want); s.Settings != want || s.RestartNeeded {
			t.Errorf("%+v", s.Settings)
		}
		bad := want
		bad.Gravity, bad.ExtraCommands = 0, "sv_lan 0"
		if e := c.Refused(http.StatusUnprocessableEntity, "/api/settings", bad); e.Fields["gravity"] == "" || e.Fields["extraCommands"] == "" {
			t.Errorf("want a message per field: %+v", e)
		}
		c.Refused(http.StatusBadRequest, "/api/settings", M{"gravity": "lots"})
		c.Refused(http.StatusConflict, "/api/restart", nil)

		c.Post("/api/launch", M{"map": env.Installed})
		c.Wait("running", running(env.Installed))
		want.Tickrate = 100
		if s := c.Post("/api/settings", want); !s.RestartNeeded || s.Server.Tick != 66 {
			t.Errorf("a new tickrate must wait for a restart: %v %+v", s.RestartNeeded, s.Server)
		}
		c.Post("/api/restart", nil)
		if s := c.Wait("restarted", running(env.Installed)); s.Server.Tick != 100 || s.RestartNeeded {
			t.Errorf("%+v %v", s.Server, s.RestartNeeded)
		}
	})

	test("world records can be turned off", Start{}, func(t *testing.T, c *Client, env Env) {
		if len(c.State().Records) == 0 {
			t.Fatal("this needs a server with a record")
		}
		for _, r := range c.State().Records {
			if (r.Time > 0) == (r.Problem != "") {
				t.Errorf("want a time or a reason: %+v", r)
			}
		}
		want := settings.Recommended()
		want.WorldRecords = false
		if s := c.Post("/api/settings", want); len(s.Records) != 0 {
			t.Errorf("%v", s.Records)
		}
		want.WorldRecords = true
		if s := c.Post("/api/settings", want); len(s.Records) == 0 {
			t.Error("they should come back")
		}
	})

	test("favorites and completed", Start{}, func(t *testing.T, c *Client, env Env) {
		before := len(c.State().Favorites)
		if s := c.Post("/api/favorite", M{"map": env.Missing, "on": true}); len(s.Favorites) != before+1 {
			t.Errorf("%v", s.Favorites)
		}
		if s := c.Post("/api/favorite", M{"map": env.Missing, "on": false}); len(s.Favorites) != before {
			t.Errorf("%v", s.Favorites)
		}
		s := c.Post("/api/completed", M{"map": env.Missing, "on": true})
		if !strings.Contains(strings.Join(s.Completed, " "), env.Missing) {
			t.Errorf("%v", s.Completed)
		}
	})

	test("remove a map, but not the one being played", Start{}, func(t *testing.T, c *Client, env Env) {
		c.Post("/api/launch", M{"map": env.Installed})
		c.Wait("running", running(env.Installed))
		c.Refused(http.StatusConflict, "/api/remove", M{"map": env.Installed})
		c.Post("/api/stop", nil)
		if s := c.Post("/api/remove", M{"map": env.Installed}); s.Installed[env.Installed] != 0 {
			t.Errorf("%v", s.Installed)
		}
	})

	test("import a map, play it, remove it", Start{}, func(t *testing.T, c *Client, env Env) {
		maps := func() (list []catalog.Map) {
			_, b := c.Do("GET", "/api/maps", "", nil)
			if err := json.Unmarshal(b, &list); err != nil {
				t.Fatal(err)
			}
			return list
		}
		ask := func(path string, body any) (out map[string]string) {
			j, _ := json.Marshal(body)
			if code, b := c.Do("POST", path, string(j), nil); code != 200 || json.Unmarshal(b, &out) != nil {
				t.Fatalf("%s: %d %s", path, code, b)
			}
			return out
		}
		before, had := c.State(), len(maps())
		if p := ask("/api/setup/browse", M{"kind": "map"}); p["path"] != env.MapFile {
			t.Errorf("%v", p)
		}
		if n := ask("/api/import", M{"path": env.MapFile}); n["map"] != env.MapFileName {
			t.Errorf("%v", n)
		}
		s := c.State()
		if s.List == before.List || s.Installed[env.MapFileName] <= 0 || s.Importing {
			t.Errorf("list %d, then %d. %v %v", before.List, s.List, s.Installed, s.Importing)
		}
		list := maps()
		i := slices.IndexFunc(list, func(m catalog.Map) bool { return m.Name == env.MapFileName })
		if len(list) != had+1 || i < 0 || list[i].Kind != catalog.Custom || list[i].Picture != -1 || list[i].Zones {
			t.Fatalf("%d maps, the new one at %d", len(list), i)
		}

		c.Refused(http.StatusConflict, "/api/import", M{"path": env.MapFile})
		c.Refused(http.StatusConflict, "/api/import", M{"path": strings.Replace(env.MapFile, env.MapFileName, env.Missing, 1)})
		for _, p := range []string{"", "notes.txt", "surf a.bsp", "surf_a;quit.bsp"} {
			c.Refused(http.StatusConflict, "/api/import", M{"path": p})
		}

		c.Post("/api/launch", M{"map": env.MapFileName})
		c.Wait("running", running(env.MapFileName))
		c.Refused(http.StatusConflict, "/api/remove", M{"map": env.MapFileName})
		c.Post("/api/stop", nil)
		list2 := c.State().List
		if s := c.Post("/api/remove", M{"map": env.MapFileName}); s.Installed[env.MapFileName] != 0 || s.List == list2 || len(maps()) != had {
			t.Errorf("%v, %d maps", s.Installed, len(maps()))
		}
		c.Refused(http.StatusNotFound, "/api/launch", M{"map": env.MapFileName})
	})

	test("analytics: the runs and the drawing of a map", Start{}, func(t *testing.T, c *Client, env Env) {
		for _, m := range []string{env.Installed, env.Missing} {
			code, b := c.Do("GET", "/api/analysis?map="+m, "", nil)
			var a contract.Analysis
			if code != 200 || json.Unmarshal(b, &a) != nil || a.PB != 0 || a.Sections == nil || a.Gain != 0 {
				t.Errorf("%s: %d %s", m, code, b)
			}
		}
		j, _ := json.Marshal(M{"path": env.MapFile})
		if code, b := c.Do("POST", "/api/import", string(j), nil); code != 200 {
			t.Fatalf("%d %s", code, b)
		}
		code, b := c.Do("GET", "/api/mesh?map="+env.MapFileName, "", nil)
		if code != 200 || len(b) < 8 || uint64(len(b)) != 8+12*(uint64(binary.LittleEndian.Uint32(b))+uint64(binary.LittleEndian.Uint32(b[4:]))) {
			t.Errorf("%d, %d bytes", code, len(b))
		}
		var e contract.Error
		if code, b := c.Do("GET", "/api/mesh?map="+env.Missing, "", nil); code != http.StatusConflict || json.Unmarshal(b, &e) != nil || e.Message == "" {
			t.Errorf("not installed: %d %s", code, b)
		}
		for _, p := range []string{"analysis", "mesh"} {
			for _, m := range []string{"", "de_dust2", "..%2F..%2Fx"} {
				if code, b := c.Do("GET", "/api/"+p+"?map="+m, "", nil); code != http.StatusNotFound {
					t.Errorf("%s of %s: %d %s", p, m, code, b)
				}
			}
		}
	})

	test("an imported map has properties and a picture", Start{}, func(t *testing.T, c *Client, env Env) {
		j, _ := json.Marshal(M{"path": env.MapFile})
		if code, b := c.Do("POST", "/api/import", string(j), nil); code != 200 {
			t.Fatalf("%d %s", code, b)
		}
		n := env.MapFileName
		get := func() catalog.Map { m, _ := env.Catalog.ByName(n); return m }
		list := c.State().List
		if s := c.Post("/api/properties", M{"map": n, "tier": 4, "maxVelocity": 9000}); s.List == list || get().Tier != 4 || get().MaxVelocity != 9000 {
			t.Errorf("%+v", get())
		}
		c.Refused(http.StatusUnprocessableEntity, "/api/properties", M{"map": n, "tier": 9})
		c.Refused(http.StatusUnprocessableEntity, "/api/properties", M{"map": n, "maxVelocity": 5})
		c.Refused(http.StatusNotFound, "/api/properties", M{"map": env.Installed, "tier": 1})

		var pic bytes.Buffer
		if err := jpeg.Encode(&pic, image.NewGray(image.Rect(0, 0, 32, 18)), nil); err != nil {
			t.Fatal(err)
		}
		at := "/api/picture?map=" + n
		if code, _ := c.Do("GET", at, "", nil); code != http.StatusNotFound {
			t.Errorf("no picture yet: %d", code)
		}
		if code, b := c.Do("POST", at, pic.String(), nil); code != 200 || get().Image == "" {
			t.Fatalf("%d %s", code, b)
		}
		if code, b := c.Do("GET", at, "", nil); code != 200 || string(b) != pic.String() {
			t.Errorf("%d, %d bytes", code, len(b))
		}
		if code, _ := c.Do("POST", at, "<svg onload=x>", nil); code != http.StatusUnprocessableEntity {
			t.Errorf("not a picture: %d", code)
		}
		if code, _ := c.Do("POST", "/api/picture?map="+env.Installed, pic.String(), nil); code != http.StatusNotFound {
			t.Errorf("a map of ours: %d", code)
		}
		if code, _ := c.Do("POST", at, "", nil); code != 200 || get().Image != "" {
			t.Errorf("taken away: %d", code)
		}
		if code, _ := c.Do("GET", at, "", nil); code != http.StatusNotFound {
			t.Errorf("it is still there: %d", code)
		}
		c.Post("/api/seen", M{"map": env.Installed})
	})

	test("maps that are not in the list are refused everywhere", Start{}, func(t *testing.T, c *Client, _ Env) {
		for _, p := range []string{"launch", "favorite", "completed", "remove", "seen", "properties"} {
			for _, m := range []string{"", "de_dust2", "../../x", "surf_a;quit"} {
				c.Refused(http.StatusNotFound, "/api/"+p, M{"map": m})
			}
		}
	})

	test("first run: folders, then install", Start{FirstRun: true}, func(t *testing.T, c *Client, env Env) {
		s := c.State()
		if s.Setup.Done || s.Setup.GameDir == "" || s.Setup.RecommendedServerDir == "" || len(s.Setup.Parts) == 0 {
			t.Fatalf("%+v", s.Setup)
		}
		c.Refused(http.StatusConflict, "/api/launch", M{"map": env.Missing})
		check := func(kind, path string) (f contract.Folder) {
			j, _ := json.Marshal(M{"kind": kind, "path": path})
			if code, b := c.Do("POST", "/api/setup/check", string(j), nil); code != 200 || json.Unmarshal(b, &f) != nil || f.Message == "" {
				t.Errorf("%s: %d %s", j, code, b)
			}
			return f
		}
		if !check("game", env.GoodGame).OK || check("game", env.BadGame).OK || check("game", "").OK {
			t.Error("game folder check is wrong")
		}
		if f := check("server", env.NewServer); !f.OK || f.FreeBytes <= 0 {
			t.Errorf("%+v", f)
		}
		if f := check("server", env.OldServer); f.OK { // someone else's server is not ours to change
			t.Errorf("%+v", f)
		}
		if check("server", "").OK || check("server", `relative\folder`).OK {
			t.Error("a server folder needs a full path")
		}
		c.Refused(http.StatusBadRequest, "/api/setup/check", M{"kind": "other", "path": "x"})
		c.Refused(http.StatusBadRequest, "/api/setup/check", M{"kind": "map", "path": "x"})
		c.Refused(http.StatusConflict, "/api/import", M{"path": env.MapFile})
		c.Refused(http.StatusUnprocessableEntity, "/api/setup/install", M{"gameDir": env.BadGame, "serverDir": env.NewServer})
		c.Refused(http.StatusUnprocessableEntity, "/api/setup/install", M{"gameDir": env.GoodGame, "serverDir": env.OldServer})
		if s := c.Post("/api/setup/install", M{"gameDir": env.GoodGame, "serverDir": env.NewServer}); !s.Setup.Installing && !s.Setup.Done {
			t.Errorf("%+v", s.Setup)
		}
		s = c.Wait("installed", func(s contract.State) bool { return s.Setup.Done })
		if s.Setup.Installing || s.Setup.ServerDir != env.NewServer || s.Setup.GameDir != env.GoodGame {
			t.Errorf("%+v", s.Setup)
		}
		for _, p := range s.Setup.Parts {
			if p.Progress != 1 {
				t.Errorf("%s stopped at %v", p.Name, p.Progress)
			}
		}
		c.Post("/api/launch", M{"map": env.Missing})
		c.Wait("running", running(env.Missing))
	})

	test("first run: game not found", Start{FirstRun: true, NoGame: true}, func(t *testing.T, c *Client, _ Env) {
		if s := c.State(); s.Setup.GameDir != "" || s.Setup.Done {
			t.Errorf("%+v", s.Setup)
		}
	})

	test("uninstall stops everything and says so", Start{}, func(t *testing.T, c *Client, env Env) {
		c.Post("/api/launch", M{"map": env.Installed})
		c.Post("/api/uninstall", nil)
		c.Wait("removed", func(s contract.State) bool { return s.Removed && s.Server == nil && s.Job == nil })
	})

	test("diagnostics is text", Start{}, func(t *testing.T, c *Client, _ Env) {
		if code, b := c.Do("GET", "/api/diagnostics", "", nil); code != 200 || len(b) == 0 {
			t.Errorf("%d %q", code, b)
		}
	})

	test("other websites are kept out", Start{}, func(t *testing.T, c *Client, env Env) {
		body := `{"map":"` + env.Installed + `","on":true}`
		for name, h := range map[string]map[string]string{
			"no token":        {"X-Surf-Token": ""},
			"wrong token":     {"X-Surf-Token": "guess"},
			"another site":    {"Origin": "https://evil.example"},
			"hidden origin":   {"Origin": "null"},
			"cross-site":      {"Sec-Fetch-Site": "cross-site"},
			"rebound address": {"Host": "evil.example"},
			"similar address": {"Host": "mysurf.localhost.evil.example"},
		} {
			if code, _ := c.Do("POST", "/api/launch", body, h); code != http.StatusForbidden {
				t.Errorf("%s: got %d", name, code)
			}
		}
		for _, p := range []string{"/", "/api/state", "/api/events"} {
			if p != "/api/events" { // that one doesn't end
				for _, h := range []string{"mysurf.localhost", "mysurf.localhost:27080"} {
					if code, _ := c.Do("GET", p, "", map[string]string{"Host": h, "Origin": "http://" + h}); code != http.StatusOK {
						t.Errorf("%s through %s: got %d", p, h, code)
					}
				}
			}
			if code, _ := c.Do("GET", p, "", map[string]string{"Host": "evil.example:80"}); code != http.StatusForbidden {
				t.Errorf("%s through a rebound address: got %d", p, code)
			}
		}
		if code, _ := c.Do("GET", "/api/events", "", map[string]string{"Sec-Fetch-Site": "cross-site"}); code != http.StatusForbidden {
			t.Errorf("events from another site: got %d", code)
		}
		if s := c.State(); s.Job != nil || s.Server != nil {
			t.Error("a refused request still did something")
		}
		if code, _ := c.Do("POST", "/api/launch", body, map[string]string{"Content-Type": "text/plain"}); code != http.StatusUnsupportedMediaType {
			t.Errorf("form-style request: got %d", code)
		}
		if code, _ := c.Do("POST", "/api/favorite", `{"map":"`+strings.Repeat("a", 100000)+`"}`, nil); code != http.StatusBadRequest {
			t.Errorf("huge request: got %d", code)
		}
		if code, _ := c.Do("POST", "/api/nothing", "{}", nil); code != http.StatusNotFound {
			t.Errorf("unknown request: got %d", code)
		}
	})
}
