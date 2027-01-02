//go:build !windows

package main

func (d *desktop) newPlatformWinChrome() *winChromeController {
	return nil
}
