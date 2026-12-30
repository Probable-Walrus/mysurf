package app

import (
	"context"
	"errors"
	"log"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/catalog"
	"surflauncher/internal/gameserver"
	"surflauncher/internal/setup"
)

func (b *Backend) Launch(name string) error { return b.launch(name, false) }

func (b *Backend) Restart() error {
	b.mu.Lock()
	srv := b.s.Server
	b.mu.Unlock()
	if srv == nil {
		return conflict("The server isn't running.")
	}
	return b.launch(srv.Map, true)
}

func (b *Backend) launch(name string, restart bool) (err error) {
	m, ok := b.o.Catalog.ByName(name)
	if !ok {
		return problem(404, "That map is not in the list.")
	}
	j := &job{}
	b.change(func(s *contract.State) {
		switch {
		case !s.Setup.Done || s.Setup.Installing:
			err = conflict("Finish setup first.")
		case b.job != nil:
			err = conflict("A launch is already in progress.")
		case s.Updates.Busy:
			err = conflict("The plugins are being changed. Try again in a minute.")
		case b.ctx.Err() != nil:
			err = conflict("MySurf is closing.")
		}
		if err != nil {
			return
		}
		if restart {
			s.Server, b.stopping = nil, true
		}
		s.Job = &contract.Job{Map: name, Step: contract.StepDownload, Total: m.DownloadSize, Changing: s.Server != nil}
		if s.Installed[name] > 0 {
			s.Job.Step = contract.StepServer
		}
		j.ctx, j.cancel = context.WithCancel(b.ctx)
		b.job = j
	})
	if err == nil {
		go b.runLaunch(j, m)
	}
	return err
}

func (b *Backend) runLaunch(j *job, m catalog.Map) {
	defer j.cancel()
	b.busy.Lock()
	defer b.busy.Unlock()
	b.settle()
	what, err := b.doLaunch(j, m)
	if j.ctx.Err() == nil && err != nil {
		log.Printf("%s: %v", what, err)
		d := detail(err)
		if d == "" {
			d = "Try again. If it keeps happening, copy diagnostics from Settings, Advanced."
		}
		b.step(j, func(s *contract.State) { s.Job.Error, s.Job.Detail, b.job = what, d, nil })
	} else {
		b.step(j, func(s *contract.State) { s.Job, b.job = nil, nil })
	}
}

func (b *Backend) doLaunch(j *job, m catalog.Map) (what string, err error) {
	at := b.at
	err = at.maps.Install(j.ctx, m, func(got, total int64) {
		b.step(j, func(s *contract.State) {
			s.Job.Step, s.Job.Got, s.Job.Total = contract.StepDownload, min(got, total), total
		})
	})
	if err != nil {
		return "Couldn't download " + m.Name, err
	}
	b.look()

	// The game may have been updated since, also while the server was running.
	if game, server := setup.ServerVersion(at.Game), setup.ServerVersion(at.Server); game != "" && game != server && b.triedUpdate != game+" "+server {
		ok := b.step(j, func(s *contract.State) {
			s.Server = nil
			s.Job.Step, s.Job.Changing, s.Job.Updating, s.Job.Got, s.Job.Total = contract.StepServer, false, true, 0, 100
		})
		if !ok {
			return "", j.ctx.Err()
		}
		if err := at.server.Stop(); err != nil {
			return "Couldn't update the game server", err
		}
		if err := at.setup.UpdateServer(j.ctx, func(p float64) { b.step(j, func(s *contract.State) { s.Job.Got = int64(p * 100) }) }); err != nil {
			return "Couldn't update the game server", err
		}
		if now := setup.ServerVersion(at.Server); now != game {
			log.Printf("the game has version %s, and Steam's newest server has %s", game, now)
			b.triedUpdate = game + " " + now
		}
	}

	st := at.server.Status()
	if !b.step(j, func(s *contract.State) {
		s.Job.Step, s.Job.Updating, s.Job.Changing = contract.StepServer, false, st.Running // it can have stopped during a long download
	}) {
		return "", j.ctx.Err()
	}
	if st.Running && st.Map != m.Name {
		if err := at.server.ChangeMap(j.ctx, m.Name); err != nil {
			return "Couldn't change to " + m.Name, err
		}
	} else if !st.Running {
		want := b.set.Get()
		if err := at.setup.Configure(b.o.Catalog.Maps(), want); err != nil {
			return "Couldn't start the server", err
		}
		off := at.setup.CheckData(j.ctx)
		if err := at.server.Start(j.ctx, m.Name, want.LaunchArgs()); err != nil {
			return "Couldn't start the server", err
		}
		b.mu.Lock()
		b.live, b.off = want, off
		b.mu.Unlock()
		go b.watchTimes(at)
	}
	now := at.server.Status()
	if !b.step(j, func(s *contract.State) {
		s.Job.Step = contract.StepGame
		if now.Running {
			s.Server = &contract.Server{Map: m.Name, Tick: b.live.Tickrate, Connect: "connect " + now.Connect, Off: b.off}
		}
		if !st.Running || st.Map != m.Name {
			b.ownVelocity = false
		}
	}) {
		if !st.Running { // cancelled just when it was ready
			at.server.Stop()
		}
		return "", j.ctx.Err()
	}
	if !now.Running {
		return "Couldn't start the server", &gameserver.Problem{Detail: "The server stopped right after starting."}
	}
	b.lookForRecord(at, m)
	if err := b.lib.Played(m.Name); err != nil {
		log.Print("recent maps: ", err)
	}
	b.mu.Lock()
	changed := b.live != b.set.Get()
	if m.Kind == catalog.Custom && st.Running && st.Map != m.Name { // it can have been changed since the server started
		b.ownVelocity, changed = true, true
	}
	b.mu.Unlock()
	if changed {
		b.apply()
	}

	if st.Running && st.Map != m.Name && st.Players > 0 {
		return "", nil
	}
	if err := b.o.OpenGame(now.Connect); err != nil {
		log.Print("opening the game: ", err)
		return "Couldn't open Counter-Strike: Source", &gameserver.Problem{Detail: "The server is running. Open the game yourself and use Copy connect command."}
	}
	// Someone who has trouble joining can see the connect command all the while.
	tick := time.NewTicker(min(b.o.JoinWait, 250*time.Millisecond))
	defer tick.Stop()
	for end := time.Now().Add(b.o.JoinWait); time.Now().Before(end); {
		s := at.server.Status()
		if s.Stopped == gameserver.Crashed {
			return "The server stopped unexpectedly", &gameserver.Problem{Detail: "Copy diagnostics from Settings, Advanced has its last messages.", Log: at.server.LogEnd(15)}
		}
		if s.Players > 0 || !s.Running {
			break
		}
		select {
		case <-tick.C:
		case <-j.ctx.Done():
			return "", j.ctx.Err()
		}
	}
	return "", nil
}

func (b *Backend) lookForRecord(at *place, m catalog.Map) {
	if !b.set.Get().WorldRecords || m.Name == "" || b.ctx.Err() != nil {
		return
	}
	b.behind.Add(1)
	go func() {
		defer b.behind.Done()
		defer func() { // the run and the map come from outside: a mistake in reading them must not end the app and the server
			if r := recover(); r != nil {
				log.Printf("world record: reading stopped: %v", r)
			}
		}()
		b.looking.Lock()
		defer b.looking.Unlock()
		if err := at.wrs.Update(b.ctx, m, at.maps.File(m.Name)); err != nil {
			log.Print("world record: ", err)
		}
		all := at.wrs.All()
		b.change(func(s *contract.State) {
			if b.at == at {
				s.Records = all
			}
		})
	}()
}

func (b *Backend) watchTimes(at *place) {
	last, before := time.Now(), ""
	defer func() { b.lookAtRuns(at, before) }()
	for at.server.Status().Running {
		select {
		case <-time.After(min(b.o.RefreshTimes, time.Second)):
		case <-b.ctx.Done():
			return
		}
		b.lookAtSwitch(at)
		now := at.server.Status().Map
		b.lookAtRuns(at, before, now) // one can be finished just before the map changes
		before = now
		if time.Since(last) < b.o.RefreshTimes {
			continue
		}
		last = time.Now()
		b.lookAtTimes(at)
		if m, ok := b.o.Catalog.ByName(at.server.Status().Map); ok {
			if err := at.runs.Tidy(m.Name); err != nil {
				log.Print("old runs: ", err)
			}
		}
	}
}

func (b *Backend) serverChanged(at *place) {
	st := at.server.Status()
	b.change(func(s *contract.State) {
		if b.at != at || s.Server == nil {
			return
		}
		switch {
		case st.Running && b.job == nil && st.Map != s.Server.Map:
			srv := *s.Server
			srv.Map = st.Map
			s.Server = &srv
		case st.Stopped != "":
			if st.Stopped == gameserver.Crashed && b.job == nil { // a job reports it itself
				s.Job = &contract.Job{Map: s.Server.Map, Step: contract.StepServer, Error: "The server stopped unexpectedly", Detail: "Your times are kept. Copy diagnostics from Settings, Advanced has the server's last messages."}
				log.Print("the server stopped unexpectedly\n", at.server.LogEnd(15))
			}
			s.Server = nil
		}
	})
}

func (b *Backend) drop(s *contract.State) {
	if b.job != nil {
		b.job.cancel()
	}
	b.job, s.Job = nil, nil
}

func (b *Backend) Cancel() error {
	b.change(b.drop)
	return nil
}

func (b *Backend) Dismiss() error {
	b.change(func(s *contract.State) {
		if b.job == nil {
			s.Job = nil
		}
	})
	return nil
}

func (b *Backend) Stop() error {
	b.change(func(s *contract.State) {
		b.drop(s)
		s.Server, b.stopping = nil, true
	})
	go func() {
		b.busy.Lock()
		defer b.busy.Unlock()
		b.settle()
	}()
	return nil
}

func (b *Backend) settle() {
	b.mu.Lock()
	stop, at := b.stopping, b.at
	b.mu.Unlock()
	if !stop {
		return
	}
	if at != nil {
		if err := at.server.Stop(); err != nil && !errors.Is(err, context.Canceled) {
			log.Print(err)
		}
		b.lookAtSwitch(at)
		b.lookAtTimes(at)
	}
	b.mu.Lock()
	b.stopping = false
	b.mu.Unlock()
}
