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
)

type CartService interface {
	GetCart(ctx context.Context, userID uuid.UUID) (*dto.CartResponse, error)
	AddItem(ctx context.Context, userID uuid.UUID, productID uuid.UUID, req dto.AddCartItemRequest) (*dto.CartResponse, error)
	UpdateItem(ctx context.Context, userID uuid.UUID, productID uuid.UUID, req dto.UpdateCartItemRequest) (*dto.CartResponse, error)
	RemoveItem(ctx context.Context, userID uuid.UUID, productID uuid.UUID) (*dto.CartResponse, error)
}

type cartService struct {
	cartRepo    repository.CartRepository
	productRepo repository.ProductRepository
	locker      *redsync.Redsync
}

func NewCartService(cartRepo repository.CartRepository, productRepo repository.ProductRepository, locker *redsync.Redsync) CartService {
	return &cartService{
		cartRepo:    cartRepo,
		productRepo: productRepo,
		locker:      locker,
	}
}

// Every cart response shows current prices, which checkout charges, and leaves out deleted products.
func (s *cartService) refreshPrices(ctx context.Context, cart *model.Cart) {
	ids := make([]uuid.UUID, len(cart.Items))
	for index, item := range cart.Items {
		ids[index] = item.ProductID
	}

	products, err := s.productRepo.FindByIDs(ctx, ids)
	if err != nil {
		return
	}

	byID := make(map[uuid.UUID]model.Product, len(products))
	for _, latest := range products {
		byID[latest.ID] = latest
	}

	items := cart.Items[:0]
	for _, item := range cart.Items {
		latest, ok := byID[item.ProductID]
		if !ok {
			continue
		}
		item.Name = latest.Name
		item.Price = latest.Price
		item.ImageURL = latest.ImageURL
		items = append(items, item)
	}
	cart.Items = items
}

func (s *cartService) GetCart(ctx context.Context, userID uuid.UUID) (*dto.CartResponse, error) {
	cart, err := s.cartRepo.FindByUserID(ctx, userID)
	if err != nil {
		logger.Error(ctx, constant.LogCartFetchFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartFetchFailed}
	}

	s.refreshPrices(ctx, cart)

	resp := cart.ToResponse()
	return &resp, nil
}

func (s *cartService) AddItem(ctx context.Context, userID uuid.UUID, productID uuid.UUID, req dto.AddCartItemRequest) (*dto.CartResponse, error) {
	product, err := s.productRepo.FindByID(ctx, productID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogProductLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}
	if product.Stock < req.Quantity {
		return nil, &Error{Code: constant.ErrCodeInsufficientStock, Message: constant.MsgInsufficientStock}
	}

	mutex := s.locker.NewMutex(fmt.Sprintf(constant.KeyCartLock, userID.String()), redsync.WithExpiry(constant.CartLockExpiry))
	if err := mutex.Lock(); err != nil {
		logger.Error(ctx, constant.LogCartLockFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartLockFailed}
	}
	defer mutex.Unlock()

	cart, err := s.cartRepo.FindByUserID(ctx, userID)
	if err != nil {
		logger.Error(ctx, constant.LogCartLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartLoadFailed}
	}

	i := slices.IndexFunc(cart.Items, func(item model.CartItem) bool { return item.ProductID == productID })
	switch {
	case i == -1:
		cart.Items = append(cart.Items, model.CartItem{
			ProductID: productID,
			Name:      product.Name,
			Price:     product.Price,
			Quantity:  req.Quantity,
			ImageURL:  product.ImageURL,
		})
	case product.Stock < cart.Items[i].Quantity+req.Quantity:
		return nil, &Error{Code: constant.ErrCodeInsufficientStock, Message: constant.MsgInsufficientStock}
	default:
		cart.Items[i].Quantity += req.Quantity
	}

	s.refreshPrices(ctx, cart)

	cart.UpdatedAt = time.Now()
	if err := s.cartRepo.Save(ctx, cart); err != nil {
		logger.Error(ctx, constant.LogCartSaveFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartSaveFailed}
	}

	resp := cart.ToResponse()
	return &resp, nil
}

func (s *cartService) UpdateItem(ctx context.Context, userID uuid.UUID, productID uuid.UUID, req dto.UpdateCartItemRequest) (*dto.CartResponse, error) {
	product, err := s.productRepo.FindByID(ctx, productID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogProductLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}
	if product.Stock < req.Quantity {
		return nil, &Error{Code: constant.ErrCodeInsufficientStock, Message: constant.MsgInsufficientStock}
	}

	mutex := s.locker.NewMutex(fmt.Sprintf(constant.KeyCartLock, userID.String()), redsync.WithExpiry(constant.CartLockExpiry))
	if err := mutex.Lock(); err != nil {
		logger.Error(ctx, constant.LogCartLockFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartLockFailed}
	}
	defer mutex.Unlock()

	cart, err := s.cartRepo.FindByUserID(ctx, userID)
	if err != nil {
		logger.Error(ctx, constant.LogCartLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartLoadFailed}
	}

	i := slices.IndexFunc(cart.Items, func(item model.CartItem) bool { return item.ProductID == productID })
	if i == -1 {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgCartItemNotFound}
	}
	cart.Items[i].Quantity = req.Quantity

	s.refreshPrices(ctx, cart)

	cart.UpdatedAt = time.Now()
	if err := s.cartRepo.Save(ctx, cart); err != nil {
		logger.Error(ctx, constant.LogCartSaveFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartSaveFailed}
	}

	resp := cart.ToResponse()
	return &resp, nil
}

func (s *cartService) RemoveItem(ctx context.Context, userID uuid.UUID, productID uuid.UUID) (*dto.CartResponse, error) {
	mutex := s.locker.NewMutex(fmt.Sprintf(constant.KeyCartLock, userID.String()), redsync.WithExpiry(constant.CartLockExpiry))
	if err := mutex.Lock(); err != nil {
		logger.Error(ctx, constant.LogCartLockFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartLockFailed}
	}
	defer mutex.Unlock()

	cart, err := s.cartRepo.FindByUserID(ctx, userID)
	if err != nil {
		logger.Error(ctx, constant.LogCartLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartLoadFailed}
	}

	i := slices.IndexFunc(cart.Items, func(item model.CartItem) bool { return item.ProductID == productID })
	if i == -1 {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgCartItemNotFound}
	}
	cart.Items = slices.Delete(cart.Items, i, i+1)

	s.refreshPrices(ctx, cart)

	cart.UpdatedAt = time.Now()
	if err := s.cartRepo.Save(ctx, cart); err != nil {
		logger.Error(ctx, constant.LogCartSaveFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgCartSaveFailed}
	}

	resp := cart.ToResponse()
	return &resp, nil
}
