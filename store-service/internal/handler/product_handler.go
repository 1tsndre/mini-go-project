package handler

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/1tsndre/mini-go-project/pkg/logger"
	"github.com/1tsndre/mini-go-project/pkg/response"
	"github.com/1tsndre/mini-go-project/pkg/upload"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/1tsndre/mini-go-project/store-service/internal/middleware"
	"github.com/1tsndre/mini-go-project/store-service/internal/model"
	"github.com/1tsndre/mini-go-project/store-service/internal/pagination"
	"github.com/1tsndre/mini-go-project/store-service/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type ProductHandler struct {
	service  service.ProductService
	uploader *upload.Uploader
}

func NewProductHandler(service service.ProductService, uploader *upload.Uploader) *ProductHandler {
	return &ProductHandler{service: service, uploader: uploader}
}

func (h *ProductHandler) CreateProduct(w http.ResponseWriter, r *http.Request) {
	var (
		req  dto.CreateProductRequest
		errs []response.Error
	)

	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	if !decodeBody(w, r, &req) {
		return
	}

	switch {
	case req.Name == "":
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "name", Message: constant.MsgIsRequired})
	case len(req.Name) > constant.MaxVarcharLength:
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "name", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxVarcharLength)})
	}

	if len(req.Description) > constant.MaxDescriptionLength {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "description", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxDescriptionLength)})
	}

	price, err := dto.ParsePrice(req.Price)
	switch {
	case req.Price == "":
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgIsRequired})
	case err != nil:
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgInvalidPrice})
	case !price.IsPositive():
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgPriceNotPositive})
	case price.GreaterThanOrEqual(constant.MaxPrice):
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgPriceTooLarge})
	case !price.Equal(price.Round(constant.PriceDecimals)):
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgPriceDecimals})
	}

	switch {
	case req.Stock < 0:
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "stock", Message: constant.MsgStockNegative})
	case req.Stock > math.MaxInt32:
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "stock", Message: constant.MsgStockTooLarge})
	}

	categoryID, err := uuid.Parse(req.CategoryID)
	switch {
	case req.CategoryID == "":
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "category_id", Message: constant.MsgIsRequired})
	case err != nil:
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "category_id", Message: constant.MsgInvalidUUID})
	}

	if len(errs) > 0 {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), errs...)
		return
	}

	product, err := h.service.CreateProduct(r.Context(), userID, &model.Product{
		CategoryID:  categoryID,
		Name:        req.Name,
		Description: req.Description,
		Price:       price,
		Stock:       req.Stock,
	})
	if err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusCreated, product, middleware.BuildMeta(r))
}

func (h *ProductHandler) GetProducts(w http.ResponseWriter, r *http.Request) {
	var (
		q      = r.URL.Query()
		filter dto.ProductFilter
		errs   []response.Error
	)

	if q.Get("category_id") != "" {
		id, err := uuid.Parse(q.Get("category_id"))
		if err != nil {
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "category_id", Message: constant.MsgInvalidUUID})
		}
		filter.CategoryID = id
	}

	if q.Get("store_id") != "" {
		id, err := uuid.Parse(q.Get("store_id"))
		if err != nil {
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "store_id", Message: constant.MsgInvalidUUID})
		}
		filter.StoreID = id
	}

	filter.Search = q.Get("search")
	// PostgreSQL would fail the query on NUL or invalid UTF-8, so answer 400 instead of 500.
	if strings.ContainsRune(filter.Search, 0) || !utf8.ValidString(filter.Search) {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "search", Message: constant.MsgInvalidChars})
	}

	if q.Get("min_price") != "" {
		price, err := dto.ParsePrice(q.Get("min_price"))
		if err != nil {
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "min_price", Message: constant.MsgInvalidPrice})
		}
		filter.MinPrice = &price
	}

	if q.Get("max_price") != "" {
		price, err := dto.ParsePrice(q.Get("max_price"))
		if err != nil {
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "max_price", Message: constant.MsgInvalidPrice})
		}
		filter.MaxPrice = &price
	}

	filter.SortBy = q.Get("sort_by")
	if filter.SortBy != "" && !constant.ProductSortFields[filter.SortBy] {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "sort_by", Message: constant.MsgInvalidSortBy})
	}

	filter.SortOrder = q.Get("sort_order")
	if filter.SortOrder != "" && !constant.SortOrders[filter.SortOrder] {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "sort_order", Message: constant.MsgInvalidSortOrder})
	}

	if len(errs) > 0 {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), errs...)
		return
	}

	page, _ := strconv.Atoi(q.Get("page"))
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	filter.Page, filter.PerPage = pagination.Normalize(page, perPage)

	products, total, err := h.service.GetProducts(r.Context(), filter)
	if err != nil {
		serviceFailure(w, r, err)
		return
	}

	meta := middleware.BuildMeta(r)
	meta.Pagination = &response.Pagination{
		CurrentPage: filter.Page,
		PerPage:     filter.PerPage,
		TotalItems:  total,
		TotalPages:  pagination.TotalPages(total, filter.PerPage),
	}
	response.Success(w, http.StatusOK, products, meta)
}

func (h *ProductHandler) GetProduct(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgInvalidID, "product")})
		return
	}

	product, err := h.service.GetProductByID(r.Context(), id)
	if err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusOK, product, middleware.BuildMeta(r))
}

func (h *ProductHandler) UpdateProduct(w http.ResponseWriter, r *http.Request) {
	var (
		req        dto.UpdateProductRequest
		categoryID uuid.UUID
		price      *decimal.Decimal
		errs       []response.Error
	)

	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgInvalidID, "product")})
		return
	}

	if !decodeBody(w, r, &req) {
		return
	}

	if len(req.Name) > constant.MaxVarcharLength {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "name", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxVarcharLength)})
	}

	if len(req.Description) > constant.MaxDescriptionLength {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "description", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxDescriptionLength)})
	}

	if req.Price != "" {
		parsedPrice, err := dto.ParsePrice(req.Price)
		switch {
		case err != nil:
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgInvalidPrice})
		case !parsedPrice.IsPositive():
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgPriceNotPositive})
		case parsedPrice.GreaterThanOrEqual(constant.MaxPrice):
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgPriceTooLarge})
		case !parsedPrice.Equal(parsedPrice.Round(constant.PriceDecimals)):
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "price", Message: constant.MsgPriceDecimals})
		}
		price = &parsedPrice
	}

	if req.Stock != nil {
		switch {
		case *req.Stock < 0:
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "stock", Message: constant.MsgStockNegative})
		case *req.Stock > math.MaxInt32:
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "stock", Message: constant.MsgStockTooLarge})
		}
	}

	if req.CategoryID != "" {
		if categoryID, err = uuid.Parse(req.CategoryID); err != nil {
			errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "category_id", Message: constant.MsgInvalidUUID})
		}
	}

	if len(errs) > 0 {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), errs...)
		return
	}

	product, err := h.service.UpdateProduct(r.Context(), userID, id, dto.ProductChanges{
		CategoryID:  categoryID,
		Name:        req.Name,
		Description: req.Description,
		Price:       price,
		Stock:       req.Stock,
	})
	if err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusOK, product, middleware.BuildMeta(r))
}

func (h *ProductHandler) DeleteProduct(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgInvalidID, "product")})
		return
	}

	if err := h.service.DeleteProduct(r.Context(), userID, id); err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusOK, map[string]string{"message": constant.MsgProductDeleted}, middleware.BuildMeta(r))
}

func (h *ProductHandler) UploadImage(w http.ResponseWriter, r *http.Request) {
	var maxErr *http.MaxBytesError

	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgInvalidID, "product")})
		return
	}

	file, header, err := r.FormFile("image")
	if err != nil {
		if errors.As(err, &maxErr) {
			response.Failure(w, http.StatusRequestEntityTooLarge, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: constant.MsgRequestBodyTooLarge})
		} else {
			response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgFileRequired, "image")})
		}
		return
	}
	defer file.Close()

	newImageURL, err := h.uploader.Upload(file, header, constant.UploadDirProducts)
	if errors.Is(err, upload.ErrInvalidFile) {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: err.Error()})
		return
	}
	if err != nil {
		logger.Error(r.Context(), constant.LogUploadSaveFailed, err)
		response.Failure(w, http.StatusInternalServerError, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError})
		return
	}

	product, oldImageURL, err := h.service.UpdateImage(r.Context(), userID, id, newImageURL)
	if err != nil {
		h.uploader.Delete(newImageURL)
		serviceFailure(w, r, err)
		return
	}
	h.uploader.Delete(oldImageURL)
	response.Success(w, http.StatusOK, product, middleware.BuildMeta(r))
}
