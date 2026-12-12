// Package instance keeps SlimChat to one running copy. A second launch (e.g.
// double-clicking the exe while SlimChat sits in the tray) asks the running
// copy to show its window, then exits.
package instance

import (
	"golang.org/x/sys/windows"
)

type Instance struct {
	Primary bool
	// Show receives a value each time another launch asks this copy to show
	// its window (primary only).
	Show <-chan struct{}

	event windows.Handle
}

// Acquire claims the single-instance mutex named name. The primary copy gets
// Primary=true and a Show channel; any other copy gets Primary=false.
func Acquire(name string) (*Instance, error) {
	mname, _ := windows.UTF16PtrFromString(`Local\` + name)
	ename, _ := windows.UTF16PtrFromString(`Local\` + name + "-show")
	_, err := windows.CreateMutex(nil, false, mname)
	if err == windows.ERROR_ALREADY_EXISTS {
		ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, ename)
		if err != nil {
			return nil, err
		}
		return &Instance{event: ev}, nil
	}
	if err != nil {
		return nil, err
	}
	ev, err := windows.CreateEvent(nil, 0, 0, ename) // auto-reset
	if err != nil {
		return nil, err
	}
	show := make(chan struct{}, 1)
	go func() {
		for {
			if ev, _ := windows.WaitForSingleObject(ev, windows.INFINITE); ev != windows.WAIT_OBJECT_0 {
				return
			}
			select {
			case show <- struct{}{}:
			default: // a show is already pending
			}
		}
	}()
	return &Instance{Primary: true, Show: show, event: ev}, nil
}

// SignalShow asks the primary copy to show its window.
func (i *Instance) SignalShow() error {
	return windows.SetEvent(i.event)
}
