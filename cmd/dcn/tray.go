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
		systray.SetTooltip("dcn")
		open := systray.AddMenuItem("Open dcn", "Show the dcn window")
		pause := systray.AddMenuItemCheckbox("Pause sharing", "This computer takes no new work", d.state().Paused)
		systray.AddSeparator()
		exit := systray.AddMenuItem("Quit dcn", "Stop sharing until dcn starts again")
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
