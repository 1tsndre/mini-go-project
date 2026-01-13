package service

import (
	"context"
	"errors"
	"testing"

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

func TestProductService_CreateProduct(t *testing.T) {
	var (
		userID     = uuid.New()
		storeID    = uuid.New()
		categoryID = uuid.New()
	)

	tests := []struct {
		name        string
		userID      uuid.UUID
		req         dto.CreateProductRequest
		mockSetup   func(prodRepo *mocks.MockProductRepository, storeRepo *mocks.MockStoreRepository)
		wantErr     bool
		errContains string
	}{
		{
			name:   "success",
			userID: userID,
			req: dto.CreateProductRequest{
				Name:        "Laptop",
				Description: "A nice laptop",
				Price:       "15000000",
				Stock:       10,
			},
			mockSetup: func(prodRepo *mocks.MockProductRepository, storeRepo *mocks.MockStoreRepository) {
				storeRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Store{ID: storeID, UserID: userID}, nil)
				prodRepo.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil)
			},
			wantErr: false,
		},
		{
			name:   "no store found",
			userID: userID,
			req: dto.CreateProductRequest{
				Name:  "Laptop",
				Price: "15000000",
			},
			mockSetup: func(prodRepo *mocks.MockProductRepository, storeRepo *mocks.MockStoreRepository) {
				storeRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(nil, repository.ErrNotFound)
			},
			wantErr:     true,
			errContains: constant.MsgStoreNotFoundForUser,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			prodRepo := mocks.NewMockProductRepository(ctrl)
			storeRepo := mocks.NewMockStoreRepository(ctrl)
			tt.mockSetup(prodRepo, storeRepo)

			svc := NewProductService(prodRepo, storeRepo)
			resp, err := svc.CreateProduct(context.Background(), tt.userID, &model.Product{
				CategoryID:  categoryID,
				Name:        tt.req.Name,
				Description: tt.req.Description,
				Price:       decimal.NewFromInt(15000000),
				Stock:       tt.req.Stock,
			})

			if tt.wantErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errContains)
				return
			}
			assert.NoError(t, err)
			assert.NotNil(t, resp)
			assert.Equal(t, "Laptop", resp.Name)
		})
	}
}

func TestProductService_GetProducts(t *testing.T) {
	tests := []struct {
		name      string
		filter    dto.ProductFilter
		mockSetup func(prodRepo *mocks.MockProductRepository)
		wantCount int
		wantTotal int64
		wantErr   bool
	}{
		{
			name:   "success with products",
			filter: dto.ProductFilter{Page: 1, PerPage: 10},
			mockSetup: func(prodRepo *mocks.MockProductRepository) {
				prodRepo.EXPECT().FindAll(gomock.Any(), gomock.Any()).Return([]model.Product{
					{ID: uuid.New(), Name: "Laptop", Price: decimal.NewFromInt(15000000)},
					{ID: uuid.New(), Name: "Phone", Price: decimal.NewFromInt(5000000)},
				}, int64(2), nil)
			},
			wantCount: 2,
			wantTotal: 2,
			wantErr:   false,
		},
		{
			name:   "db error",
			filter: dto.ProductFilter{Page: 1, PerPage: 10},
			mockSetup: func(prodRepo *mocks.MockProductRepository) {
				prodRepo.EXPECT().FindAll(gomock.Any(), gomock.Any()).Return(nil, int64(0), errors.New("db error"))
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			prodRepo := mocks.NewMockProductRepository(ctrl)
			storeRepo := mocks.NewMockStoreRepository(ctrl)
			tt.mockSetup(prodRepo)

			svc := NewProductService(prodRepo, storeRepo)
			resp, total, err := svc.GetProducts(context.Background(), tt.filter)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
			assert.Len(t, resp, tt.wantCount)
			assert.Equal(t, tt.wantTotal, total)
		})
	}
}

func TestProductService_DeleteProduct(t *testing.T) {
	var (
		userID       = uuid.New()
		storeID      = uuid.New()
		productID    = uuid.New()
		otherStoreID = uuid.New()
	)

	tests := []struct {
		name        string
		userID      uuid.UUID
		productID   uuid.UUID
		mockSetup   func(prodRepo *mocks.MockProductRepository, storeRepo *mocks.MockStoreRepository)
		wantErr     bool
		errContains string
	}{
		{
			name:      "success",
			userID:    userID,
			productID: productID,
			mockSetup: func(prodRepo *mocks.MockProductRepository, storeRepo *mocks.MockStoreRepository) {
				storeRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Store{ID: storeID, UserID: userID}, nil)
				prodRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{ID: productID, StoreID: storeID}, nil)
				prodRepo.EXPECT().Delete(gomock.Any(), productID).Return(nil)
			},
			wantErr: false,
		},
		{
			name:      "not product owner",
			userID:    userID,
			productID: productID,
			mockSetup: func(prodRepo *mocks.MockProductRepository, storeRepo *mocks.MockStoreRepository) {
				storeRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Store{ID: storeID, UserID: userID}, nil)
				prodRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{ID: productID, StoreID: otherStoreID}, nil)
			},
			wantErr:     true,
			errContains: constant.MsgNotProductOwner,
		},
		{
			name:      "product not found",
			userID:    userID,
			productID: productID,
			mockSetup: func(prodRepo *mocks.MockProductRepository, storeRepo *mocks.MockStoreRepository) {
				storeRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Store{ID: storeID, UserID: userID}, nil)
				prodRepo.EXPECT().FindByID(gomock.Any(), productID).Return(nil, repository.ErrNotFound)
			},
			wantErr:     true,
			errContains: constant.MsgProductNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()

			prodRepo := mocks.NewMockProductRepository(ctrl)
			storeRepo := mocks.NewMockStoreRepository(ctrl)
			tt.mockSetup(prodRepo, storeRepo)

			svc := NewProductService(prodRepo, storeRepo)
			err := svc.DeleteProduct(context.Background(), tt.userID, tt.productID)

			if tt.wantErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errContains)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestProductService_RejectsAnotherStoresProduct(t *testing.T) {
	var (
		ctrl      = gomock.NewController(t)
		userID    = uuid.New()
		productID = uuid.New()
		prodRepo  = mocks.NewMockProductRepository(ctrl)
		storeRepo = mocks.NewMockStoreRepository(ctrl)
		svc       = NewProductService(prodRepo, storeRepo)
	)

	storeRepo.EXPECT().FindByUserID(gomock.Any(), userID).Return(&model.Store{ID: uuid.New(), UserID: userID}, nil).Times(2)
	prodRepo.EXPECT().FindByID(gomock.Any(), productID).Return(&model.Product{ID: productID, StoreID: uuid.New()}, nil).Times(2)

	_, err := svc.UpdateProduct(context.Background(), userID, productID, dto.ProductChanges{Name: "Renamed"})
	assert.ErrorContains(t, err, constant.MsgNotProductOwner, "update")

	_, _, err = svc.UpdateImage(context.Background(), userID, productID, "products/new.png")
	assert.ErrorContains(t, err, constant.MsgNotProductOwner, "image")
}
