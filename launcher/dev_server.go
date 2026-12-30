package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"surflauncher/internal/catalog"
	"surflauncher/internal/gameserver"
	"surflauncher/internal/mapstore"
	"surflauncher/internal/serverpack"
	"surflauncher/internal/settings"
	"surflauncher/internal/setup"
	"surflauncher/internal/steam"
)

func loadPack(file string) (*serverpack.Pack, error) {
	if file == "" {
		return serverpack.Load()
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return serverpack.Read(b)
}

// folders finds the game, and the usual server folder if none was given.
func folders(game string, server *string) (string, error) {
	dir, ok := steam.FindGame()
	if game != "" {
		if dir, ok = steam.CheckGame(game); !ok {
			return "", fmt.Errorf("Counter-Strike: Source isn't in %s", game)
		}
	}
	if !ok {
		return "", errors.New("Counter-Strike: Source was not found")
	}
	if *server == "" {
		*server = filepath.Join(filepath.VolumeName(dir)+string(filepath.Separator), "SurfServer")
	}
	*server = setup.Locate(*server)
	return dir, nil
}

func devSetup(args []string) error {
	fs := flag.NewFlagSet("dev setup", flag.ExitOnError)
	game := fs.String("game", "", "game folder")
	server := fs.String("server", "", "server folder")
	packFile := fs.String("pack", "", "another pack from build-serverpack")
	fs.Parse(args)
	dir, err := folders(*game, server)
	if err != nil {
		return err
	}
	to, err := setup.CheckDir(*server, dir, *server) // named on the command line, so it counts as ours
	if err != nil {
		return err
	}
	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	pack, err := loadPack(*packFile)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fmt.Printf("Game:   %s\nServer: %s\n", dir, to)
	at, last := -1, time.Time{}
	err = setup.New(to, pack).Install(ctx, cat.Maps(), settings.Recommended(), func(part int, p float64) {
		if part != at {
			if at >= 0 {
				fmt.Println()
			}
			at, last = part, time.Time{}
		}
		if p == 1 || time.Since(last) > time.Second/2 {
			last = time.Now()
			fmt.Printf("\r%-12s %3.0f%% ", setup.PartNames[part], p*100)
		}
	})
	fmt.Println()
	return err
}

func devStart(args []string) error {
	fs := flag.NewFlagSet("dev start", flag.ExitOnError)
	game := fs.String("game", "", "game folder")
	server := fs.String("server", "", "server folder")
	tick := fs.Int("tick", 66, "66 or 100")
	console := fs.Bool("console", false, "type server commands here")
	packFile := fs.String("pack", "", "another pack from build-serverpack")
	if len(args) == 0 {
		return errors.New("which map?")
	}
	name := args[0]
	fs.Parse(args[1:])
	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	m, ok := cat.ByName(name)
	if !ok {
		return fmt.Errorf("%s is not in the map list", name)
	}
	dir, err := folders(*game, server)
	if err != nil {
		return err
	}
	pack, err := loadPack(*packFile)
	if err != nil {
		return err
	}
	want := settings.Recommended()
	want.Tickrate = *tick
	if e := want.Validate(); len(e) > 0 {
		return e
	}
	in := setup.New(*server, pack)
	if !in.Done() {
		return errors.New("run dev setup first")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if a, b := setup.ServerVersion(dir), setup.ServerVersion(*server); a != "" && a != b {
		fmt.Printf("Updating the server from %s to %s\n", b, a)
		if err := in.UpdateServer(ctx, nil); err != nil {
			return err
		}
	}
	if err := mapstore.New(*server, dir).Install(ctx, m, func(int64, int64) {}); err != nil {
		return err
	}
	if err := in.Configure(cat.Maps(), want); err != nil {
		return err
	}
	if off := in.CheckData(ctx); len(off) > 0 {
		fmt.Println("Off until updated for this game version:", strings.Join(off, ", "))
	}
	ended := make(chan struct{}, 1)
	var s *gameserver.Server
	s = gameserver.New(*server, func() {
		if s.Status().Stopped != "" {
			select {
			case ended <- struct{}{}:
			default:
			}
		}
	})
	if err := s.Start(ctx, name, want.LaunchArgs()); err != nil {
		return err
	}
	fmt.Println("connect", s.Status().Connect)
	if *console {
		go func() {
			for in := bufio.NewScanner(os.Stdin); in.Scan(); {
				out, err := s.Command(ctx, in.Text())
				if err != nil {
					fmt.Println("error:", err)
				}
				fmt.Println(out)
			}
		}()
	}
	select {
	case <-ctx.Done():
		err = s.Stop()
	case <-ended:
	}
	fmt.Println("Stopped:", s.Status().Stopped)
	return err
}
