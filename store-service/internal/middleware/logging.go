package middleware

import (
	"net/http"
	"time"

	"github.com/1tsndre/mini-go-project/pkg/logger"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
)

type statusRecorder struct {
	http.ResponseWriter
	statusCode int
}

func (rec *statusRecorder) WriteHeader(code int) {
	rec.statusCode = code
	rec.ResponseWriter.WriteHeader(code)
}

func Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			start    = time.Now()
			recorder = &statusRecorder{ResponseWriter: w, statusCode: http.StatusOK}
		)

		next.ServeHTTP(recorder, r)

		logger.Info(r.Context(), constant.LogRequestCompleted, logger.Fields{
			"method":  r.Method,
			"path":    r.URL.Path,
			"status":  recorder.statusCode,
			"latency": time.Since(start).String(),
			"ip":      r.RemoteAddr,
		})
	})
}
