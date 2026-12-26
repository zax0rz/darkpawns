//go:build desktop && !(linux && gtk3)

package main

// Elsewhere the menus belong to the system and follow its appearance.
func paintMenus(bool) {}
