//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	winRunRegPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	winAutostartKey = "Pebble"
)

func isAutostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, winRunRegPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(winAutostartKey)
	return err == nil && val != ""
}

func setAutostartEnabled(enabled bool, hidden bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, winRunRegPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enabled {
		err = k.DeleteValue(winAutostartKey)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(winAutostartKey, formatAutostartExecLine(exe, hidden))
}
