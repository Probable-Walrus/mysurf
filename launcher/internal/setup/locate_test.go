package setup

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"surflauncher/internal/settings"
)

func TestServerInstalledByHandIsUsed(t *testing.T) {
	for name, sub := range map[string]string{"in the folder": "", "in SteamCMD's own folder": "steamcmd/steamapps/common/Counter-Strike Source Dedicated Server"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if got := Locate(dir); got != dir {
				t.Fatalf("nothing installed: %s", got)
			}
			want := filepath.Join(dir, filepath.FromSlash(sub))
			os.MkdirAll(filepath.Join(want, "cstrike"), 0o755)
			os.WriteFile(filepath.Join(want, serverExe), nil, 0o755)
			os.WriteFile(filepath.Join(want, "cstrike", "steam.inf"), []byte("PatchVersion=1\r\n"), 0o644)
			if got := Locate(dir); got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
			w := newWorld(t)
			w.dir = want
			i := w.installer()
			i.steamcmdURL = "http://127.0.0.1:1/"
			if err := i.Install(context.Background(), maps, settings.Recommended(), nil); err != nil || !i.Done() {
				t.Fatal(err, i.Done())
			}
		})
	}
}
