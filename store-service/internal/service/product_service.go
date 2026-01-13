package service

import (
	"context"
	"errors"

	"github.com/1tsndre/mini-go-project/pkg/logger"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/1tsndre/mini-go-project/store-service/internal/model"
	"github.com/1tsndre/mini-go-project/store-service/internal/repository"
	"github.com/google/uuid"
)

type ProductService interface {
	CreateProduct(ctx context.Context, userID uuid.UUID, product *model.Product) (*model.Product, error)
	GetProducts(ctx context.Context, filter dto.ProductFilter) ([]model.Product, int64, error)
	GetProductByID(ctx context.Context, id uuid.UUID) (*model.Product, error)
	UpdateProduct(ctx context.Context, userID uuid.UUID, id uuid.UUID, changes dto.ProductChanges) (*model.Product, error)
	DeleteProduct(ctx context.Context, userID uuid.UUID, id uuid.UUID) error
	UpdateImage(ctx context.Context, userID uuid.UUID, id uuid.UUID, imageURL string) (*model.Product, string, error)
}

type productService struct {
	productRepo repository.ProductRepository
	storeRepo   repository.StoreRepository
}

func NewProductService(productRepo repository.ProductRepository, storeRepo repository.StoreRepository) ProductService {
	return &productService{
		productRepo: productRepo,
		storeRepo:   storeRepo,
	}
}

func (s *productService) CreateProduct(ctx context.Context, userID uuid.UUID, product *model.Product) (*model.Product, error) {
	store, err := s.storeRepo.FindByUserID(ctx, userID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgStoreNotFoundForUser}
	}
	if err != nil {
		logger.Error(ctx, constant.LogStoreLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	product.StoreID = store.ID
	if err := s.productRepo.Create(ctx, product); err != nil {
		if errors.Is(err, repository.ErrForeignKeyViolation) {
			return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgCategoryNotFound}
		}
		logger.Error(ctx, constant.LogProductCreateFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgProductCreateFailed}
	}

	logger.Info(ctx, constant.LogProductCreated, logger.Fields{
		"product_id": product.ID.String(),
		"store_id":   store.ID.String(),
	})

	return product, nil
}

func (s *productService) GetProducts(ctx context.Context, filter dto.ProductFilter) ([]model.Product, int64, error) {
	products, total, err := s.productRepo.FindAll(ctx, filter)
	if err != nil {
		logger.Error(ctx, constant.LogProductFetchFailed, err)
		return nil, 0, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgProductFetchFailed}
	}

	return products, total, nil
}

func (s *productService) GetProductByID(ctx context.Context, id uuid.UUID) (*model.Product, error) {
	product, err := s.productRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogProductLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	return product, nil
}

func (s *productService) UpdateProduct(ctx context.Context, userID uuid.UUID, id uuid.UUID, changes dto.ProductChanges) (*model.Product, error) {
	store, err := s.storeRepo.FindByUserID(ctx, userID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgStoreNotFoundForUser}
	}
	if err != nil {
		logger.Error(ctx, constant.LogStoreLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	product, err := s.productRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogProductLoadFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}
	if product.StoreID != store.ID {
		return nil, &Error{Code: constant.ErrCodeForbidden, Message: constant.MsgNotProductOwner}
	}

	if changes.Name != "" {
		product.Name = changes.Name
	}
	if changes.Description != "" {
		product.Description = changes.Description
	}
	if changes.Price != nil {
		product.Price = *changes.Price
	}
	if changes.CategoryID != uuid.Nil {
		product.CategoryID = changes.CategoryID
	}

	if err := s.productRepo.Update(ctx, product, changes.Stock); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
		}
		if errors.Is(err, repository.ErrForeignKeyViolation) {
			return nil, &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgCategoryNotFound}
		}
		logger.Error(ctx, constant.LogProductUpdateFailed, err)
		return nil, &Error{Code: constant.ErrCodeInternal, Message: constant.MsgProductUpdateFailed}
	}

	return product, nil
}

func (s *productService) DeleteProduct(ctx context.Context, userID uuid.UUID, id uuid.UUID) error {
	store, err := s.storeRepo.FindByUserID(ctx, userID)
	if errors.Is(err, repository.ErrNotFound) {
		return &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgStoreNotFoundForUser}
	}
	if err != nil {
		logger.Error(ctx, constant.LogStoreLoadFailed, err)
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	product, err := s.productRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogProductLoadFailed, err)
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}
	if product.StoreID != store.ID {
		return &Error{Code: constant.ErrCodeForbidden, Message: constant.MsgNotProductOwner}
	}

	if err := s.productRepo.Delete(ctx, id); err != nil {
		logger.Error(ctx, constant.LogProductDeleteFailed, err)
		return &Error{Code: constant.ErrCodeInternal, Message: constant.MsgProductDeleteFailed}
	}
	return nil
}

func (s *productService) UpdateImage(ctx context.Context, userID uuid.UUID, id uuid.UUID, imageURL string) (*model.Product, string, error) {
	store, err := s.storeRepo.FindByUserID(ctx, userID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, "", &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgStoreNotFoundForUser}
	}
	if err != nil {
		logger.Error(ctx, constant.LogStoreLoadFailed, err)
		return nil, "", &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}

	product, err := s.productRepo.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, "", &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
	}
	if err != nil {
		logger.Error(ctx, constant.LogProductLoadFailed, err)
		return nil, "", &Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError}
	}
	if product.StoreID != store.ID {
		return nil, "", &Error{Code: constant.ErrCodeForbidden, Message: constant.MsgNotProductOwner}
	}

	oldImageURL := product.ImageURL
	product.ImageURL = imageURL
	if err := s.productRepo.UpdateImage(ctx, product); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, "", &Error{Code: constant.ErrCodeNotFound, Message: constant.MsgProductNotFound}
		}
		logger.Error(ctx, constant.LogProductImageUpdateFailed, err)
		return nil, "", &Error{Code: constant.ErrCodeInternal, Message: constant.MsgProductImageUpdateFailed}
	}

	return product, oldImageURL, nil
}
