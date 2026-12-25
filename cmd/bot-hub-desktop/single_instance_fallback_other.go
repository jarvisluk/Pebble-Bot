//go:build !linux && !darwin

package main

import "github.com/wailsapp/wails/v3/pkg/application"

type fallbackSingleInstanceGuard struct{}

func acquireFallbackSingleInstance(
	_ string,
	_ []string,
	_ bool,
	_ func(application.SecondInstanceData),
) (*fallbackSingleInstanceGuard, bool, error) {
	return nil, false, nil
}

func (g *fallbackSingleInstanceGuard) Close() {}
