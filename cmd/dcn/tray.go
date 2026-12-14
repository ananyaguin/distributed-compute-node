//go:build !darwin || cgo

package main

import (
	"context"

	"dcn/internal/appicon"
	"fyne.io/systray"
)

// runTray shows dcn's tray icon until Quit or ctx ends.
func runTray(ctx context.Context, quit context.CancelFunc, d *desktop) {
	systray.Run(func() {
		icon := appicon.PNG(64)
		if isWindows {
			icon = appicon.ICO()
		}
		systray.SetIcon(icon)
		systray.SetTooltip("SWARM AI")
		open := systray.AddMenuItem("Open SWARM AI", "Show the SWARM AI window")
		pause := systray.AddMenuItemCheckbox("Pause sharing", "This computer takes no new work", d.state().Paused)
		systray.AddSeparator()
		exit := systray.AddMenuItem("Quit SWARM AI", "Stop sharing until SWARM AI starts again")
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					openWindow("http://" + appAddr + "/")
				case <-pause.ClickedCh:
					p := !d.state().Paused
					d.setSettings(func(s *appSettings) { s.Paused = p })
					if p {
						pause.Check()
					} else {
						pause.Uncheck()
					}
				case <-exit.ClickedCh:
					quit()
				case <-ctx.Done():
					systray.Quit()
					return
				}
			}
		}()
	}, nil)
}
