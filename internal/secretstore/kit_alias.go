package secretstore

import kit "github.com/jarvisluk/pebble-kit/secretstore"

const (
	RedactedPlaceholder = kit.RedactedPlaceholder
	RelDir              = kit.RelDir
	RefPrefix           = kit.RefPrefix
	DefaultTTL          = kit.DefaultTTL
	MaxTTL              = kit.MaxTTL
	MinTTL              = kit.MinTTL
)

var (
	ErrRefNotFound = kit.ErrRefNotFound
	ErrRefMismatch = kit.ErrRefMismatch
	ErrStoreClosed = kit.ErrStoreClosed

	New                    = kit.New
	NormalizeTTL           = kit.NormalizeTTL
	NewRedactWriter        = kit.NewRedactWriter
	ExtractHost            = kit.ExtractHost
	FindOnePasswordMatches = kit.FindOnePasswordMatches
	ReadOnePasswordItem    = kit.ReadOnePasswordItem
)

type (
	Store         = kit.Store
	RedactWriter  = kit.RedactWriter
	ProviderMatch = kit.ProviderMatch
	FieldMapping  = kit.FieldMapping
)
