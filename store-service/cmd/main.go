package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	pkgjwt "github.com/1tsndre/mini-go-project/pkg/jwt"
	"github.com/1tsndre/mini-go-project/pkg/logger"
	"github.com/1tsndre/mini-go-project/pkg/upload"
	"github.com/1tsndre/mini-go-project/store-service/internal/config"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	paymentclient "github.com/1tsndre/mini-go-project/store-service/internal/grpc/payment"
	"github.com/1tsndre/mini-go-project/store-service/internal/handler"
	"github.com/1tsndre/mini-go-project/store-service/internal/nsq"
	"github.com/1tsndre/mini-go-project/store-service/internal/repository"
	rediscache "github.com/1tsndre/mini-go-project/store-service/internal/repository/caches/redis"
	"github.com/1tsndre/mini-go-project/store-service/internal/repository/databases/postgres"
	"github.com/1tsndre/mini-go-project/store-service/internal/router"
	"github.com/1tsndre/mini-go-project/store-service/internal/service"
	"github.com/go-redsync/redsync/v4"
	redsyncredis "github.com/go-redsync/redsync/v4/redis/goredis/v9"
	gonsq "github.com/nsqio/go-nsq"
	goredis "github.com/redis/go-redis/v9"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf(constant.LogConfigLoadFailed, err)
	}

	if cfg.JWT.Secret == "" || cfg.JWT.Secret == constant.InsecureJWTSecret {
		log.Fatal(constant.LogWeakJWTSecret)
	}

	logger.Init(cfg.App.Env)

	ctx := context.Background()

	db, err := postgres.NewPostgresDB(cfg.DB.DSN(), cfg.App.Env)
	if err != nil {
		logger.Fatal(ctx, constant.LogDBConnectFailed, err)
	}
	logger.Info(ctx, constant.LogDBConnected)

	redisClient := goredis.NewClient(&goredis.Options{
		Addr:     cfg.Redis.Addr(),
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	if err := redisClient.Ping(ctx).Err(); err != nil {
		logger.Fatal(ctx, constant.LogRedisConnectFailed, err)
	}
	logger.Info(ctx, constant.LogRedisConnected)

	pool := redsyncredis.NewPool(redisClient)
	locker := redsync.New(pool)

	nsqProducer, err := gonsq.NewProducer(cfg.NSQ.NsqdAddr, gonsq.NewConfig())
	if err != nil {
		logger.Fatal(ctx, constant.LogNSQProducerFailed, err)
	}

	paymentClient, err := paymentclient.NewClient(cfg.Payment.GRPCAddr)
	if err != nil {
		logger.Fatal(ctx, constant.LogPaymentClientFailed, err)
	}
	logger.Info(ctx, constant.LogPaymentClientReady, logger.Fields{
		"addr": cfg.Payment.GRPCAddr,
	})

	cache := rediscache.NewRedisCache(redisClient)

	userRepo := repository.NewUserRepository(db)
	storeRepo := repository.NewStoreRepository(db)
	categoryRepo := repository.NewCategoryRepository(db)
	productRepo := repository.NewProductRepository(db, cache)
	cartRepo := repository.NewCartRepository(db, cache)
	orderRepo := repository.NewOrderRepository(db, cache)
	reviewRepo := repository.NewReviewRepository(db)
	refreshTokenRepo := repository.NewRefreshTokenRepository(cache)

	jwtManager := pkgjwt.NewJWTManager(cfg.JWT.Secret, cfg.JWT.AccessExpiry, cfg.JWT.RefreshExpiry)

	authService := service.NewAuthService(userRepo, refreshTokenRepo, jwtManager)
	storeService := service.NewStoreService(storeRepo)
	categoryService := service.NewCategoryService(categoryRepo)
	productService := service.NewProductService(productRepo, storeRepo)
	cartService := service.NewCartService(cartRepo, productRepo, locker)
	orderService := service.NewOrderService(orderRepo, cartRepo, storeRepo, locker, nsqProducer, paymentClient)
	reviewService := service.NewReviewService(reviewRepo)

	uploader := upload.NewUploader(cfg.Upload.Dir, cfg.Upload.MaxSize)

	handlers := router.Handlers{
		Auth:     handler.NewAuthHandler(authService),
		Store:    handler.NewStoreHandler(storeService, uploader),
		Category: handler.NewCategoryHandler(categoryService),
		Product:  handler.NewProductHandler(productService, uploader),
		Cart:     handler.NewCartHandler(cartService),
		Order:    handler.NewOrderHandler(orderService),
		Review:   handler.NewReviewHandler(reviewService),
	}

	paymentConsumer := nsq.NewPaymentResultConsumer(orderService)
	if err := paymentConsumer.Start(cfg.NSQ.NsqdAddr); err != nil {
		logger.Fatal(ctx, constant.LogNSQConsumerFailed, err)
	}

	// Pending orders may have missed NSQ while it or this service was down, so send them again.
	if count, err := orderService.RepublishPending(ctx); err != nil {
		logger.Error(ctx, constant.LogRepublishFailed, err)
	} else if count > 0 {
		logger.Info(ctx, constant.LogRepublished, logger.Fields{"count": count})
	}

	maxBodyBytes := cfg.Upload.MaxSize + constant.MultipartOverhead
	httpHandler := router.NewRouter(handlers, jwtManager, redisClient, cfg.Upload.Dir, maxBodyBytes, cfg.App.RequestTimeout, cfg.Rate)

	server := &http.Server{
		Addr:         ":" + cfg.App.Port,
		Handler:      httpHandler,
		ReadTimeout:  cfg.App.ReadTimeout,
		WriteTimeout: cfg.App.WriteTimeout,
		IdleTimeout:  cfg.App.IdleTimeout,
	}

	go func() {
		logger.Info(ctx, constant.LogServerStarting, logger.Fields{
			"port": cfg.App.Port,
		})
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal(ctx, constant.LogServerFailed, err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info(ctx, constant.LogServerShuttingDown)

	shutdownCtx, cancel := context.WithTimeout(ctx, cfg.App.ShutdownTimeout)
	defer cancel()

	// Stop HTTP first: requests still running need the connections closed below.
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error(ctx, constant.LogServerForcedShutdown, err)
	}

	paymentConsumer.Stop()
	nsqProducer.Stop()
	paymentClient.Close()
	redisClient.Close()
	db.Close()

	logger.Info(ctx, constant.LogServerStopped)
}
