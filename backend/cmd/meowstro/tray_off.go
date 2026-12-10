//go:build !tray

package main

// runApp runs the node directly (no menu-bar icon).
func runApp(o options) error { return serve(o, nil) }
