//go:build !darwin

package mesh

type nativeBonjourRegistrar struct{}

func newNativeBonjourRegistrar() *nativeBonjourRegistrar { return nil }
func (r *nativeBonjourRegistrar) Sync(LANServiceInfo) bool { return false }
func (r *nativeBonjourRegistrar) Close()                 {}
