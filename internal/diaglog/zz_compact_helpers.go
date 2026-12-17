// GENERATED FROM pebble-kit/diaglog/zz_compact_helpers.go
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-diaglog.sh to update.

package diaglog

func zzIf(c bool, fn func()) {
	if c {
		fn()
	}
}
