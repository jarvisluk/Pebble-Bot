//go:build (!darwin || !cgo) && !linux && !windows

package desktop

import "context"

func mainDisplayMetrics(_ context.Context) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	return 0, 0, displayBounds{}, false
}
func mainDisplayMetricsWithEnv(ctx context.Context, _ []string) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	return mainDisplayMetrics(ctx)
}
func macDisplayIsAsleep() bool { return false }

func listDisplaysWithEnv(_ context.Context, _ []string) []DisplayInfo { return nil }
