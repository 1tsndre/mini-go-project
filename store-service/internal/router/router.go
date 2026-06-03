package router

import (
	"net/http"
	"strings"
	"time"

	"github.com/1tsndre/mini-go-project/pkg/jwt"
	"github.com/1tsndre/mini-go-project/pkg/response"
	"github.com/1tsndre/mini-go-project/store-service/internal/config"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/handler"
	"github.com/1tsndre/mini-go-project/store-service/internal/middleware"
	"github.com/redis/go-redis/v9"
)

type middlewareFunc = func(http.Handler) http.Handler

type Handlers struct {
	Auth     *handler.AuthHandler
	Store    *handler.StoreHandler
	Category *handler.CategoryHandler
	Product  *handler.ProductHandler
	Cart     *handler.CartHandler
	Order    *handler.OrderHandler
	Review   *handler.ReviewHandler
}

func NewRouter(
	handlers Handlers,
	jwtManager *jwt.JWTManager,
	redisClient *redis.Client,
	uploadDir string,
	maxBodyBytes int64,
	requestTimeout time.Duration,
	rateCfg config.RateConfig,
) http.Handler {
	var (
		mux         = http.NewServeMux()
		rateLimiter = middleware.NewRateLimiter(redisClient)
		loginRate   = rateLimiter.Limit(rateCfg.Login, constant.RateLimitKeyLogin)
		publicRate  = rateLimiter.Limit(rateCfg.Public, constant.RateLimitKeyPublic)
		authRate    = rateLimiter.Limit(rateCfg.Auth, constant.RateLimitKeyAuth)
		auth        = middleware.Auth(jwtManager)

		public   = []middlewareFunc{publicRate}
		login    = []middlewareFunc{loginRate}
		session  = []middlewareFunc{authRate}
		loggedIn = []middlewareFunc{auth, authRate}
		buyer    = []middlewareFunc{auth, middleware.RequireRole(constant.RoleBuyer), authRate}
		seller   = []middlewareFunc{auth, middleware.RequireRole(constant.RoleSeller), authRate}
		admin    = []middlewareFunc{auth, middleware.RequireRole(constant.RoleAdmin), authRate}
	)

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		meta := middleware.BuildMeta(r)
		response.Success(w, http.StatusOK, map[string]string{"status": "ok"}, meta)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		response.Failure(w, http.StatusNotFound, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeNotFound, Message: constant.MsgNotFound})
	})

	mux.Handle("GET /uploads/", http.StripPrefix("/uploads/", fileServer(uploadDir)))
	mux.Handle("GET /docs/", http.StripPrefix("/docs/", fileServer("./docs")))

	mux.Handle("POST /api/v1/auth/register", middleware.Chain(http.HandlerFunc(handlers.Auth.Register), login...))
	mux.Handle("POST /api/v1/auth/login", middleware.Chain(http.HandlerFunc(handlers.Auth.Login), login...))
	mux.Handle("POST /api/v1/auth/refresh", middleware.Chain(http.HandlerFunc(handlers.Auth.Refresh), session...))
	mux.Handle("POST /api/v1/auth/logout", middleware.Chain(http.HandlerFunc(handlers.Auth.Logout), session...))

	mux.Handle("POST /api/v1/stores", middleware.Chain(http.HandlerFunc(handlers.Store.CreateStore), buyer...))
	mux.Handle("GET /api/v1/stores/me", middleware.Chain(http.HandlerFunc(handlers.Store.GetMyStore), loggedIn...))
	mux.Handle("GET /api/v1/stores/{id}", middleware.Chain(http.HandlerFunc(handlers.Store.GetStore), public...))
	mux.Handle("PUT /api/v1/stores/{id}", middleware.Chain(http.HandlerFunc(handlers.Store.UpdateStore), seller...))
	mux.Handle("POST /api/v1/stores/{id}/logo", middleware.Chain(http.HandlerFunc(handlers.Store.UploadLogo), seller...))

	mux.Handle("POST /api/v1/categories", middleware.Chain(http.HandlerFunc(handlers.Category.CreateCategory), admin...))
	mux.Handle("GET /api/v1/categories", middleware.Chain(http.HandlerFunc(handlers.Category.GetCategories), public...))
	mux.Handle("PUT /api/v1/categories/{id}", middleware.Chain(http.HandlerFunc(handlers.Category.UpdateCategory), admin...))
	mux.Handle("DELETE /api/v1/categories/{id}", middleware.Chain(http.HandlerFunc(handlers.Category.DeleteCategory), admin...))

	mux.Handle("POST /api/v1/products", middleware.Chain(http.HandlerFunc(handlers.Product.CreateProduct), seller...))
	mux.Handle("GET /api/v1/products", middleware.Chain(http.HandlerFunc(handlers.Product.GetProducts), public...))
	mux.Handle("GET /api/v1/products/{id}", middleware.Chain(http.HandlerFunc(handlers.Product.GetProduct), public...))
	mux.Handle("PUT /api/v1/products/{id}", middleware.Chain(http.HandlerFunc(handlers.Product.UpdateProduct), seller...))
	mux.Handle("DELETE /api/v1/products/{id}", middleware.Chain(http.HandlerFunc(handlers.Product.DeleteProduct), seller...))
	mux.Handle("POST /api/v1/products/{id}/image", middleware.Chain(http.HandlerFunc(handlers.Product.UploadImage), seller...))

	mux.Handle("POST /api/v1/products/{id}/reviews", middleware.Chain(http.HandlerFunc(handlers.Review.CreateReview), buyer...))
	mux.Handle("GET /api/v1/products/{id}/reviews", middleware.Chain(http.HandlerFunc(handlers.Review.GetProductReviews), public...))

	mux.Handle("GET /api/v1/cart", middleware.Chain(http.HandlerFunc(handlers.Cart.GetCart), buyer...))
	mux.Handle("POST /api/v1/cart/items", middleware.Chain(http.HandlerFunc(handlers.Cart.AddItem), buyer...))
	mux.Handle("PUT /api/v1/cart/items/{product_id}", middleware.Chain(http.HandlerFunc(handlers.Cart.UpdateItem), buyer...))
	mux.Handle("DELETE /api/v1/cart/items/{product_id}", middleware.Chain(http.HandlerFunc(handlers.Cart.RemoveItem), buyer...))

	mux.Handle("POST /api/v1/orders", middleware.Chain(http.HandlerFunc(handlers.Order.Checkout), buyer...))
	mux.Handle("GET /api/v1/orders", middleware.Chain(http.HandlerFunc(handlers.Order.GetOrders), loggedIn...))
	mux.Handle("GET /api/v1/orders/{id}", middleware.Chain(http.HandlerFunc(handlers.Order.GetOrder), loggedIn...))
	mux.Handle("PUT /api/v1/orders/{id}/cancel", middleware.Chain(http.HandlerFunc(handlers.Order.CancelOrder), loggedIn...))
	mux.Handle("GET /api/v1/orders/{id}/payment", middleware.Chain(http.HandlerFunc(handlers.Order.GetOrderPayment), loggedIn...))

	mux.Handle("GET /api/v1/seller/orders", middleware.Chain(http.HandlerFunc(handlers.Order.GetSellerOrders), seller...))
	mux.Handle("PUT /api/v1/orders/{id}/status", middleware.Chain(http.HandlerFunc(handlers.Order.UpdateOrderStatus), seller...))

	return middleware.Chain(mux,
		middleware.RequestID,
		middleware.Logging,
		middleware.MaxBodyBytes(maxBodyBytes),
		middleware.Timeout(requestTimeout),
		middleware.Recovery,
	)
}

// fileServer serves single files and answers 404 for folders, so their contents are never listed.
func fileServer(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			response.Failure(w, http.StatusNotFound, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeNotFound, Message: constant.MsgNotFound})
			return
		}
		files.ServeHTTP(w, r)
	})
}
