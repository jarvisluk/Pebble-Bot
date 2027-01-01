//go:build !darwin && !linux

package memory

type diskWatcher struct{}

func newDiskWatcher(dirs []trackedDir, files []trackedFile) *diskWatcher { return nil }
func (w *diskWatcher) isClean() bool                                     { return false }
func (w *diskWatcher) close()                                            {}
