//go:build !darwin

package memory

type kqueueWatcher struct{}

func newDiskWatcher(dirs []trackedDir, files []trackedFile) *kqueueWatcher { return nil }
func (w *kqueueWatcher) isClean() bool                                     { return false }
func (w *kqueueWatcher) close()                                            {}
