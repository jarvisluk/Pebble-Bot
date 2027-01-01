package diaglog

import kit "github.com/jarvisluk/pebble-kit/diaglog"

const (
	DefaultCapacity         = kit.DefaultCapacity
	DefaultMaxFileBytes     = kit.DefaultMaxFileBytes
	MaxMessageBytes         = kit.MaxMessageBytes
	MaxFieldsPerEntry       = kit.MaxFieldsPerEntry
	MaxFieldKeyBytes        = kit.MaxFieldKeyBytes
	MaxFieldValBytes        = kit.MaxFieldValBytes
	MaxBatchEntries         = kit.MaxBatchEntries
	DefaultMaxPostBodyBytes  = kit.DefaultMaxPostBodyBytes
	DefaultSpeedtestMaxBytes = kit.DefaultSpeedtestMaxBytes

	LevelDebug = kit.LevelDebug
	LevelInfo  = kit.LevelInfo
	LevelWarn  = kit.LevelWarn
	LevelError = kit.LevelError

	CategoryPerf      = kit.CategoryPerf
	CategoryDesktop   = kit.CategoryDesktop
	CategorySpeedtest = kit.CategorySpeedtest
	CategoryMesh      = kit.CategoryMesh
	CategoryRuntime   = kit.CategoryRuntime
	CategoryStorage   = kit.CategoryStorage
	CategoryMemory    = kit.CategoryMemory
)

type (
	Entry             = kit.Entry
	SourceSummary     = kit.SourceSummary
	QueryFilter       = kit.QueryFilter
	QueryResult       = kit.QueryResult
	Store             = kit.Store
	MeshQueryRequest  = kit.MeshQueryRequest
	MeshQueryResponse = kit.MeshQueryResponse
	MeshQueryResult   = kit.MeshQueryResult
	MeshClearResult   = kit.MeshClearResult
	MeshHooks         = kit.MeshHooks
	HTTPHandlerConfig = kit.HTTPHandlerConfig
	HTTPHandler       = kit.HTTPHandler
	SpeedtestConfig   = kit.SpeedtestConfig
	SpeedtestHandler  = kit.SpeedtestHandler
	TelemetryFunc     = kit.TelemetryFunc
	LatencyStats      = kit.LatencyStats
	LatencyBuckets    = kit.LatencyBuckets
	LatencyRegistry   = kit.LatencyRegistry
)

var (
	NewStore            = kit.NewStore
	NormalizeLevel      = kit.NormalizeLevel
	NormalizeSource     = kit.NormalizeSource
	NewHTTPHandler      = kit.NewHTTPHandler
	NewSpeedtestHandler = kit.NewSpeedtestHandler
	NewLatencyBuckets   = kit.NewLatencyBuckets
	NewLatencyRegistry  = kit.NewLatencyRegistry
	CloneEntryWithPeer  = kit.CloneEntryWithPeer
	CloneEntryWithHub   = kit.CloneEntryWithHub
	DedupeEntries       = kit.DedupeEntries
	MergeSources        = kit.MergeSources
	Emit                = kit.Emit
)
