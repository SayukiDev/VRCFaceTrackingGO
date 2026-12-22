package chime

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	sndAsync     = 0x0001
	sndNoDefault = 0x0002
	sndMemory    = 0x0004
)

var playSound = windows.NewLazySystemDLL("winmm.dll").NewProc("PlaySoundW")

// play hands the WAV to the system mixer. The data must stay valid while
// it plays, which it does: wavs is never changed or freed.
func play(c Cue) error {
	if err := playSound.Find(); err != nil {
		return err
	}
	ok, _, _ := playSound.Call(uintptr(unsafe.Pointer(&wavs[c][0])), 0, sndAsync|sndNoDefault|sndMemory)
	if ok == 0 {
		return errors.New("PlaySound failed")
	}
	return nil
}
