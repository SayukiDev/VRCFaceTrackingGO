//go:build !windows

package chime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// players are the command line players tried in order, with the
// arguments that go before the file name.
var players = func() [][]string {
	if runtime.GOOS == "darwin" {
		return [][]string{{"afplay"}}
	}
	return [][]string{{"pw-play"}, {"paplay"}, {"aplay", "-q"}}
}()

var setup struct {
	sync.Once
	player []string
	files  [cueCount]string
	err    error
}

// prepare finds a player and writes the cues where it can read them.
func prepare() {
	for _, p := range players {
		if path, err := exec.LookPath(p[0]); err == nil {
			setup.player = append([]string{path}, p[1:]...)
			break
		}
	}
	if setup.player == nil {
		setup.err = errors.New("no audio player found (pw-play, paplay or aplay)")
		return
	}
	dir, err := os.MkdirTemp("", "vrcftgo-chime-")
	if err != nil {
		setup.err = err
		return
	}
	for c := range cueCount {
		path := filepath.Join(dir, c.String()+".wav")
		if err := os.WriteFile(path, wavs[c], 0o600); err != nil {
			setup.err = err
			return
		}
		setup.files[c] = path
	}
}

func play(c Cue) error {
	setup.Do(prepare)
	if setup.err != nil {
		return setup.err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	cmd := exec.CommandContext(ctx, setup.player[0], append(setup.player[1:], setup.files[c])...)
	if err := cmd.Start(); err != nil {
		cancel()
		return err
	}
	go func() {
		defer cancel()
		_ = cmd.Wait()
	}()
	return nil
}
