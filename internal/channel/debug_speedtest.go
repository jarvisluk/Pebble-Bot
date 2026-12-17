package channel

import (
	"bot-hub/internal/diaglog"
	"net/http"
)

const maxSpeedtestBytes = diaglog.DefaultSpeedtestMaxBytes

func (s *HTTPServer) speedtestHTTPHandler() *diaglog.SpeedtestHandler {
	s.speedtestHandlerOnce.Do(func() {
		s.speedtestHandler = diaglog.NewSpeedtestHandler(diaglog.SpeedtestConfig{
			Store:  s.diagLogs,
			HostID: s.selfHostID,
			Telemetry: func(level, _ /* category */, msg string, fields map[string]string) {
				s.logDiag(level, diaglog.CategoryPerf, "desktop_"+msg, fields)
			},
		})
	})
	return s.speedtestHandler
}

func (s *HTTPServer) handleDebugSpeedtestGet(w http.ResponseWriter, r *http.Request) {
	s.speedtestHTTPHandler().HandleProbe(w, r)
}

func (s *HTTPServer) handleDebugSpeedtestPost(w http.ResponseWriter, r *http.Request) {
	s.speedtestHTTPHandler().HandleProbe(w, r)
}
