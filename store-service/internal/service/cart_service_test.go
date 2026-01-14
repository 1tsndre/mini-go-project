package service

import (
	"context"
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redsync/redsync/v4"
	redsyncredis "github.com/go-redsync/redsync/v4/redis/goredis/v9"
	goredis "github.com/redis/go-redis/v9"

	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/1tsndre/mini-go-project/store-service/internal/mocks"
	"github.com/1tsndre/mini-go-project/store-service/internal/model"
	"github.com/1tsndre/mini-go-project/store-service/internal/repository"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func newTestLocker(t *testing.T) *redsync.Redsync {
	client := goredis.NewClient(&goredis.Options{Addr: miniredis.RunT(t).Addr()})
	return redsync.New(redsyncredis.NewPool(client))
}

func TestCartService_GetCart(t *testing.T) {
	var (
		userID    = uuid.New()
		productID = uuid.New()
	)

	tests := []struct {
		name      string
		mockSetup func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository)
		wantErr   bool
		checkResp func(t *testing.T, resp *dto.CartResponse)
	}{
		{
			name: "success - shows current product price, not the stored snapshot",
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items: []model.CartItem{
						{
							ProductID: productID,
							Name:      "Test Product",
							Price:     decimal.NewFromFloat(10000),
							Quantity:  2,
						},
					},
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return([]model.Product{{
					ID:    productID,
					Name:  "Test Product v2",
					Price: decimal.NewFromFloat(12500),
				}}, nil)
			},
			checkResp: func(t *testing.T, resp *dto.CartResponse) {
				assert.Len(t, resp.Items, 1)
				assert.Equal(t, "Test Product v2", resp.Items[0].Name)
				assert.True(t, decimal.NewFromFloat(12500).Equal(resp.Items[0].Price))
				assert.True(t, decimal.NewFromFloat(25000).Equal(resp.Total))
			},
		},
		{
			name: "product cannot be loaded - stored values are kept",
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items: []model.CartItem{
						{ProductID: productID, Name: "Test Product", Price: decimal.NewFromFloat(10000), Quantity: 2},
					},
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return(nil, errors.New("db error"))
			},
			checkResp: func(t *testing.T, resp *dto.CartResponse) {
				assert.Equal(t, "Test Product", resp.Items[0].Name)
				assert.True(t, decimal.NewFromFloat(20000).Equal(resp.Total))
			},
		},
		{
			name: "deleted product - leaves the cart",
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items: []model.CartItem{
						{ProductID: productID, Name: "Test Product", Price: decimal.NewFromFloat(10000), Quantity: 2},
					},
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return(nil, nil)
			},
			checkResp: func(t *testing.T, resp *dto.CartResponse) {
				assert.Empty(t, resp.Items)
				assert.True(t, decimal.Zero.Equal(resp.Total))
			},
		},
		{
			name: "repo error",
			mockSetup: func(cartRepo *mocks.MockCartRepository, _ *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(nil, errors.New("redis error"))
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			cartRepo := mocks.NewMockCartRepository(ctrl)
			productRepo := mocks.NewMockProductRepository(ctrl)
			tt.mockSetup(cartRepo, productRepo)

			svc := NewCartService(cartRepo, productRepo, newTestLocker(t))
			resp, err := svc.GetCart(context.Background(), userID)

			if tt.wantErr {
				assert.Error(t, err)
				assert.Nil(t, resp)
				return
			}
			assert.NoError(t, err)
			assert.NotNil(t, resp)
			if tt.checkResp != nil {
				tt.checkResp(t, resp)
			}
		})
	}
}

func TestCartService_AddItem(t *testing.T) {
	var (
		userID    = uuid.New()
		productID = uuid.New()
	)

	tests := []struct {
		name        string
		req         dto.AddCartItemRequest
		mockSetup   func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository)
		wantErr     bool
		errContains string
	}{
		{
			name: "success - new item",
			req:  dto.AddCartItemRequest{Quantity: 2},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{
					ID:    productID,
					Name:  "Test Product",
					Price: decimal.NewFromFloat(10000),
					Stock: 10,
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return([]model.Product{{ID: productID, Stock: 10}}, nil)
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{UserID: userID, Items: []model.CartItem{}}, nil)
				cartRepo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			name: "load cart fails - cart is not overwritten",
			req:  dto.AddCartItemRequest{Quantity: 1},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{
					ID:    productID,
					Stock: 10,
				}, nil)
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(nil, errors.New("connection reset"))
			},
			wantErr:     true,
			errContains: constant.MsgCartLoadFailed,
		},
		{
			name: "success - existing item incremented",
			req:  dto.AddCartItemRequest{Quantity: 1},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{
					ID:    productID,
					Name:  "Test Product",
					Price: decimal.NewFromFloat(10000),
					Stock: 10,
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return([]model.Product{{ID: productID, Stock: 10}}, nil)
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items: []model.CartItem{
						{ProductID: productID, Name: "Test Product", Price: decimal.NewFromFloat(10000), Quantity: 2},
					},
				}, nil)
				cartRepo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			name: "insufficient stock - existing quantity plus new exceeds stock",
			req:  dto.AddCartItemRequest{Quantity: 2},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{
					ID:    productID,
					Stock: 3,
				}, nil)
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items:  []model.CartItem{{ProductID: productID, Quantity: 2}},
				}, nil)
			},
			wantErr:     true,
			errContains: constant.MsgInsufficientStock,
		},
		{
			name: "product not found",
			req:  dto.AddCartItemRequest{Quantity: 1},
			mockSetup: func(_ *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(nil, repository.ErrNotFound)
			},
			wantErr:     true,
			errContains: constant.MsgProductNotFound,
		},
		{
			name: "insufficient stock",
			req:  dto.AddCartItemRequest{Quantity: 5},
			mockSetup: func(_ *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{
					ID:    productID,
					Stock: 3,
				}, nil)
			},
			wantErr:     true,
			errContains: constant.MsgInsufficientStock,
		},
		{
			name: "save cart fails",
			req:  dto.AddCartItemRequest{Quantity: 1},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{
					ID:    productID,
					Stock: 10,
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return([]model.Product{{ID: productID, Stock: 10}}, nil)
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{UserID: userID, Items: []model.CartItem{}}, nil)
				cartRepo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(errors.New("redis error"))
			},
			wantErr:     true,
			errContains: constant.MsgCartSaveFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			cartRepo := mocks.NewMockCartRepository(ctrl)
			productRepo := mocks.NewMockProductRepository(ctrl)
			tt.mockSetup(cartRepo, productRepo)

			svc := NewCartService(cartRepo, productRepo, newTestLocker(t))
			resp, err := svc.AddItem(context.Background(), userID, productID, tt.req)

			if tt.wantErr {
				assert.Error(t, err)
				if tt.errContains != "" {
					assert.Contains(t, err.Error(), tt.errContains)
				}
				assert.Nil(t, resp)
				return
			}
			assert.NoError(t, err)
			assert.NotNil(t, resp)
		})
	}
}

func TestCartService_UpdateItem(t *testing.T) {
	var (
		userID         = uuid.New()
		productID      = uuid.New()
		otherProductID = uuid.New()
	)

	tests := []struct {
		name        string
		productID   uuid.UUID
		req         dto.UpdateCartItemRequest
		mockSetup   func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository)
		wantErr     bool
		errContains string
	}{
		{
			name:      "success",
			productID: productID,
			req:       dto.UpdateCartItemRequest{Quantity: 3},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items:  []model.CartItem{{ProductID: productID, Quantity: 1}},
				}, nil)
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{ID: productID, Stock: 10}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return([]model.Product{{ID: productID, Stock: 10}}, nil)
				cartRepo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			name:      "insufficient stock",
			productID: productID,
			req:       dto.UpdateCartItemRequest{Quantity: 5},
			mockSetup: func(_ *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{ID: productID, Stock: 3}, nil)
			},
			wantErr:     true,
			errContains: constant.MsgInsufficientStock,
		},
		{
			name:      "cart not found",
			productID: productID,
			req:       dto.UpdateCartItemRequest{Quantity: 1},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{ID: productID, Stock: 10}, nil)
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(nil, errors.New("db error"))
			},
			wantErr:     true,
			errContains: constant.MsgCartLoadFailed,
		},
		{
			name:      "item not in cart",
			productID: otherProductID,
			req:       dto.UpdateCartItemRequest{Quantity: 1},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				productRepo.EXPECT().FindByID(gomock.Any(), otherProductID).Return(&model.Product{ID: otherProductID, Stock: 10}, nil)
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items:  []model.CartItem{{ProductID: productID, Quantity: 1}},
				}, nil)
			},
			wantErr:     true,
			errContains: constant.MsgCartItemNotFound,
		},
		{
			name:      "save fails",
			productID: productID,
			req:       dto.UpdateCartItemRequest{Quantity: 2},
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items:  []model.CartItem{{ProductID: productID, Quantity: 1}},
				}, nil)
				productRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{ID: productID, Stock: 10}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{productID}).Return([]model.Product{{ID: productID, Stock: 10}}, nil)
				cartRepo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(errors.New("redis error"))
			},
			wantErr:     true,
			errContains: constant.MsgCartSaveFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			cartRepo := mocks.NewMockCartRepository(ctrl)
			productRepo := mocks.NewMockProductRepository(ctrl)
			tt.mockSetup(cartRepo, productRepo)

			svc := NewCartService(cartRepo, productRepo, newTestLocker(t))
			resp, err := svc.UpdateItem(context.Background(), userID, tt.productID, tt.req)

			if tt.wantErr {
				assert.Error(t, err)
				if tt.errContains != "" {
					assert.Contains(t, err.Error(), tt.errContains)
				}
				assert.Nil(t, resp)
				return
			}
			assert.NoError(t, err)
			assert.NotNil(t, resp)
		})
	}
}

func TestCartService_RemoveItem(t *testing.T) {
	var (
		userID         = uuid.New()
		productID      = uuid.New()
		otherProductID = uuid.New()
	)

	tests := []struct {
		name        string
		productID   uuid.UUID
		mockSetup   func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository)
		wantErr     bool
		errContains string
	}{
		{
			name:      "success",
			productID: productID,
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items:  []model.CartItem{{ProductID: productID, Quantity: 1}},
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{}).Return(nil, nil)
				cartRepo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			name:      "cart not found",
			productID: productID,
			mockSetup: func(cartRepo *mocks.MockCartRepository, _ *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(nil, errors.New("db error"))
			},
			wantErr:     true,
			errContains: constant.MsgCartLoadFailed,
		},
		{
			name:      "item not in cart",
			productID: otherProductID,
			mockSetup: func(cartRepo *mocks.MockCartRepository, _ *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items:  []model.CartItem{{ProductID: productID, Quantity: 1}},
				}, nil)
			},
			wantErr:     true,
			errContains: constant.MsgCartItemNotFound,
		},
		{
			name:      "save fails",
			productID: productID,
			mockSetup: func(cartRepo *mocks.MockCartRepository, productRepo *mocks.MockProductRepository) {
				cartRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Cart{
					UserID: userID,
					Items:  []model.CartItem{{ProductID: productID, Quantity: 1}},
				}, nil)
				productRepo.EXPECT().FindByIDs(gomock.Any(), []uuid.UUID{}).Return(nil, nil)
				cartRepo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(errors.New("redis error"))
			},
			wantErr:     true,
			errContains: constant.MsgCartSaveFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			cartRepo := mocks.NewMockCartRepository(ctrl)
			productRepo := mocks.NewMockProductRepository(ctrl)
			tt.mockSetup(cartRepo, productRepo)

			svc := NewCartService(cartRepo, productRepo, newTestLocker(t))
			resp, err := svc.RemoveItem(context.Background(), userID, tt.productID)

			if tt.wantErr {
				assert.Error(t, err)
				if tt.errContains != "" {
					assert.Contains(t, err.Error(), tt.errContains)
				}
				assert.Nil(t, resp)
				return
			}
			assert.NoError(t, err)
			assert.NotNil(t, resp)
			assert.Empty(t, resp.Items)
		})
	}
}
