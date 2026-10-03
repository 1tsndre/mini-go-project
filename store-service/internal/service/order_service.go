package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/1tsndre/mini-go-project/pkg/logger"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/1tsndre/mini-go-project/store-service/internal/model"
	"github.com/1tsndre/mini-go-project/store-service/internal/repository"
	"github.com/go-redsync/redsync/v4"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type MessagePublisher interface {
	MultiPublish(topic string, bodies [][]byte) error
}

type PaymentStatusClient interface {
	GetPaymentStatus(ctx context.Context, orderID string) (*dto.PaymentStatusResponse, error)
}

type OrderService interface {
	Checkout(ctx context.Context, userID uuid.UUID, shippingAddress string) ([]dto.OrderResponse, error)
	GetOrders(ctx context.Context, userID uuid.UUID, page, perPage int) ([]dto.OrderResponse, int64, error)
	GetOrderByID(ctx context.Context, userID uuid.UUID, id uuid.UUID) (*dto.OrderResponse, error)
	GetOrderPayment(ctx context.Context, userID uuid.UUID, id uuid.UUID) (*dto.PaymentStatusResponse, error)
	CancelOrder(ctx context.Context, userID uuid.UUID, id uuid.UUID) error
	UpdateOrderStatus(ctx context.Context, sellerID uuid.UUID, id uuid.UUID, status string) error
	GetSellerOrders(ctx context.Context, sellerID uuid.UUID, page, perPage int) ([]dto.OrderResponse, int64, error)
	ProcessPaymentResult(ctx context.Context, orderID uuid.UUID, success bool) error
	RepublishPending(ctx context.Context) (int, error)
}

type orderService struct {
	orderRepo     repository.OrderRepository
	cartRepo      repository.CartRepository
	storeRepo     repository.StoreRepository
	locker        *redsync.Redsync
	publisher     MessagePublisher
	paymentClient PaymentStatusClient
}

func NewOrderService(
	orderRepo repository.OrderRepository,
	cartRepo repository.CartRepository,
	storeRepo repository.StoreRepository,
	locker *redsync.Redsync,
	publisher MessagePublisher,
	paymentClient PaymentStatusClient,
) OrderService {
	return &orderService{
		orderRepo:     orderRepo,
		cartRepo:      cartRepo,
		storeRepo:     storeRepo,
		locker:        locker,
		publisher:     publisher,
		paymentClient: paymentClient,
	}
}

func (s *orderService) Checkout(ctx context.Context, userID uuid.UUID, shippingAddress string) ([]dto.OrderResponse, error) {
	// Same lock as the cart endpoints, so the cart cannot change while orders are made from it.
	mutex := s.locker.NewMutex(fmt.Sprintf(constant.KeyCartLock, userID.String()), redsync.WithExpiry(constant.CartLockExpiry))
	if err := mutex.Lock(); err != nil {
		logger.Error(ctx, constant.LogCartLockFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartLockFailed}
	}
	defer mutex.Unlock()

	orders, err := s.orderRepo.CreateOrdersFromCart(ctx, userID, func(items []model.CartItem, reserved []model.Product) []*model.Order {
		return buildOrdersByStore(userID, shippingAddress, items, reserved)
	})
	if errors.Is(err, repository.ErrCartEmpty) {
		return nil, &Error{Code: constant.ErrCodeValidation, Message: constant.MsgCartEmpty}
	}
	if errors.Is(err, repository.ErrInsufficientStock) {
		return nil, &Error{Code: constant.ErrCodeInsufficientStock, Message: err.Error()}
	}
	if err != nil {
		logger.Error(ctx, constant.LogOrdersCreateFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCheckoutFailed}
	}

	messages := make([][]byte, 0, len(orders))
	for _, order := range orders {
		messages = append(messages, order.CreatedMessage())
	}

	if err := s.publisher.MultiPublish(constant.TopicOrderCreated, messages); err != nil {
		logger.Error(ctx, constant.LogOrdersPublishFailed, err)
		s.cancelUnpublished(ctx, userID, orders)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCheckoutFailed}
	}

	responses := make([]dto.OrderResponse, 0, len(orders))
	for _, order := range orders {
		responses = append(responses, order.ToResponse())
	}

	logger.Info(ctx, constant.LogOrdersCreated, logger.Fields{
		"count": len(orders),
	})

	return responses, nil
}

// items[i] and reserved[i] describe the same product.
func buildOrdersByStore(userID uuid.UUID, shippingAddress string, items []model.CartItem, reserved []model.Product) []*model.Order {
	var (
		orders  []*model.Order
		byStore = make(map[uuid.UUID]*model.Order)
	)

	for i, product := range reserved {
		order, ok := byStore[product.StoreID]
		if !ok {
			order = &model.Order{
				UserID:          userID,
				StoreID:         product.StoreID,
				Status:          constant.OrderStatusPending,
				ShippingAddress: shippingAddress,
				Payment:         &model.Payment{Method: constant.PaymentMethodMock, Status: constant.PaymentStatusPending},
			}
			byStore[product.StoreID] = order
			orders = append(orders, order)
		}

		order.OrderItems = append(order.OrderItems, model.OrderItem{
			ProductID: product.ID,
			Quantity:  items[i].Quantity,
			Price:     product.Price,
		})
		order.TotalAmount = order.TotalAmount.Add(product.Price.Mul(decimal.NewFromInt(int64(items[i].Quantity))))
		order.Payment.Amount = order.TotalAmount
	}
	return orders
}

func (s *orderService) cancelUnpublished(ctx context.Context, userID uuid.UUID, orders []*model.Order) {
	cart := &model.Cart{UserID: userID, UpdatedAt: time.Now()}

	// Detached from the request: the orders must be cancelled even if it has timed out.
	ctx = context.WithoutCancel(ctx)
	for _, order := range orders {
		if _, err := s.orderRepo.CancelAndRestock(ctx, order.ID, constant.OrderStatusPending, constant.PaymentStatusCancelled); err != nil {
			logger.Error(ctx, constant.LogCancelUnpublishedFailed, err, logger.Fields{
				"order_id": order.ID.String(),
			})
		}
		for _, item := range order.OrderItems {
			cart.Items = append(cart.Items, model.CartItem{ProductID: item.ProductID, Quantity: item.Quantity})
		}
	}

	// The checkout failed, so give the buyer their cart back.
	if err := s.cartRepo.Save(ctx, cart); err != nil {
		logger.Error(ctx, constant.LogCartGiveBackFailed, err)
	}
}

func (s *orderService) RepublishPending(ctx context.Context) (int, error) {
	orders, err := s.orderRepo.FindPending(ctx)
	if err != nil || len(orders) == 0 {
		return 0, err
	}

	messages := make([][]byte, 0, len(orders))
	for _, order := range orders {
		messages = append(messages, order.CreatedMessage())
	}

	if err := s.publisher.MultiPublish(constant.TopicOrderCreated, messages); err != nil {
		return 0, err
	}
	return len(orders), nil
}

func (s *orderService) GetOrders(ctx context.Context, userID uuid.UUID, page, perPage int) ([]dto.OrderResponse, int64, error) {
	orders, total, err := s.orderRepo.FindByUserID(ctx, userID, page, perPage)
	if err != nil {
		logger.Error(ctx, constant.LogOrderFetchFailed, err)
		return nil, 0, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgOrderFetchFailed}
	}

	responses := make([]dto.OrderResponse, 0, len(orders))
	for _, order := range orders {
		responses = append(responses, order.ToResponse())
	}

	return responses, total, nil
}

func (s *orderService) GetOrderByID(ctx context.Context, userID uuid.UUID, id uuid.UUID) (*dto.OrderResponse, error) {
	order, err := s.orderRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogOrderLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	// Someone else's order also answers 404, so nobody can find out which order IDs exist.
	if order.UserID != userID {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}

	resp := order.ToResponse()
	return &resp, nil
}

func (s *orderService) GetOrderPayment(ctx context.Context, userID uuid.UUID, id uuid.UUID) (*dto.PaymentStatusResponse, error) {
	order, err := s.orderRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogOrderLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	// Someone else's order also answers 404, so nobody can find out which order IDs exist.
	if order.UserID != userID {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}

	payment, err := s.paymentClient.GetPaymentStatus(ctx, id.String())
	if err != nil {
		logger.Error(ctx, constant.LogPaymentUnavailable, err)
		return nil, &Error{Code: constant.ErrCodeServiceUnavailable, Message: constant.MsgPaymentUnavailable}
	}

	return payment, nil
}

func (s *orderService) CancelOrder(ctx context.Context, userID uuid.UUID, id uuid.UUID) error {
	order, err := s.orderRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogOrderLoadFailed, err)
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	// Someone else's order also answers 404, so nobody can find out which order IDs exist.
	if order.UserID != userID {
		return &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}

	if !constant.CancellableStatuses[order.Status] {
		return &Error{Code: constant.ErrCodeInvalidStatus, Message: fmt.Sprintf(constant.MsgOrderNotCancellable, order.Status)}
	}

	cancelled, err := s.orderRepo.CancelAndRestock(ctx, id, order.Status, constant.PaymentStatusCancelled)
	if err != nil {
		logger.Error(ctx, constant.LogOrderCancelFailed, err, logger.Fields{
			"order_id": id.String(),
		})
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgOrderCancelFailed}
	}
	if !cancelled {
		return &Error{Code: constant.ErrCodeInvalidStatus, Message: constant.MsgOrderCancelConflict}
	}

	logger.Info(ctx, constant.LogOrderCancelled, logger.Fields{
		"order_id": id.String(),
	})

	return nil
}

func (s *orderService) UpdateOrderStatus(ctx context.Context, sellerID uuid.UUID, id uuid.UUID, status string) error {
	order, err := s.orderRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogOrderLoadFailed, err)
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	store, err := s.storeRepo.FindByUserID(ctx, sellerID)
	if errors.Is(err, repository.ErrNotFound) {
		return &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgStoreNotFoundForUser}
	}
	if err != nil {
		logger.Error(ctx, constant.LogStoreLoadFailed, err)
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	// Another store's order also answers 404, so nobody can find out which order IDs exist.
	if order.StoreID != store.ID {
		return &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgOrderNotFound}
	}

	allowed, ok := constant.OrderStatusTransitions[order.Status]
	if !ok {
		return &Error{Code: constant.ErrCodeInvalidStatus, Message: fmt.Sprintf(constant.MsgOrderNoTransition, order.Status)}
	}
	if !slices.Contains(allowed, status) {
		return &Error{Code: constant.ErrCodeInvalidStatus, Message: fmt.Sprintf(constant.MsgOrderInvalidTransition, order.Status, status)}
	}

	updated, err := s.orderRepo.UpdateStatusIfCurrent(ctx, id, order.Status, status)
	if err != nil {
		logger.Error(ctx, constant.LogOrderUpdateFailed, err)
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgOrderUpdateFailed}
	}
	if !updated {
		return &Error{Code: constant.ErrCodeInvalidStatus, Message: constant.MsgOrderUpdateConflict}
	}

	logger.Info(ctx, constant.LogOrderStatusUpdated, logger.Fields{
		"order_id": id.String(),
		"from":     order.Status,
		"to":       status,
	})

	return nil
}

func (s *orderService) GetSellerOrders(ctx context.Context, sellerID uuid.UUID, page, perPage int) ([]dto.OrderResponse, int64, error) {
	store, err := s.storeRepo.FindByUserID(ctx, sellerID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, 0, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgStoreNotFoundForUser}
	}
	if err != nil {
		logger.Error(ctx, constant.LogStoreLoadFailed, err)
		return nil, 0, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	orders, total, err := s.orderRepo.FindByStoreID(ctx, store.ID, page, perPage)
	if err != nil {
		logger.Error(ctx, constant.LogOrderFetchFailed, err)
		return nil, 0, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgOrderFetchFailed}
	}

	responses := make([]dto.OrderResponse, 0, len(orders))
	for _, order := range orders {
		responses = append(responses, order.ToResponse())
	}

	return responses, total, nil
}

func (s *orderService) ProcessPaymentResult(ctx context.Context, orderID uuid.UUID, success bool) error {
	var (
		fields  = logger.Fields{"order_id": orderID.String(), "success": success}
		changed bool
		err     error
	)

	if success {
		changed, err = s.orderRepo.MarkPaymentSucceeded(ctx, orderID)
	} else {
		changed, err = s.orderRepo.CancelAndRestock(ctx, orderID, constant.OrderStatusPending, constant.PaymentStatusFailed)
	}
	if err != nil {
		logger.Error(ctx, constant.LogPaymentResultFailed, err, fields)
		return err
	}
	if !changed {
		logger.Warn(ctx, constant.LogPaymentResultIgnored, fields)
		return nil
	}

	logger.Info(ctx, constant.LogPaymentResultApplied, fields)
	return nil
}
