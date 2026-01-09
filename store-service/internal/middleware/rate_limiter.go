package middleware

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/1tsndre/mini-go-project/pkg/response"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type RateLimiter struct {
	client *redis.Client
}

func NewRateLimiter(client *redis.Client) *RateLimiter {
	return &RateLimiter{client: client}
}

func (rl *RateLimiter) Limit(limit int, keyType string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var (
				ctx         = r.Context()
				now         = time.Now().UnixMilli()
				windowStart = now - constant.RateLimitWindow.Milliseconds()
				requester   = GetUserID(ctx)
				pipe        = rl.client.Pipeline()
			)

			if requester == "" {
				requester = r.RemoteAddr
				if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
					requester = host
				}
			}

			// Sliding window: drop entries older than the window, add this request, then count.
			key := fmt.Sprintf(constant.KeyRateLimit, keyType, requester)
			pipe.ZRemRangeByScore(ctx, key, "0", strconv.FormatInt(windowStart, 10))
			pipe.ZAdd(ctx, key, redis.Z{Score: float64(now), Member: uuid.NewString()})
			card := pipe.ZCard(ctx, key)
			pipe.Expire(ctx, key, constant.RateLimitWindow)

			if _, err := pipe.Exec(ctx); err != nil {
				// Login and register fail closed: login needs Redis anyway, and failing open would allow unlimited password guessing.
				if keyType == constant.RateLimitKeyLogin {
					response.Failure(w, http.StatusServiceUnavailable, BuildMeta(r), response.Error{Code: constant.ErrCodeServiceUnavailable, Message: constant.MsgAuthUnavailable})
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			count := int(card.Val())
			w.Header().Set(constant.HeaderRateLimitLimit, strconv.Itoa(limit))
			w.Header().Set(constant.HeaderRateLimitRemaining, strconv.Itoa(max(limit-count, 0)))
			w.Header().Set(constant.HeaderRateLimitReset, strconv.FormatInt(time.Now().Add(constant.RateLimitWindow).Unix(), 10))

			if count > limit {
				response.Failure(w, http.StatusTooManyRequests, BuildMeta(r), response.Error{Code: constant.ErrCodeRateLimited, Message: constant.MsgRateLimitExceeded})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
