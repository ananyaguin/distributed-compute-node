//go:build darwin && !cgo

package main

import "context"

// The macOS menu-bar icon needs cgo; builds without it run the app with its window only.
func runTray(ctx context.Context, _ context.CancelFunc, _ *desktop) { <-ctx.Done() }
